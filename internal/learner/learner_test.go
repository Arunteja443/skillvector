package learner

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"skillvector/internal/plan"
	"skillvector/internal/skills"
)

var day0 = time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)

type fixture struct {
	t *testing.T
	g *skills.Graph
	s *State
}

func newFixture(t *testing.T, goalID string, claims ...plan.Claim) *fixture {
	t.Helper()
	b, err := os.ReadFile("../../skills.json")
	if err != nil {
		t.Fatal(err)
	}
	g, err := skills.Load(b)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, g: g, s: New("0123456789abcdef", "Test")}
	f.s.Claims = claims
	f.setGoal(goalID)
	f.s.Record(f.view(day0), "Goal set", false, day0)
	return f
}

func (f *fixture) id(name string) skills.ID {
	f.t.Helper()
	id, ok := f.g.Resolve(name)
	if !ok {
		f.t.Fatalf("no skill %q", name)
	}
	return id
}

func (f *fixture) setGoal(goalID string) {
	f.t.Helper()
	goal, ok := f.g.Goal(goalID)
	if !ok {
		f.t.Fatalf("no goal %q", goalID)
	}
	g := Goal{Kind: goal.Kind, Name: goal.Name}
	for _, t := range goal.Targets {
		g.Targets = append(g.Targets, plan.Target{Skill: t.Skill, Level: t.Level})
	}
	if err := f.s.SetGoal(g); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) view(now time.Time) *View {
	f.t.Helper()
	v, err := Build(f.g, f.s, now)
	if err != nil {
		f.t.Fatal(err)
	}
	return v
}

func (f *fixture) complete(name string) {
	f.t.Helper()
	if err := f.s.SetStatus(f.view(day0), f.id(name), Completed, "", day0); err != nil {
		f.t.Fatal(err)
	}
}

func TestCompleteAdvancesNextStep(t *testing.T) {
	f := newFixture(t, "go-backend")
	v := f.view(day0)
	first := v.Next.Skill
	before := v.HoursLeft
	f.complete(v.Next.Name)

	v = f.view(day0)
	if v.Next == nil || v.Next.Skill == first {
		t.Fatalf("next step did not advance: %+v", v.Next)
	}
	if v.Done != 1 || v.HoursLeft >= before || v.Percent <= 0 {
		t.Errorf("done %d, hours %v -> %v, %d%%", v.Done, before, v.HoursLeft, v.Percent)
	}
}

func TestCannotCompleteLockedStep(t *testing.T) {
	f := newFixture(t, "go-backend")
	err := f.s.SetStatus(f.view(day0), f.id("Docker"), Completed, "", day0)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "Linux") {
		t.Errorf("err = %v; want ErrInvalid naming Linux", err)
	}
}

func TestSkippedPrerequisiteUnlocksDependents(t *testing.T) {
	f := newFixture(t, "go-backend")
	if err := f.s.SetStatus(f.view(day0), f.id("Linux"), Skipped, "daily driver for ten years", day0); err != nil {
		t.Fatal(err)
	}
	docker, _ := f.view(day0).Step(f.id("Docker"))
	if docker.Locked() {
		t.Errorf("Docker still waits on %v", docker.WaitingOn)
	}
	if err := f.s.SetStatus(f.view(day0), f.id("Git"), Skipped, "  ", day0); !errors.Is(err, ErrInvalid) {
		t.Errorf("skip without a reason: err = %v", err)
	}
}

// Changing the goal keeps completed work: it is keyed by skill, so a step
// both goals share is still done, and switching back restores the rest.
func TestGoalChangePreservesCompletedWork(t *testing.T) {
	f := newFixture(t, "go-backend")
	f.complete("SQL")
	f.complete("PostgreSQL")

	f.setGoal("kotlin-stack")
	v := f.view(day0)
	if pg, ok := v.Step(f.id("PostgreSQL")); !ok || pg.Status != Completed {
		t.Errorf("PostgreSQL after goal change = %+v; want completed", pg)
	}
	if !f.s.Record(v, "Goal changed", false, day0) {
		t.Fatal("goal change did not record a plan version")
	}
	last := f.s.Versions[len(f.s.Versions)-1]
	text := strings.Join(last.Changes, "\n")
	for _, want := range []string{"Added Kotlin", "Removed Golang", "Kept 2 completed"} {
		if !strings.Contains(text, want) {
			t.Errorf("version changes missing %q:\n%s", want, text)
		}
	}

	f.setGoal("go-backend")
	if v := f.view(day0); v.Done != 2 {
		t.Errorf("after switching back, %d steps done; want 2", v.Done)
	}
}

