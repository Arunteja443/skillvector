// Package learner holds one learner's state — profile, goal, progress and
// plan history — and the only operations allowed to change it. The plan
// itself is never stored: it is recomputed from the state by package plan,
// so progress keyed by skill ID survives any change of goal, pace or scope.
package learner

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"skillvector/internal/plan"
	"skillvector/internal/skills"
)

// DateLayout is how dates are stored and entered.
const DateLayout = "2006-01-02"

// StepStatus is the learner's progress on one step.
type StepStatus string

const (
	NotStarted StepStatus = "not_started"
	InProgress StepStatus = "in_progress"
	Completed  StepStatus = "completed"
	Blocked    StepStatus = "blocked"
	Skipped    StepStatus = "skipped"
)

// Progress is what the learner has done on one skill.
type Progress struct {
	Status   StepStatus   `json:"status"`
	Reason   string       `json:"reason,omitempty"`
	Evidence string       `json:"evidence,omitempty"`
	Minutes  int          `json:"minutes,omitempty"` // logged towards the work still open
	Banked   int          `json:"banked,omitempty"`  // logged before the step was last completed
	Achieved skills.Level `json:"achieved,omitempty"`
	Updated  time.Time    `json:"updated"`
}

// Goal is what the learner is working towards.
type Goal struct {
	Kind    string        `json:"kind"` // role, stack or project
	Name    string        `json:"name"`
	Targets []plan.Target `json:"targets"`
}

// State is everything persisted for one learner.
type State struct {
	ID            string                   `json:"id"`
	Name          string                   `json:"name"`
	Role          string                   `json:"role"`
	Style         string                   `json:"style"`
	Claims        []plan.Claim             `json:"claims"`
	Custom        []skills.Skill           `json:"custom,omitempty"`
	Goal          Goal                     `json:"goal"`
	MinutesPerDay int                      `json:"minutes_per_day"`
	Deadline      string                   `json:"deadline,omitempty"`
	Strategy      plan.Strategy            `json:"strategy"`
	Added         []skills.ID              `json:"added,omitempty"`
	Removed       []skills.ID              `json:"removed,omitempty"`
	Prefer        []skills.ID              `json:"prefer,omitempty"`
	Progress      map[skills.ID]*Progress  `json:"progress,omitempty"`
	LastSession   string                   `json:"last_session,omitempty"`
	Days          []string                 `json:"days,omitempty"` // dates with a logged session, oldest first
	Cue           string                   `json:"cue,omitempty"`  // "after ...": when the learner plans to practise
	MissedAcked   string                   `json:"missed_acked,omitempty"`
	Versions      []Version                `json:"versions,omitempty"`
	Proposals     []Proposal               `json:"proposals,omitempty"`
	Runs          []AgentRun               `json:"runs,omitempty"`
	Assessments   map[skills.ID]Assessment `json:"assessments,omitempty"`
}

// New returns a state with sensible defaults.
func New(id, name string) *State {
	return &State{ID: id, Name: name, MinutesPerDay: 20, Strategy: plan.Balanced}
}

// Clone returns a deep copy.
func (s *State) Clone() *State {
	b, err := json.Marshal(s)
	if err != nil {
		panic("learner: state is not serialisable: " + err.Error()) // only possible through a programming error
	}
	var c State
	if err := json.Unmarshal(b, &c); err != nil {
		panic("learner: state does not round-trip: " + err.Error())
	}
	return &c
}

func (s *State) progress(id skills.ID) *Progress {
	if s.Progress == nil {
		s.Progress = make(map[skills.ID]*Progress)
	}
	p, ok := s.Progress[id]
	if !ok {
		p = &Progress{Status: NotStarted}
		s.Progress[id] = p
	}
	return p
}

func (s *State) input() plan.Input {
	in := plan.Input{
		Claims: s.Claims, Targets: s.Goal.Targets, Added: s.Added, Removed: s.Removed,
		Strategy: s.Strategy, Achieved: make(map[skills.ID]skills.Level),
	}
	for id, p := range s.Progress {
		if p.Achieved > skills.None {
			in.Achieved[id] = p.Achieved
		}
	}
	return in
}

// StepView is a path step together with the learner's progress on it.
type StepView struct {
	plan.Step
	N         int
	Status    StepStatus
	Reason    string
	Evidence  string
	Minutes   int
	WaitingOn []string // names of prerequisite steps that are not finished yet
}

// Open reports whether the step still needs work.
func (v StepView) Open() bool { return v.Status != Completed && v.Status != Skipped }

