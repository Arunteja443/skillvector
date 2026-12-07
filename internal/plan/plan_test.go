package plan

import (
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"skillvector/internal/skills"
)

func graph(t *testing.T) *skills.Graph {
	t.Helper()
	b, err := os.ReadFile("../../skills.json")
	if err != nil {
		t.Fatal(err)
	}
	g, err := skills.Load(b)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

type fixture struct {
	t *testing.T
	g *skills.Graph
}

func (f fixture) id(name string) skills.ID {
	f.t.Helper()
	id, ok := f.g.Resolve(name)
	if !ok {
		f.t.Fatalf("no skill %q", name)
	}
	return id
}

func (f fixture) goal(id string) []Target {
	f.t.Helper()
	goal, ok := f.g.Goal(id)
	if !ok {
		f.t.Fatalf("no goal %q", id)
	}
	var out []Target
	for _, t := range goal.Targets {
		out = append(out, Target{Skill: t.Skill, Level: t.Level})
	}
	return out
}

func find(t *testing.T, a Analysis, id skills.ID) Gap {
	t.Helper()
	for _, g := range a.Gaps {
		if g.Skill == id {
			return g
		}
	}
	t.Fatalf("skill %d not in analysis", id)
	return Gap{}
}

// An experienced Python developer moving to Go.
func TestAnalysePythonToGo(t *testing.T) {
	f := fixture{t, graph(t)}
	in := Input{
		Claims: []Claim{
			{f.id("Python"), skills.Expert, 8}, {f.id("PostgreSQL"), skills.Proficient, 5},
			{f.id("REST API"), skills.Proficient, 6}, {f.id("Git"), skills.Proficient, 8},
		},
		Targets: f.goal("go-backend"),
	}
	a, err := Analyse(f.g, in)
	if err != nil {
		t.Fatal(err)
	}

	golang := find(t, a, f.id("Golang"))
	if golang.Status != Missing || golang.Credit == nil || golang.Credit.From != f.id("Python") {
		t.Fatalf("Golang = %+v; want missing with credit from Python", golang)
	}
	if golang.Hours >= golang.HoursFull {
		t.Errorf("transfer credit saved nothing: %v of %v h", golang.Hours, golang.HoursFull)
	}
	for _, name := range []string{"PostgreSQL", "REST API", "Git"} {
		if g := find(t, a, f.id(name)); g.Status != Met || g.Hours != 0 {
			t.Errorf("%s = %s with %v h left; want met", name, g.Status, g.Hours)
		}
	}
	// SQL was never claimed; it is inferred from PostgreSQL and so is met.
	if sql := find(t, a, f.id("SQL")); sql.Status != Met || sql.HaveNote == "" {
		t.Errorf("SQL = %+v; want met by inference", sql)
	}
	// Docker pulls in Linux as a supplemental prerequisite.
	if linux := find(t, a, f.id("Linux")); linux.Kind != KindPrereq || linux.Status != Missing {
		t.Errorf("Linux = %+v; want a missing prerequisite", linux)
	}
	if a.HoursLeft <= 0 || a.HoursLeft >= a.HoursFromZero || a.KnownShare <= 0 || a.KnownShare >= 1 {
		t.Errorf("totals out of range: %+v", a)
	}
}

func TestExperienceCapsClaims(t *testing.T) {
	f := fixture{t, graph(t)}
	target := []Target{{f.id("Golang"), skills.Proficient}}
	veteran, _ := Analyse(f.g, Input{Claims: []Claim{{f.id("Golang"), skills.Expert, 5}}, Targets: target})
	newcomer, _ := Analyse(f.g, Input{Claims: []Claim{{f.id("Golang"), skills.Expert, 0.2}}, Targets: target})
	if g := find(t, veteran, f.id("Golang")); g.Status != Met {
		t.Errorf("veteran: %+v; want met", g)
	}
	g := find(t, newcomer, f.id("Golang"))
	if g.Status != Partial || g.Have != skills.Aware || g.Claimed != skills.Expert || g.HaveNote == "" {
		t.Errorf("newcomer: %+v; want an Expert claim counted as Aware, with a note", g)
	}
}

func TestStrategiesOrderEffort(t *testing.T) {
	f := fixture{t, graph(t)}
	var hours []float64
	for _, s := range Strategies {
		a, err := Analyse(f.g, Input{Targets: f.goal("go-backend"), Strategy: s})
		if err != nil {
			t.Fatal(err)
		}
		hours = append(hours, a.HoursLeft)
	}
	if !(hours[0] < hours[1] && hours[1] < hours[2]) {
		t.Errorf("fastest, balanced, deep = %v; want strictly increasing", hours)
	}
}

func TestScopeAddAndRemove(t *testing.T) {
	f := fixture{t, graph(t)}
	in := Input{Targets: f.goal("go-backend"), Added: []skills.ID{f.id("Redis")}, Removed: []skills.ID{f.id("Microservices")}}
	a, err := Analyse(f.g, in)
	if err != nil {
		t.Fatal(err)
	}
	if g := find(t, a, f.id("Redis")); g.Kind != KindAdded {
		t.Errorf("Redis kind = %s", g.Kind)
	}
	if slices.ContainsFunc(a.Gaps, func(g Gap) bool { return g.Skill == f.id("Microservices") }) {
		t.Error("removed skill is still analysed")
	}
}

func TestAnalyseRejectsBadInput(t *testing.T) {
	f := fixture{t, graph(t)}
	tests := map[string]Input{
		"unknown claim":    {Claims: []Claim{{9999, skills.Working, 1}}},
		"level too high":   {Claims: []Claim{{f.id("Git"), 9, 1}}},
		"negative years":   {Claims: []Claim{{f.id("Git"), 2, -1}}},
		"unknown target":   {Targets: []Target{{9999, skills.Working}}},
		"zero target":      {Targets: []Target{{f.id("Git"), skills.None}}},
		"unknown strategy": {Strategy: "yolo"},
		"unknown added":    {Added: []skills.ID{9999}},
	}
	for name, in := range tests {
		if _, err := Analyse(f.g, in); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// Every preset goal, for a learner who knows nothing, must order every
// prerequisite before the skill that needs it.
func TestPathRespectsPrerequisites(t *testing.T) {
	f := fixture{t, graph(t)}
	for _, goal := range f.g.Goals() {
		a, err := Analyse(f.g, Input{Targets: f.goal(goal.ID)})
		if err != nil {
			t.Fatal(err)
		}
		steps, err := Path(f.g, a, nil)
		if err != nil {
			t.Fatalf("%s: %v", goal.Name, err)
		}
		pos := map[skills.ID]int{}
		for i, s := range steps {
			pos[s.Skill] = i
			if s.Objective == "" || s.Exercise == "" || len(s.Criteria) == 0 || s.Hours <= 0 {
				t.Errorf("%s: step %s is incomplete: %+v", goal.Name, s.Name, s)
			}
		}
		for _, s := range steps {
			for _, p := range s.Prereqs {
				if at, ok := pos[p.ID]; ok && at > pos[s.Skill] {
					t.Errorf("%s: %s comes after %s, which needs it", goal.Name, f.g.Name(p.ID), s.Name)
				}
			}
		}
	}
}

func TestPathPreferenceCannotBreakPrerequisites(t *testing.T) {
	f := fixture{t, graph(t)}
	a, _ := Analyse(f.g, Input{Targets: f.goal("go-backend")})
	steps, err := Path(f.g, a, []skills.ID{f.id("Docker"), f.id("Git")})
	if err != nil {
		t.Fatal(err)
	}
	pos := func(n string) int {
		return slices.IndexFunc(steps, func(s Step) bool { return s.Skill == f.id(n) })
	}
	if !(pos("Linux") < pos("Docker") && pos("Docker") < pos("Git") && pos("Git") < pos("Golang")) {
		t.Errorf("order with preference: Linux %d, Docker %d, Git %d, Golang %d", pos("Linux"), pos("Docker"), pos("Git"), pos("Golang"))
	}
}

func TestPathDetectsCycle(t *testing.T) {
	f := fixture{t, graph(t)}
	a := Analysis{Gaps: []Gap{
		{Skill: 1, Name: "A", Status: Missing, Prereqs: []skills.Prereq{{ID: 2}}},
		{Skill: 2, Name: "B", Status: Missing, Prereqs: []skills.Prereq{{ID: 1}}},
	}}
	if _, err := Path(f.g, a, nil); !errors.Is(err, ErrCycle) {
		t.Errorf("err = %v; want ErrCycle", err)
	}
}

func TestSchedule(t *testing.T) {
	today := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		hours    float64
		minutes  int
		deadline time.Time
		sessions int
		finish   string
		needed   int
		onTrack  bool
	}{
		{"ten hours at 20 min", 10, 20, time.Time{}, 30, "2027-01-05", 0, true},
		{"deadline met", 10, 60, today.AddDate(0, 0, 9), 10, "2026-12-16", 60, true},
		{"deadline missed", 10, 20, today.AddDate(0, 0, 9), 30, "2027-01-05", 60, false},
		{"nothing left", 0, 20, time.Time{}, 0, "2026-12-07", 0, true},
		{"zero minutes", 10, 0, time.Time{}, 0, "2026-12-07", 0, true},
	}
	for _, tt := range tests {
		s := NewSchedule(tt.hours, tt.minutes, today, tt.deadline)
		if s.Sessions != tt.sessions || s.Finish.Format("2006-01-02") != tt.finish || s.MinutesNeeded != tt.needed || s.OnTrack != tt.onTrack {
			t.Errorf("%s: got %+v", tt.name, s)
		}
	}
}

func TestMissionFitsSession(t *testing.T) {
	step := Step{Gap: Gap{Name: "Golang", HoursPlan: 2, Hours: 2}, Exercise: "build it", Criteria: []string{"it runs"}}
	tests := []struct {
		done, per   int
		session, of int
		minutes     int
		phase       string
	}{
		{0, 20, 1, 6, 20, "Orient"},
		{60, 20, 4, 6, 20, "Build"},
		{110, 20, 6, 6, 10, "Verify"},
		{500, 20, 6, 6, 20, "Verify"},
		{0, 60, 1, 2, 60, "Orient"},
	}
	for _, tt := range tests {
		m := NewMission(step, tt.done, tt.per)
		if m.Session != tt.session || m.Sessions != tt.of || m.Minutes != tt.minutes || m.Phase != tt.phase {
			t.Errorf("done %d at %d min/day: got %+v", tt.done, tt.per, m)
		}
	}
}

// A long step still offers a near milestone: the sessions left in its phase.
func TestMissionCountsDownToTheNextPhase(t *testing.T) {
	s := Step{Gap: Gap{Hours: 10}} // 600 minutes: Orient ends at 150, Build at 480
	for _, tt := range []struct {
		done   int
		phase  string
		next   string
		toNext int
	}{
		{0, "Orient", "Build", 8},
		{140, "Orient", "Build", 1},
		{160, "Build", "Verify", 16},
		{500, "Verify", "", 0},
	} {
		m := NewMission(s, tt.done, 20)
		if m.Phase != tt.phase || m.NextPhase != tt.next || m.ToNext != tt.toNext {
			t.Errorf("%d min done: %s, %d to %q; want %s, %d to %q", tt.done, m.Phase, m.ToNext, m.NextPhase, tt.phase, tt.toNext, tt.next)
		}
	}
}