func TestDeeperStrategyReopensCompletedStep(t *testing.T) {
	f := newFixture(t, "go-backend")
	f.complete("Git")
	if err := f.s.Apply(f.g, []Change{{Op: "set_strategy", Strategy: "deep"}}, day0); err != nil {
		t.Fatal(err)
	}
	git, _ := f.view(day0).Step(f.id("Git"))
	if git.Status != InProgress || !strings.Contains(git.Reason, "Reopened") || git.Hours >= git.HoursPlan {
		t.Errorf("Git = %s %q, %v of %v h; want reopened with only the extra level left", git.Status, git.Reason, git.Hours, git.HoursPlan)
	}
}

func TestApplyValidatesAgainstPlanner(t *testing.T) {
	tests := []struct {
		name    string
		changes []Change
		want    string // substring of the error; "" means it must succeed
	}{
		{"add", []Change{{Op: "add_skill", Skill: "redis"}}, ""},
		{"add alias twice", []Change{{Op: "add_skill", Skill: "Redis"}, {Op: "add_skill", Skill: "redis"}}, "already part"},
		{"unknown skill", []Change{{Op: "add_skill", Skill: "Haskell"}}, "unknown skill"},
		{"unknown op", []Change{{Op: "delete_everything"}}, "unknown op"},
		{"remove needed prerequisite", []Change{{Op: "remove_skill", Skill: "Linux"}}, "prerequisite of Docker"},
		{"remove leaf", []Change{{Op: "remove_skill", Skill: "Microservices"}}, ""},
		{"skip without reason", []Change{{Op: "skip_step", Skill: "Git"}}, "say why"},
		{"move within rules", []Change{{Op: "move_before", Skill: "Git", Before: "Golang"}}, ""},
		{"move before own prerequisite", []Change{{Op: "move_before", Skill: "Docker", Before: "Linux"}}, "cannot move Docker before Linux"},
		{"bad level", []Change{{Op: "set_level", Skill: "Git", Level: 7}}, "level"},
		{"level left out", []Change{{Op: "set_level", Skill: "Git"}}, "needs a level from 1"},
		{"bad minutes", []Change{{Op: "set_minutes", Minutes: 0}}, "minutes"},
		{"bad strategy", []Change{{Op: "set_strategy", Strategy: "yolo"}}, "strategy"},
		{"empty", nil, "no changes"},
		{"valid then invalid", []Change{{Op: "set_minutes", Minutes: 45}, {Op: "add_skill", Skill: "Haskell"}}, "unknown skill"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, "go-backend")
			before := f.s.Clone()
			preview, perr := f.s.Preview(f.g, tt.changes, day0)
			if !slices.Equal(before.Added, f.s.Added) || before.MinutesPerDay != f.s.MinutesPerDay {
				t.Fatal("Preview changed the state")
			}
			err := f.s.Apply(f.g, tt.changes, day0)
			if (err == nil) != (perr == nil) {
				t.Errorf("Preview err %v but Apply err %v", perr, err)
			}
			if tt.want == "" {
				if err != nil || len(preview) == 0 {
					t.Errorf("err = %v, preview = %v", err, preview)
				}
				return
			}
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v; want ErrInvalid containing %q", err, tt.want)
			}
			if f.s.MinutesPerDay != before.MinutesPerDay || len(f.s.Added) != 0 {
				t.Error("a failed Apply left a partial change behind")
			}
		})
	}
}

func TestPaceChangeIsRecordedWithDates(t *testing.T) {
	f := newFixture(t, "go-backend")
	if f.s.Record(f.view(day0), "nothing happened", false, day0) {
		t.Error("an unchanged plan recorded a new version")
	}
	if err := f.s.Apply(f.g, []Change{{Op: "set_minutes", Minutes: 60}}, day0); err != nil {
		t.Fatal(err)
	}
	if !f.s.Record(f.view(day0), "Pace changed", false, day0) {
		t.Fatal("pace change not recorded")
	}
	v := f.s.Versions[len(f.s.Versions)-1]
	if v.N != 2 || !strings.Contains(strings.Join(v.Changes, " "), "Pace 20 -> 60 min/day") {
		t.Errorf("version = %+v", v)
	}
}