// Locked reports whether unfinished prerequisites stand in the way.
func (v StepView) Locked() bool { return v.Open() && len(v.WaitingOn) > 0 }

// HoursLeft is the remaining effort on this step.
func (v StepView) HoursLeft() float64 {
	if !v.Open() {
		return 0
	}
	return math.Max(v.Hours-float64(v.Minutes)/60, 0)
}

// Option summarises the plan under one strategy.
type Option struct {
	Strategy plan.Strategy
	Steps    int
	Hours    float64
	Sessions int
	Finish   time.Time
	Coverage string
	Current  bool
}

// View is the state plus everything derived from it for one moment in time.
type View struct {
	State      *State
	Graph      *skills.Graph // the official graph plus this learner's custom skills
	Today      time.Time
	Analysis   plan.Analysis
	Steps      []StepView
	Next       *StepView
	Mission    *plan.Mission
	Schedule   plan.Schedule
	HoursLeft  float64
	HoursTotal float64
	Percent    int
	Done       int
	MissedDays int
	Week       []DayMark // the last seven days, today last
	WeekDone   int       // days practised in Week
	Run        int       // days practised in a row, counted back from the last one
	DoneToday  bool
	Slip       int // days the projected finish moved since the last recorded plan version
	CatchUp    int // minutes per day that would win the slipped days back; 0 if nothing slipped
}

// DayMark is one day on the practice-rhythm strip.
type DayMark struct {
	Date  time.Time
	Done  bool
	Today bool
}

// UnlockedBy lists the steps that are waiting only for the named step.
func (v *View) UnlockedBy(name string) []string {
	var out []string
	for _, st := range v.Steps {
		if st.Open() && len(st.WaitingOn) == 1 && st.WaitingOn[0] == name {
			out = append(out, st.Name)
		}
	}
	return out
}