func TestMissedSessionsMoveTheFinishDate(t *testing.T) {
	f := newFixture(t, "go-backend")
	v := f.view(day0)
	if err := f.s.LogSession(v, v.Next.Skill, 20, day0); err != nil {
		t.Fatal(err)
	}
	if got := f.view(day0.AddDate(0, 0, 1)).MissedDays; got != 0 {
		t.Errorf("next day: %d missed days; want 0", got)
	}
	late := f.view(day0.AddDate(0, 0, 5))
	if late.CatchUp <= f.s.MinutesPerDay || late.CatchUp > f.s.MinutesPerDay+2 {
		t.Errorf("catch-up pace = %d min/day; want slightly above %d", late.CatchUp, f.s.MinutesPerDay)
	}
	if late.MissedDays != 4 || late.Slip != 4 {
		t.Errorf("five days later: missed %d, slip %d; want 4 and 4 (one session was done)", late.MissedDays, late.Slip)
	}
	if st, _ := late.Step(v.Next.Skill); st.Minutes != 20 || st.Status != InProgress {
		t.Errorf("logged work lost: %+v", st)
	}
}

func TestResolveOrCreateNeverDuplicates(t *testing.T) {
	f := newFixture(t, "go-backend")
	a, _ := f.s.ResolveOrCreate(f.g, "Temporal")
	b, _ := f.s.ResolveOrCreate(f.g, " temporal ")
	c, _ := f.s.ResolveOrCreate(f.g, "K8s")
	if a != b || a < skills.CustomBase || len(f.s.Custom) != 1 {
		t.Errorf("custom skill duplicated: %d, %d, %v", a, b, f.s.Custom)
	}
	if c != f.id("Kubernetes") {
		t.Errorf("alias created a custom skill: %d", c)
	}
	if _, err := f.s.ResolveOrCreate(f.g, "!!!"); !errors.Is(err, ErrInvalid) {
		t.Errorf("err = %v", err)
	}
}

func TestEmptyProfileAndGoal(t *testing.T) {
	b, _ := os.ReadFile("../../skills.json")
	g, _ := skills.Load(b)
	v, err := Build(g, New("0123456789abcdef", "Empty"), day0)
	if err != nil || len(v.Steps) != 0 || v.Next != nil || v.Percent != 0 {
		t.Errorf("empty state: %+v, %v", v, err)
	}
}

func (f *fixture) propose(source string, changes ...Change) {
	f.t.Helper()
	p, err := f.s.Propose(f.g, source, "because", changes, day0)
	if err != nil {
		f.t.Fatal(err)
	}
	f.s.AddRun(AgentRun{Question: "q"}, p)
}

func TestDecideProposal(t *testing.T) {
	f := newFixture(t, "go-backend")
	f.propose("strategist", Change{Op: "add_skill", Skill: "Redis"})
	f.propose("strategist", Change{Op: "skip_step", Skill: "Git", Reason: "daily user"})
	f.propose("strategist", Change{Op: "set_minutes", Minutes: 45})
	if n := len(f.s.Pending()); n != 3 {
		t.Fatalf("%d pending", n)
	}
	if _, err := f.s.Decide(f.g, "p1", false, day0); err != nil || len(f.s.Added) != 0 {
		t.Errorf("reject: err %v, added %v", err, f.s.Added)
	}
	if _, err := f.s.Decide(f.g, "p2", true, day0); err != nil {
		t.Fatal(err)
	}
	if git, _ := f.view(day0).Step(f.id("Git")); git.Status != Skipped {
		t.Errorf("Git = %s; want skipped", git.Status)
	}
	// p3 was validated against the plan p2 just changed, so it is void too.
	if len(f.s.Pending()) != 0 || f.s.Proposals[2].Status != "stale" {
		t.Errorf("after applying p2: %d pending, p3 is %q; want none pending and p3 stale", len(f.s.Pending()), f.s.Proposals[2].Status)
	}
	for _, id := range []string{"p1", "p2", "p3", "p9"} {
		if _, err := f.s.Decide(f.g, id, true, day0); !errors.Is(err, ErrInvalid) {
			t.Errorf("deciding %s again: err = %v", id, err)
		}
	}
}

// A proposal carries evidence about one plan. An assessment that justified
// skipping Git at Working level must not skip it once the goal asks for more.
func TestProposalIsVoidOnceThePlanChanges(t *testing.T) {
	changes := map[string]func(f *fixture){
		"deeper strategy": func(f *fixture) {
			if err := f.s.Apply(f.g, []Change{{Op: "set_strategy", Strategy: "deep"}}, day0); err != nil {
				f.t.Fatal(err)
			}
		},
		"different goal": func(f *fixture) { f.setGoal("platform-engineer") },
		"scope edit": func(f *fixture) {
			if err := f.s.Apply(f.g, []Change{{Op: "add_skill", Skill: "Redis"}}, day0); err != nil {
				f.t.Fatal(err)
			}
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "go-backend")
			f.propose("assessment", Change{Op: "skip_step", Skill: "Git", Reason: "AI assessment 80/100"})
			change(f)
			p, err := f.s.Decide(f.g, "p1", true, day0)
			if !errors.Is(err, ErrInvalid) || p == nil || p.Status != "stale" {
				t.Fatalf("err = %v, proposal = %+v; want a stale refusal", err, p)
			}
			if git, ok := f.view(day0).Step(f.id("Git")); ok && git.Status == Skipped {
				t.Error("the stale proposal was applied anyway")
			}
		})
	}
	// Progress alone does not void a proposal: the plan is the same plan.
	f := newFixture(t, "go-backend")
	f.propose("strategist", Change{Op: "skip_step", Skill: "Git", Reason: "daily user"})
	f.complete("Linux")
	if _, err := f.s.Decide(f.g, "p1", true, day0); err != nil {
		t.Errorf("after completing another step: %v", err)
	}
}

// Minutes logged before a step was completed paid for the level reached
// then. When a deeper plan reopens the step, the new work is all still open.
func TestReopenedStepDoesNotReuseOldMinutes(t *testing.T) {
	f := newFixture(t, "go-backend")
	if err := f.s.Apply(f.g, []Change{{Op: "move_before", Skill: "Git", Before: "Golang"}}, day0); err != nil {
		t.Fatal(err)
	}
	for range 11 { // 220 minutes on a 3.6 h step
		if err := f.s.LogSession(f.view(day0), f.id("Git"), 20, day0); err != nil {
			t.Fatal(err)
		}
	}
	f.complete("Git")
	if err := f.s.Apply(f.g, []Change{{Op: "set_strategy", Strategy: "deep"}}, day0); err != nil {
		t.Fatal(err)
	}
	git, _ := f.view(day0).Step(f.id("Git"))
	if git.Hours < 4 || git.HoursLeft() != git.Hours {
		t.Errorf("reopened Git: %.1f h of new work but %.1f h left; old minutes were counted against it", git.Hours, git.HoursLeft())
	}
	if p := f.s.Progress[f.id("Git")]; p.Banked != 220 || p.Minutes != 0 {
		t.Errorf("minutes: banked %d, open %d; want 220 and 0", p.Banked, p.Minutes)
	}
	if m := f.view(day0).Mission; m == nil || m.Skill != f.id("Git") || m.Session != 1 {
		t.Errorf("mission after reopening = %+v; want session 1 on Git", m)
	}
}

// Linux looks free to remove while the learner claims it. If that claim is
// later withdrawn, a removal would keep hiding what Docker needs.
func TestCannotRemoveAPrerequisiteEvenWhileItIsMet(t *testing.T) {
	f := newFixture(t, "go-backend")
	if err := f.s.SetClaim(f.id("Linux"), skills.Working, 3); err != nil {
		t.Fatal(err)
	}
	err := f.s.Apply(f.g, []Change{{Op: "remove_skill", Skill: "Linux"}}, day0)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "prerequisite of Docker") {
		t.Fatalf("err = %v; want a refusal naming Docker", err)
	}
	if err := f.s.SetClaim(f.id("Linux"), skills.None, 0); err != nil {
		t.Fatal(err)
	}
	if docker, _ := f.view(day0).Step(f.id("Docker")); !docker.Locked() {
		t.Error("with the Linux claim withdrawn, Docker should wait for Linux again")
	}
}

func TestSessionForAStepThatIsNoLongerNextIsRefused(t *testing.T) {
	f := newFixture(t, "go-backend")
	stale := f.view(day0).Next.Skill // the page the learner still has open
	f.complete(f.g.Name(stale))
	err := f.s.LogSession(f.view(day0), stale, 20, day0)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "moved on") {
		t.Errorf("err = %v; want a refusal", err)
	}
	for id, p := range f.s.Progress {
		if p.Minutes != 0 {
			t.Errorf("%d minutes were booked on %s", p.Minutes, f.g.Name(id))
		}
	}
}