// Day returns midnight UTC of t's calendar date in t's own location, the
// form every stored date uses, so day arithmetic never crosses a DST change.
func Day(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Build computes the learner's current plan and progress as of now.
func Build(g *skills.Graph, s *State, now time.Time) (*View, error) {
	today := Day(now)
	g = g.WithCustom(s.Custom)
	a, err := plan.Analyse(g, s.input())
	if err != nil {
		return nil, err
	}
	steps, err := plan.Path(g, a, s.Prefer)
	if err != nil {
		return nil, err
	}
	v := &View{State: s, Graph: g, Today: today, Analysis: a, Steps: make([]StepView, len(steps))}
	finished := make(map[skills.ID]bool)
	inPath := make(map[skills.ID]bool, len(steps))
	for i, st := range steps {
		sv := StepView{Step: st, N: i + 1, Status: NotStarted}
		if p, ok := s.Progress[st.Skill]; ok {
			sv.Status, sv.Reason, sv.Evidence, sv.Minutes = p.Status, p.Reason, p.Evidence, p.Minutes
			if p.Status == Completed && p.Achieved < st.Required {
				sv.Status = InProgress
				sv.Reason = fmt.Sprintf("Reopened: you completed this to %s, the plan now asks for %s.", p.Achieved, st.Required)
			}
		}
		finished[st.Skill] = !sv.Open()
		inPath[st.Skill] = true
		v.Steps[i] = sv
	}
	var done float64
	for i := range v.Steps {
		sv := &v.Steps[i]
		for _, p := range sv.Prereqs {
			if inPath[p.ID] && !finished[p.ID] {
				sv.WaitingOn = append(sv.WaitingOn, g.Name(p.ID))
			}
		}
		if sv.Status == Skipped {
			continue
		}
		v.HoursTotal += sv.HoursPlan
		v.HoursLeft += sv.HoursLeft()
		if sv.Status == Completed {
			v.Done++
		}
		done += sv.HoursPlan - sv.HoursLeft()
		if v.Next == nil && sv.Open() && sv.Status != Blocked && !sv.Locked() {
			v.Next = sv
		}
	}
	if v.HoursTotal > 0 {
		v.Percent = int(math.Round(100 * done / v.HoursTotal))
	} else if len(s.Goal.Targets) > 0 {
		v.Percent = 100
	}
	deadline, _ := time.Parse(DateLayout, s.Deadline) // zero time when unset; validated on input
	v.Schedule = plan.NewSchedule(v.HoursLeft, s.MinutesPerDay, today, deadline)
	if v.Next != nil {
		m := plan.NewMission(v.Next.Step, v.Next.Minutes, s.MinutesPerDay)
		v.Mission = &m
	}
	practised := make(map[string]bool, len(s.Days))
	for _, d := range s.Days {
		practised[d] = true
	}
	for i := 6; i >= 0; i-- {
		d := today.AddDate(0, 0, -i)
		mark := DayMark{Date: d, Done: practised[d.Format(DateLayout)], Today: i == 0}
		if mark.Done {
			v.WeekDone++
		}
		v.Week = append(v.Week, mark)
	}
	v.DoneToday = practised[today.Format(DateLayout)]
	// The run counts back from today, or from yesterday while today is still
	// open, so it never reads zero just because today has not happened yet.
	d := today
	if !v.DoneToday {
		d = d.AddDate(0, 0, -1)
	}
	for ; practised[d.Format(DateLayout)]; d = d.AddDate(0, 0, -1) {
		v.Run++
	}
	if v.HoursLeft > 0 {
		last := max(s.LastSession, s.MissedAcked)
		if len(s.Versions) > 0 {
			last = max(last, s.Versions[0].At.Format(DateLayout)) // the clock starts with the first plan
		}
		if t, err := time.Parse(DateLayout, last); err == nil {
			v.MissedDays = max(int(today.Sub(t).Hours()/24)-1, 0)
		}
		if n := len(s.Versions); n > 0 {
			if t, err := time.Parse(DateLayout, s.Versions[n-1].Finish); err == nil {
				v.Slip = int(v.Schedule.Finish.Sub(t).Hours() / 24)
			}
			if days := v.Schedule.Sessions - v.Slip; v.Slip > 0 && days > 0 {
				v.CatchUp = int(math.Ceil(v.HoursLeft * 60 / float64(days)))
			}
		}
	}
	return v, nil
}

// Step returns the path step for a skill.
func (v *View) Step(id skills.ID) (*StepView, bool) {
	for i := range v.Steps {
		if v.Steps[i].Skill == id {
			return &v.Steps[i], true
		}
	}
	return nil, false
}

// Blockers returns the steps the learner marked as blocked.
func (v *View) Blockers() []StepView {
	var out []StepView
	for _, s := range v.Steps {
		if s.Status == Blocked {
			out = append(out, s)
		}
	}
	return out
}

// Compare summarises the plan under each strategy without changing anything.
func (v *View) Compare(base *skills.Graph) []Option {
	var out []Option
	for _, st := range plan.Strategies {
		c := v.State.Clone()
		c.Strategy = st
		o := Option{Strategy: st, Current: st == v.State.Strategy}
		if alt, err := Build(base, c, v.Today); err == nil {
			for _, s := range alt.Steps {
				if s.Open() {
					o.Steps++
				}
			}
			o.Hours, o.Sessions, o.Finish = alt.HoursLeft, alt.Schedule.Sessions, alt.Schedule.Finish
		}
		switch st {
		case plan.Fastest:
			o.Coverage = "Goal skills one level lower (never below Working). Enough to start contributing; expect to lean on docs."
		case plan.Balanced:
			o.Coverage = "Goal skills at the level the goal asks for."
		case plan.Deep:
			o.Coverage = "Goal skills one level higher. For when you will own this area."
		}
		out = append(out, o)
	}
	return out
}

// ---- mutations ----------------------------------------------------------

// ErrInvalid marks input the learner (or the agent) can fix.
var ErrInvalid = errors.New("invalid")

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// SetBasics updates the profile fields that are not skills.
func (s *State) SetBasics(name, role, style string, minutes int, deadline string, today time.Time) error {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 80 || len(role) > 80 || len(style) > 40 {
		return invalid("name is required; name and role are limited to 80 characters")
	}
	if minutes < 5 || minutes > 600 {
		return invalid("daily learning time must be between 5 and 600 minutes")
	}
	if deadline != "" {
		t, err := time.Parse(DateLayout, deadline)
		if err != nil || t.Before(today) {
			return invalid("target date must be a date from today onwards (YYYY-MM-DD)")
		}
	}
	s.Name, s.Role, s.Style = name, strings.TrimSpace(role), style
	s.MinutesPerDay, s.Deadline = minutes, deadline
	return nil
}

// ResolveOrCreate finds a skill by name or alias in the graph or the
// learner's custom skills, and creates a custom skill if there is none.
// Aliases and spelling variants never create duplicates.
func (s *State) ResolveOrCreate(g *skills.Graph, name string) (skills.ID, error) {
	name = strings.TrimSpace(name)
	if skills.Normalize(name) == "" || len(name) > 60 {
		return 0, invalid("skill name must contain letters or digits and be at most 60 characters")
	}
	if id, ok := g.WithCustom(s.Custom).Resolve(name); ok {
		return id, nil
	}
	id := skills.CustomBase
	for _, c := range s.Custom {
		id = max(id, c.ID+1)
	}
	s.Custom = append(s.Custom, skills.Skill{ID: id, Name: name})
	return id, nil
}

// SetClaim records or updates a self-reported skill. Level None removes it.
func (s *State) SetClaim(id skills.ID, level skills.Level, years float64) error {
	if !level.Valid() {
		return invalid("level must be between 0 and 4")
	}
	if years < 0 || years > 60 || math.IsNaN(years) {
		return invalid("years of experience must be between 0 and 60")
	}
	i := slices.IndexFunc(s.Claims, func(c plan.Claim) bool { return c.Skill == id })
	switch {
	case level == skills.None && i >= 0:
		s.Claims = slices.Delete(s.Claims, i, i+1)
	case level == skills.None:
	case i >= 0:
		s.Claims[i].Level, s.Claims[i].Years = level, years
	default:
		s.Claims = append(s.Claims, plan.Claim{Skill: id, Level: level, Years: years})
	}
	return nil
}

// SetGoal replaces the goal. Scope edits belong to the old goal and are
// dropped; progress is kept because it is keyed by skill.
func (s *State) SetGoal(goal Goal) error {
	goal.Name = strings.TrimSpace(goal.Name)
	if goal.Name == "" || len(goal.Name) > 80 {
		return invalid("goal needs a name of at most 80 characters")
	}
	if !slices.Contains([]string{"role", "stack", "project"}, goal.Kind) {
		return invalid("goal kind must be role, stack or project")
	}
	if len(goal.Targets) == 0 {
		return invalid("goal needs at least one target skill")
	}
	seen := make(map[skills.ID]bool)
	for _, t := range goal.Targets {
		if !t.Level.Valid() || t.Level == skills.None {
			return invalid("target levels must be between 1 and 4")
		}
		if seen[t.Skill] {
			return invalid("a goal can list each skill only once")
		}
		seen[t.Skill] = true
	}
	s.Goal = goal
	s.Added, s.Removed, s.Prefer = nil, nil, nil
	return nil
}

// SetStatus records the learner's progress on an open step.
func (s *State) SetStatus(v *View, id skills.ID, status StepStatus, reason string, now time.Time) error {
	step, ok := v.Step(id)
	if !ok {
		return invalid("%s is not a step in the current path", v.Graph.Name(id))
	}
	reason = strings.TrimSpace(reason)
	if len(reason) > 300 {
		return invalid("reason is limited to 300 characters")
	}
	p := s.progress(id)
	switch status {
	case NotStarted, InProgress:
		p.Achieved = min(p.Achieved, step.Have) // reopening withdraws the completion
	case Blocked, Skipped:
		if reason == "" {
			return invalid("say why the step is %s", status)
		}
	case Completed:
		if step.Locked() {
			return invalid("finish %s first", strings.Join(step.WaitingOn, ", "))
		}
		p.Achieved = step.Required
		// The minutes paid for the level just reached. If the step is ever
		// reopened for a higher level, they must not count against the new work.
		p.Banked, p.Minutes = p.Banked+p.Minutes, 0
		if reason == "" {
			reason = "self-reported: all completion criteria confirmed"
		}
		p.Evidence, reason = reason, ""
	default:
		return invalid("unknown status %q", status)
	}
	p.Status, p.Reason, p.Updated = status, reason, now
	return nil
}

// LogSession records a finished learning session on a step. The step must be
// the current next step: a form opened before the plan moved on would
// otherwise book its minutes against a different skill.
func (s *State) LogSession(v *View, skill skills.ID, minutes int, now time.Time) error {
	if v.Next == nil {
		return invalid("there is no open step to work on")
	}
	if v.Next.Skill != skill {
		return invalid("your plan moved on since this page was loaded: the next step is now %s. Nothing was logged", v.Next.Name)
	}
	if minutes < 1 || minutes > 600 {
		return invalid("session length must be between 1 and 600 minutes")
	}
	p := s.progress(v.Next.Skill)
	p.Minutes += minutes
	if p.Status == NotStarted || p.Status == "" {
		p.Status = InProgress
	}
	p.Updated = now
	s.LastSession = v.Today.Format(DateLayout)
	if n := len(s.Days); n == 0 || s.Days[n-1] != s.LastSession {
		s.Days = append(s.Days, s.LastSession)
		s.Days = s.Days[max(len(s.Days)-90, 0):] // the rhythm strip only looks back a week
	}
	return nil
}

// SetCue records when the learner plans to practise ("after my first coffee").
// A plan tied to a moment of the day is easier to keep than a bare intention.
func (s *State) SetCue(cue string) error {
	cue = strings.TrimSpace(cue)
	if len(cue) > 80 {
		return invalid("the cue is limited to 80 characters")
	}
	s.Cue = cue
	return nil
}

// ---- plan revisions -------------------------------------------------------

// Change is one edit to a learning plan. The UI and the agent both express
// plan edits as changes, so both go through the same validation.
type Change struct {
	Op       string  `json:"op"`
	Skill    string  `json:"skill,omitempty"`
	Before   string  `json:"before,omitempty"`
	Level    int     `json:"level,omitempty"`
	Years    float64 `json:"years,omitempty"`
	Minutes  int     `json:"minutes,omitempty"`
	Strategy string  `json:"strategy,omitempty"`
	Reason   string  `json:"reason,omitempty"`
}

// Ops lists the valid change operations.
var Ops = []string{"add_skill", "remove_skill", "skip_step", "set_level", "move_before", "set_minutes", "set_strategy"}

// String describes the change for a human.
func (c Change) String() string {
	switch c.Op {
	case "add_skill":
		return "Add " + c.Skill + " to the plan"
	case "remove_skill":
		return "Remove " + c.Skill + " from the plan"
	case "skip_step":
		return fmt.Sprintf("Skip %s (%s)", c.Skill, c.Reason)
	case "set_level":
		return fmt.Sprintf("Set your %s level to %s", c.Skill, skills.Level(c.Level))
	case "move_before":
		return fmt.Sprintf("Move %s before %s", c.Skill, c.Before)
	case "set_minutes":
		return fmt.Sprintf("Change pace to %d min/day", c.Minutes)
	case "set_strategy":
		return "Switch to the " + c.Strategy + " strategy"
	}
	return "Unknown change " + c.Op
}

// Apply validates the changes against the planner and applies them. It is
// all-or-nothing: on error the state is untouched. Validation errors wrap
// ErrInvalid and are written so the agent can read them and correct itself.
func (s *State) Apply(g *skills.Graph, changes []Change, now time.Time) error {
	if len(changes) == 0 {
		return invalid("no changes given")
	}
	if len(changes) > 10 {
		return invalid("at most 10 changes per revision")
	}
	c := s.Clone()
	for _, ch := range changes {
		v, err := Build(g, c, now)
		if err != nil {
			return err
		}
		if err := c.apply(v, ch, now); err != nil {
			return err
		}
	}
	if _, err := Build(g, c, now); err != nil {
		return invalid("the revised plan cannot be ordered: %v", err)
	}
	*s = *c
	return nil
}

func (s *State) apply(v *View, ch Change, now time.Time) error {
	resolve := func(name string) (skills.ID, error) {
		id, ok := v.Graph.Resolve(name)
		if !ok {
			return 0, invalid("unknown skill %q; use a skill name from the skill graph", name)
		}
		return id, nil
	}
	inAnalysis := func(id skills.ID) bool {
		return slices.ContainsFunc(v.Analysis.Gaps, func(g plan.Gap) bool { return g.Skill == id })
	}
	switch ch.Op {
	case "add_skill":
		id, err := resolve(ch.Skill)
		if err != nil {
			return err
		}
		if inAnalysis(id) {
			return invalid("%s is already part of the analysis", v.Graph.Name(id))
		}
		s.Removed = slices.DeleteFunc(s.Removed, func(x skills.ID) bool { return x == id })
		if !slices.Contains(s.Added, id) {
			s.Added = append(s.Added, id)
		}
	case "remove_skill":
		id, err := resolve(ch.Skill)
		if err != nil {
			return err
		}
		if !inAnalysis(id) {
			return invalid("%s is not part of the analysis", v.Graph.Name(id))
		}
		// Refused whether or not the learner covers the prerequisite today: a
		// removal outlives the claim that made it look harmless, and would
		// then hide the requirement for good.
		for _, st := range v.Steps {
			if st.Open() && slices.ContainsFunc(st.Prereqs, func(p skills.Prereq) bool { return p.ID == id }) {
				return invalid("%s is a prerequisite of %s, which is still in the plan; remove %s first, or skip the %s step with a reason",
					v.Graph.Name(id), st.Name, st.Name, v.Graph.Name(id))
			}
		}
		s.Added = slices.DeleteFunc(s.Added, func(x skills.ID) bool { return x == id })
		if !slices.Contains(s.Removed, id) {
			s.Removed = append(s.Removed, id)
		}
	case "skip_step":
		id, err := resolve(ch.Skill)
		if err != nil {
			return err
		}
		return s.SetStatus(v, id, Skipped, ch.Reason, now)
	case "set_level":
		id, err := resolve(ch.Skill)
		if err != nil {
			return err
		}
		if ch.Level < int(skills.Aware) {
			return invalid("set_level needs a level from 1 (Aware) to 4 (Expert)")
		}
		years := ch.Years
		if i := slices.IndexFunc(s.Claims, func(c plan.Claim) bool { return c.Skill == id }); i >= 0 && years == 0 {
			years = s.Claims[i].Years
		}
		return s.SetClaim(id, skills.Level(ch.Level), years)
	case "move_before":
		id, err := resolve(ch.Skill)
		if err != nil {
			return err
		}
		before, err := resolve(ch.Before)
		if err != nil {
			return err
		}
		a, okA := v.Step(id)
		b, okB := v.Step(before)
		if !okA || !okB || !a.Open() || !b.Open() || id == before {
			return invalid("both %q and %q must be different open steps of the path", ch.Skill, ch.Before)
		}
		prefer := append([]skills.ID{id}, slices.DeleteFunc(slices.Clone(s.Prefer), func(x skills.ID) bool { return x == id })...)
		steps, err := plan.Path(v.Graph, v.Analysis, prefer)
		if err != nil {
			return err
		}
		pos := func(x skills.ID) int {
			return slices.IndexFunc(steps, func(st plan.Step) bool { return st.Skill == x })
		}
		if pos(id) > pos(before) {
			return invalid("cannot move %s before %s: %s must be learned first because prerequisites order it earlier",
				a.Name, b.Name, b.Name)
		}
		s.Prefer = prefer
	case "set_minutes":
		if ch.Minutes < 5 || ch.Minutes > 600 {
			return invalid("minutes per day must be between 5 and 600")
		}
		s.MinutesPerDay = ch.Minutes
	case "set_strategy":
		if !plan.Strategy(ch.Strategy).Valid() {
			return invalid("strategy must be fastest, balanced or deep")
		}
		s.Strategy = plan.Strategy(ch.Strategy)
	default:
		return invalid("unknown op %q; valid ops: %s", ch.Op, strings.Join(Ops, ", "))
	}
	return nil
}

// ---- plan history ---------------------------------------------------------

// Version is a recorded snapshot of the plan and what changed to produce it.
type Version struct {
	N        int           `json:"n"`
	At       time.Time     `json:"at"`
	Cause    string        `json:"cause"`
	Steps    []VStep       `json:"steps"`
	Pace     int           `json:"pace"`
	Goal     string        `json:"goal"`
	Strategy plan.Strategy `json:"strategy"`
	Deadline string        `json:"deadline,omitempty"`
	Hours    float64       `json:"hours"`
	Finish   string        `json:"finish"`
	Changes  []string      `json:"changes"`
}

// VStep is one step of a recorded plan version.
type VStep struct {
	Skill   skills.ID    `json:"skill"`
	Name    string       `json:"name"`
	Level   skills.Level `json:"level"`
	Hours   float64      `json:"hours"`
	Skipped bool         `json:"skipped,omitempty"`
}

const maxVersions = 50

// Record appends a plan version if the plan differs from the last recorded
// one, or always when force is set (used for schedule events such as missed
// sessions, which move dates without changing steps). It reports whether a
// version was added.
func (s *State) Record(v *View, cause string, force bool, now time.Time) bool {
	next := snapshot(v, now)
	next.Cause = cause
	var prev Version
	if n := len(s.Versions); n > 0 {
		prev = s.Versions[n-1]
	}
	next.N = prev.N + 1
	next.Changes = diff(prev, next)
	if len(next.Changes) == 0 && !force {
		return false
	}
	kept := 0
	for _, st := range v.Steps {
		if st.Status == Completed {
			kept++
		}
	}
	if kept > 0 && prev.N > 0 {
		next.Changes = append(next.Changes, fmt.Sprintf("Kept %d completed step(s) and all logged minutes.", kept))
	}
	s.Versions = append(s.Versions, next)
	if extra := len(s.Versions) - maxVersions; extra > 0 {
		s.Versions = slices.Delete(s.Versions, 0, extra)
	}
	return true
}

func snapshot(v *View, now time.Time) Version {
	ver := Version{
		At: now, Pace: v.State.MinutesPerDay,
		Goal: v.State.Goal.Name, Strategy: v.State.Strategy, Deadline: v.State.Deadline,
		Hours: v.HoursLeft, Finish: v.Schedule.Finish.Format(DateLayout),
	}
	for _, st := range v.Steps {
		ver.Steps = append(ver.Steps, VStep{
			Skill: st.Skill, Name: st.Name, Level: st.Required,
			Hours: math.Round(st.HoursPlan*10) / 10, Skipped: st.Status == Skipped,
		})
	}
	return ver
}

func diff(prev, next Version) []string {
	var out []string
	if prev.N == 0 {
		if len(next.Steps) == 0 {
			return nil
		}
		return []string{fmt.Sprintf("First plan: %d steps, %.1f h.", len(next.Steps), next.Hours)}
	}
	old := make(map[skills.ID]VStep, len(prev.Steps))
	for _, st := range prev.Steps {
		old[st.Skill] = st
	}
	var common []skills.ID
	for _, st := range next.Steps {
		was, ok := old[st.Skill]
		delete(old, st.Skill)
		switch {
		case !ok:
			out = append(out, fmt.Sprintf("Added %s to %s (%.1f h).", st.Name, st.Level, st.Hours))
			continue
		case st.Skipped && !was.Skipped:
			out = append(out, fmt.Sprintf("Skipped %s (saves %.1f h).", st.Name, st.Hours))
		case !st.Skipped && was.Skipped:
			out = append(out, fmt.Sprintf("Restored %s (%.1f h).", st.Name, st.Hours))
		case st.Level != was.Level || st.Hours != was.Hours:
			out = append(out, fmt.Sprintf("%s: %s, %.1f h -> %s, %.1f h.", st.Name, was.Level, was.Hours, st.Level, st.Hours))
		}
		common = append(common, st.Skill)
	}
	var before []skills.ID
	for _, st := range prev.Steps {
		if _, gone := old[st.Skill]; gone {
			out = append(out, fmt.Sprintf("Removed %s (%.1f h).", st.Name, st.Hours))
		} else {
			before = append(before, st.Skill)
		}
	}
	if !slices.Equal(before, common) {
		names := make([]string, len(next.Steps))
		for i, st := range next.Steps {
			names[i] = st.Name
		}
		out = append(out, "New order: "+strings.Join(names, " -> ")+".")
	}
	if prev.Goal != next.Goal {
		out = append(out, fmt.Sprintf("Goal: %s -> %s.", prev.Goal, next.Goal))
	}
	if prev.Strategy != next.Strategy {
		out = append(out, fmt.Sprintf("Strategy: %s -> %s.", prev.Strategy, next.Strategy))
	}
	if prev.Deadline != next.Deadline {
		out = append(out, fmt.Sprintf("Target date: %s -> %s.", cmp.Or(prev.Deadline, "none"), cmp.Or(next.Deadline, "none")))
	}
	if prev.Pace != next.Pace {
		out = append(out, fmt.Sprintf("Pace %d -> %d min/day; projected finish %s -> %s.", prev.Pace, next.Pace, prev.Finish, next.Finish))
	}
	return out
}

// Preview returns what applying the changes would do to the plan, without
// applying them. The error is the same one Apply would return.
func (s *State) Preview(g *skills.Graph, changes []Change, now time.Time) ([]string, error) {
	cur, err := Build(g, s, now)
	if err != nil {
		return nil, err
	}
	c := s.Clone()
	if err := c.Apply(g, changes, now); err != nil {
		return nil, err
	}
	after, err := Build(g, c, now)
	if err != nil {
		return nil, err
	}
	before, next := snapshot(cur, now), snapshot(after, now)
	before.N, next.N = 1, 2
	out := diff(before, next)
	return append(out, fmt.Sprintf("Remaining effort %.1f h -> %.1f h; projected finish %s -> %s.",
		cur.HoursLeft, after.HoursLeft, before.Finish, next.Finish)), nil
}

// ---- agent records --------------------------------------------------------

// Proposal is a plan revision waiting for the learner's decision.
type Proposal struct {
	ID      string    `json:"id"`
	At      time.Time `json:"at"`
	Source  string    `json:"source"` // "strategist" or "assessment"
	Basis   string    `json:"basis"`  // fingerprint of the plan it was validated against
	Reason  string    `json:"reason"`
	Changes []Change  `json:"changes"`
	Preview []string  `json:"preview"`
	Status  string    `json:"status"` // pending, applied, rejected, stale
}

// ToolCall is the visible evidence of one tool the agent used.
type ToolCall struct {
	Tool   string `json:"tool"`
	Args   string `json:"args"`
	Result string `json:"result"`
	OK     bool   `json:"ok"`
}

// AgentRun is one question to the strategist and what came back.
type AgentRun struct {
	At         time.Time  `json:"at"`
	Question   string     `json:"question"`
	Answer     string     `json:"answer"`
	Mode       string     `json:"mode"` // "llm" or "fallback"
	Failure    string     `json:"failure,omitempty"`
	Model      string     `json:"model,omitempty"`
	Millis     int64      `json:"millis"`
	Calls      []ToolCall `json:"calls,omitempty"`
	ProposalID string     `json:"proposal_id,omitempty"`
}

// Assessment is an AI-generated check of one skill and its provisional result.
type Assessment struct {
	ID        string       `json:"id"` // random; a result is only written back to the quiz it was computed for
	At        time.Time    `json:"at"`
	Level     skills.Level `json:"level"` // the level the questions were written for
	Questions []string     `json:"questions"`
	Answers   []string     `json:"answers,omitempty"`
	Score     int          `json:"score,omitempty"` // 0..100, set once graded
	Feedback  string       `json:"feedback,omitempty"`
	Graded    bool         `json:"graded,omitempty"`
}

const maxRuns = 20

// fingerprint identifies a plan: its steps, their levels and order, what is
// skipped, the pace and the strategy. Progress on steps does not change it.
func fingerprint(v *View) string {
	snap := snapshot(v, time.Time{})
	return fmt.Sprint(snap.Steps, snap.Pace, v.State.Strategy)
}

// Propose validates changes against the current plan and returns a proposal
// bound to that plan. Nothing is stored or applied. The error is the one
// Apply would return.
func (s *State) Propose(g *skills.Graph, source, reason string, changes []Change, now time.Time) (*Proposal, error) {
	preview, err := s.Preview(g, changes, now)
	if err != nil {
		return nil, err
	}
	v, err := Build(g, s, now)
	if err != nil {
		return nil, err
	}
	return &Proposal{At: now, Source: source, Reason: reason, Changes: changes, Preview: preview, Basis: fingerprint(v)}, nil
}

// AddRun stores an agent run and its proposal, if any.
func (s *State) AddRun(run AgentRun, p *Proposal) {
	if p != nil {
		p.ID = fmt.Sprintf("p%d", len(s.Proposals)+1)
		p.Status = "pending"
		run.ProposalID = p.ID
		s.Proposals = append(s.Proposals, *p)
	}
	s.Runs = append(s.Runs, run)
	if extra := len(s.Runs) - maxRuns; extra > 0 {
		s.Runs = slices.Delete(s.Runs, 0, extra)
	}
}

// Decide applies or rejects a pending proposal. A proposal is only good for
// the plan it was validated against: if the goal, scope, pace or strategy
// changed since — or another proposal was applied — it is marked stale and
// refused, because its reason and its evidence were about a different plan.
func (s *State) Decide(g *skills.Graph, id string, accept bool, now time.Time) (*Proposal, error) {
	i := slices.IndexFunc(s.Proposals, func(p Proposal) bool { return p.ID == id })
	if i < 0 || s.Proposals[i].Status != "pending" {
		return nil, invalid("proposal is not pending")
	}
	p := s.Proposals[i]
	if !accept {
		s.Proposals[i].Status = "rejected"
		return &s.Proposals[i], nil
	}
	v, err := Build(g, s, now)
	if err != nil {
		return nil, err
	}
	if p.Basis != fingerprint(v) {
		s.Proposals[i].Status = "stale"
		return &s.Proposals[i], invalid("the plan changed since this was proposed, so it no longer applies; ask again")
	}
	if err := s.Apply(g, p.Changes, now); err != nil {
		s.Proposals[i].Status = "stale"
		return &s.Proposals[i], err
	}
	s.Proposals[i].Status = "applied" // Apply replaced *s, so index into the new slice
	for j := range s.Proposals {      // the others were made for the plan that just changed
		if s.Proposals[j].Status == "pending" {
			s.Proposals[j].Status = "stale"
		}
	}
	return &s.Proposals[i], nil
}

// Pending returns the proposals waiting for a decision, newest first.
func (s *State) Pending() []Proposal {
	var out []Proposal
	for i := len(s.Proposals) - 1; i >= 0; i-- {
		if s.Proposals[i].Status == "pending" {
			out = append(out, s.Proposals[i])
		}
	}
	return out
}