func TestHistoryRecordsGoalStrategyAndDeadline(t *testing.T) {
	f := newFixture(t, "go-backend")
	last := func() string { return strings.Join(f.s.Versions[len(f.s.Versions)-1].Changes, " ") }

	f.s.Deadline = "2027-03-01"
	if !f.s.Record(f.view(day0), "deadline", false, day0) || !strings.Contains(last(), "Target date: none -> 2027-03-01.") {
		t.Errorf("deadline change: %q", last())
	}
	f.s.Goal.Name = "Go platform team" // same targets, different goal
	if !f.s.Record(f.view(day0), "rename", false, day0) || !strings.Contains(last(), "Goal: Go Backend Engineer -> Go platform team.") {
		t.Errorf("goal change: %q", last())
	}
	f.s.Strategy = plan.Deep
	if !f.s.Record(f.view(day0), "strategy", false, day0) || !strings.Contains(last(), "Strategy: balanced -> deep.") {
		t.Errorf("strategy change: %q", last())
	}
}

// The rhythm strip rewards practice without punishing a gap: a missed day
// lowers the week count but there is never a "broken streak" to show.
func TestPracticeRhythm(t *testing.T) {
	f := newFixture(t, "go-backend")
	for _, offset := range []int{0, 1, 1, 3} { // two sessions on day 1, none on day 2
		now := day0.AddDate(0, 0, offset)
		v := f.view(now)
		if err := f.s.LogSession(v, v.Next.Skill, 20, now); err != nil {
			t.Fatal(err)
		}
	}
	v := f.view(day0.AddDate(0, 0, 3))
	if v.WeekDone != 3 || v.Run != 1 || !v.DoneToday {
		t.Errorf("day 3: %d days this week, run %d, done today %v; want 3, 1, true", v.WeekDone, v.Run, v.DoneToday)
	}
	next := f.view(day0.AddDate(0, 0, 4)) // today still open: yesterday's run stands
	if next.Run != 1 || next.DoneToday || len(next.Week) != 7 || !next.Week[6].Today {
		t.Errorf("day 4: run %d, done today %v, week %v", next.Run, next.DoneToday, next.Week)
	}
	if err := f.s.SetCue(strings.Repeat("x", 81)); !errors.Is(err, ErrInvalid) {
		t.Errorf("over-long cue: err = %v; want invalid", err)
	}
}

func TestCompletingAStepNamesWhatItUnlocks(t *testing.T) {
	v := newFixture(t, "go-backend").view(day0)
	if got := v.UnlockedBy("Linux"); len(got) != 1 || got[0] != "Docker" {
		t.Errorf("UnlockedBy(Linux) = %v; want [Docker]", got)
	}
}

func TestListenReadsSkillsLevelsAndYears(t *testing.T) {
	f := newFixture(t, "go-backend")
	heard, role := Listen(f.g, "I'm a senior Python developer with 8 years of Python and Django, PostgreSQL and REST APIs daily, and a bit of Docker. I want to go deeper next year.")
	got := map[string]Heard{}
	for _, h := range heard {
		got[h.Name] = h
	}
	for name, want := range map[string]Heard{
		"Python":     {Level: skills.Expert, Years: 8},
		"Django":     {Level: skills.Expert, Years: 8}, // carried over from "8 years of Python and ..."
		"PostgreSQL": {Level: skills.Proficient, Years: 2},
		"REST API":   {Level: skills.Proficient, Years: 2}, // plural, alias, level word after it
		"Docker":     {Level: skills.Aware, Years: 0.3},
	} {
		if h := got[name]; h.Level != want.Level || h.Years != want.Years {
			t.Errorf("%s: %v for %v years; want %v for %v", name, h.Level, h.Years, want.Level, want.Years)
		}
	}
	if len(heard) != 5 { // "go" and "next" in lower case are English, not Golang and Next.js
		t.Errorf("heard %d skills (%v); want 5", len(heard), heard)
	}
	if role != "senior Python developer" {
		t.Errorf("role = %q", role)
	}
	if _, err := f.s.Hear(f.g, "I like long walks."); !errors.Is(err, ErrInvalid) {
		t.Errorf("no skills: err = %v; want invalid", err)
	}
}
