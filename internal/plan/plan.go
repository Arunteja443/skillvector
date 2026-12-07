// Package plan is the deterministic core: gap analysis, transfer credit,
// dependency-ordered learning paths and scheduling. It is pure — no I/O, no
// clock, no LLM — so the same input always gives the same plan.
package plan

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"skillvector/internal/skills"
)

// Claim is a self-reported skill.
type Claim struct {
	Skill skills.ID    `json:"skill"`
	Level skills.Level `json:"level"`
	Years float64      `json:"years"`
}

// Target is a skill the goal requires at a level.
type Target struct {
	Skill skills.ID    `json:"skill"`
	Level skills.Level `json:"level"`
}

// Strategy trades depth for speed.
type Strategy string

const (
	Fastest  Strategy = "fastest"
	Balanced Strategy = "balanced"
	Deep     Strategy = "deep"
)

// Strategies lists the strategies in display order.
var Strategies = []Strategy{Fastest, Balanced, Deep}

// Valid reports whether s is a known strategy.
func (s Strategy) Valid() bool { return s == Fastest || s == Balanced || s == Deep }

// Input is everything the planner needs to know about a learner.
type Input struct {
	Claims   []Claim
	Targets  []Target
	Added    []skills.ID                // skills the learner added to the analysis
	Removed  []skills.ID                // skills the learner removed from the analysis
	Achieved map[skills.ID]skills.Level // levels reached by completing steps
	Strategy Strategy
}

// Kind says why a skill is part of the analysis.
type Kind string

const (
	KindTarget Kind = "goal"
	KindAdded  Kind = "added"
	KindPrereq Kind = "prerequisite"
)

// Status is how much of a required skill the learner already covers.
type Status string

const (
	Met     Status = "met"
	Partial Status = "partial"
	Missing Status = "missing"
)

// Credit is transfer credit from a skill the learner already has.
type Credit struct {
	From    skills.ID
	Level   skills.Level
	Saving  float64 // share of effort saved, 0..1
	Basis   string
	Carries string
	Differs string
}

// Gap is the analysis of one required skill.
type Gap struct {
	Skill      skills.ID
	Name       string
	Kind       Kind
	Required   skills.Level
	Have       skills.Level // from claims and inference, after the experience cap
	Claimed    skills.Level // what the learner said, before the cap
	HaveNote   string       // where Have comes from, when it is not a plain claim
	Achieved   skills.Level // reached through completed steps
	Status     Status
	Why        string
	Prereqs    []skills.Prereq // direct prerequisites that are also in the analysis
	Credit     *Credit
	HoursFull  float64 // effort from zero, no credit
	HoursPlan  float64 // effort this learner needs: existing level and transfer credit applied
	Hours      float64 // HoursPlan minus what completed steps already covered
	HoursSaved float64 // HoursFull - HoursPlan
}

// Analysis is the result of comparing a learner with a goal.
type Analysis struct {
	Gaps          []Gap // every required skill, met or not, in a stable order
	HoursFromZero float64
	HoursLeft     float64
	HoursSaved    float64
	KnownShare    float64 // 0..1: share of the goal already covered
}

// cumulative share of BaseHours needed to reach each level from None.
var effort = [...]float64{0, 0.15, 0.45, 1, 1.6}

func hoursBetween(base float64, from, to skills.Level) float64 {
	if to <= from {
		return 0
	}
	return base * (effort[to.Clamp()] - effort[from.Clamp()])
}

// ExperienceCap is the highest level a claim is trusted at for the given
// years of experience. Self-reported expertise with little practice is
// treated as a lower level until evidence says otherwise.
func ExperienceCap(years float64) skills.Level {
	switch {
	case years < 0.5:
		return skills.Aware
	case years < 1.5:
		return skills.Working
	case years < 3:
		return skills.Proficient
	default:
		return skills.Expert
	}
}

type known struct {
	level   skills.Level
	claimed skills.Level
	note    string
}

// knowledge turns claims into trusted levels and infers prerequisites:
// working knowledge of a skill implies its prerequisites one level lower.
func knowledge(g *skills.Graph, claims []Claim) map[skills.ID]known {
	out := make(map[skills.ID]known, len(claims))
	for _, c := range claims {
		k := known{level: min(c.Level, ExperienceCap(c.Years)), claimed: c.Level}
		if k.level < c.Level {
			k.note = fmt.Sprintf("claimed %s, counted as %s for %.4g yr of experience", c.Level, k.level, c.Years)
		}
		if k.level > out[c.Skill].level {
			out[c.Skill] = k
		}
	}
	var infer func(id skills.ID, level skills.Level, via string)
	infer = func(id skills.ID, level skills.Level, via string) {
		for _, p := range g.Prereqs(id) {
			if l := level - 1; l > out[p.ID].level {
				out[p.ID] = known{level: l, claimed: out[p.ID].claimed, note: "inferred from " + via}
				infer(p.ID, l, via)
			}
		}
	}
	for _, c := range claims {
		infer(c.Skill, out[c.Skill].level, g.Name(c.Skill))
	}
	return out
}

// Analyse compares the learner with the goal. It returns an error for input
// that refers to unknown skills or invalid levels.
func Analyse(g *skills.Graph, in Input) (Analysis, error) {
	if in.Strategy == "" {
		in.Strategy = Balanced
	}
	if !in.Strategy.Valid() {
		return Analysis{}, fmt.Errorf("plan: unknown strategy %q", in.Strategy)
	}
	for _, c := range in.Claims {
		if _, ok := g.Skill(c.Skill); !ok {
			return Analysis{}, fmt.Errorf("plan: claim for unknown skill %d", c.Skill)
		}
		if !c.Level.Valid() || c.Years < 0 || c.Years > 60 {
			return Analysis{}, fmt.Errorf("plan: invalid level or years for %s", g.Name(c.Skill))
		}
	}
	removed := make(map[skills.ID]bool, len(in.Removed))
	for _, id := range in.Removed {
		removed[id] = true
	}

	type need struct {
		level skills.Level
		kind  Kind
		why   string
	}
	needs := make(map[skills.ID]*need)
	var order []skills.ID
	var require func(id skills.ID, level skills.Level, kind Kind, why string)
	require = func(id skills.ID, level skills.Level, kind Kind, why string) {
		if removed[id] {
			return
		}
		n, seen := needs[id]
		if !seen {
			n = &need{kind: kind, why: why}
			needs[id] = n
			order = append(order, id)
		}
		if kind == KindTarget && n.kind != KindTarget || kind == KindAdded && n.kind == KindPrereq {
			n.kind, n.why = kind, why
		}
		if level <= n.level {
			return
		}
		n.level = level
		for _, p := range g.Prereqs(id) {
			why := fmt.Sprintf("Foundation for %s (%s: %s).", g.Name(id), p.Source, p.Why)
			require(p.ID, min(level, skills.Working), KindPrereq, why)
		}
	}
	for _, t := range in.Targets {
		if _, ok := g.Skill(t.Skill); !ok {
			return Analysis{}, fmt.Errorf("plan: target is unknown skill %d", t.Skill)
		}
		if !t.Level.Valid() || t.Level == skills.None {
			return Analysis{}, fmt.Errorf("plan: invalid target level for %s", g.Name(t.Skill))
		}
		level := t.Level
		switch in.Strategy {
		case Fastest:
			level = max(level-1, min(level, skills.Working))
		case Deep:
			level = min(level+1, skills.Expert)
		}
		require(t.Skill, level, KindTarget, fmt.Sprintf("Your goal needs this at %s level.", level))
	}
	for _, id := range in.Added {
		if _, ok := g.Skill(id); !ok {
			return Analysis{}, fmt.Errorf("plan: added unknown skill %d", id)
		}
		require(id, skills.Working, KindAdded, "You added this to the analysis.")
	}

	have := knowledge(g, in.Claims)
	var a Analysis
	for _, id := range order {
		n := needs[id]
		k := have[id]
		gap := Gap{
			Skill: id, Name: g.Name(id), Kind: n.kind, Required: n.level, Why: n.why,
			Have: k.level, Claimed: k.claimed, HaveNote: k.note, Achieved: in.Achieved[id],
		}
		switch {
		case gap.Have >= gap.Required:
			gap.Status = Met
		case gap.Have > skills.None:
			gap.Status = Partial
		default:
			gap.Status = Missing
		}
		for _, p := range g.Prereqs(id) {
			if _, ok := needs[p.ID]; ok {
				gap.Prereqs = append(gap.Prereqs, p)
			}
		}
		base := g.BaseHours(id)
		gap.HoursFull = hoursBetween(base, skills.None, gap.Required)
		if gap.Status != Met {
			gap.Credit = bestCredit(g, id, in.Claims, have)
			keep := 1.0
			if gap.Credit != nil {
				keep -= gap.Credit.Saving
			}
			gap.HoursPlan = keep * hoursBetween(base, gap.Have, gap.Required)
			gap.Hours = keep * hoursBetween(base, max(gap.Have, gap.Achieved), gap.Required)
		}
		gap.HoursSaved = gap.HoursFull - gap.HoursPlan
		a.Gaps = append(a.Gaps, gap)
		a.HoursFromZero += gap.HoursFull
		a.HoursLeft += gap.Hours
		a.HoursSaved += gap.HoursSaved
	}
	if a.HoursFromZero > 0 {
		a.KnownShare = a.HoursSaved / a.HoursFromZero
	}
	return a, nil
}

// bestCredit picks the claimed skill that saves the most effort on id.
// Only skills held at Working level or above earn credit.
func bestCredit(g *skills.Graph, id skills.ID, claims []Claim, have map[skills.ID]known) *Credit {
	var best *Credit
	for _, c := range claims {
		level := have[c.Skill].level
		t, ok := g.Transfer(c.Skill, id)
		if !ok || level < skills.Working {
			continue
		}
		saving := t.Factor * math.Min(1, float64(level)/float64(skills.Proficient))
		if best == nil || saving > best.Saving {
			best = &Credit{From: c.Skill, Level: level, Saving: saving, Basis: t.Basis, Carries: t.Carries, Differs: t.Differs}
		}
	}
	return best
}

// Step is one stop on the learning path: one skill taken to its required level.
type Step struct {
	Gap
	From      skills.Level
	Objective string
	Exercise  string
	Criteria  []string
	Outcome   string
	Resource  string
	Transfer  string // what to reuse and what to watch out for; "" if no credit
}

// ErrCycle is returned when prerequisites cannot be ordered.
var ErrCycle = errors.New("plan: prerequisite cycle")

// Path orders the unmet gaps so every prerequisite comes before the skill
// that needs it. Among steps that are ready at the same time, the learner's
// preferred order wins, then the order the goal lists its targets in.
func Path(g *skills.Graph, a Analysis, prefer []skills.ID) ([]Step, error) {
	rank := make(map[skills.ID]int)
	for i, id := range prefer {
		if _, dup := rank[id]; !dup {
			rank[id] = i - len(prefer) // preferred skills sort before everything else
		}
	}
	open := make(map[skills.ID]Gap)
	for i, gap := range a.Gaps {
		if gap.Status == Met {
			continue
		}
		open[gap.Skill] = gap
		if _, ok := rank[gap.Skill]; !ok {
			rank[gap.Skill] = i
		}
	}
	// A prerequisite inherits the best rank of anything that depends on it,
	// so it is scheduled right before the skill it unlocks.
	var lift func(id skills.ID, r int)
	lift = func(id skills.ID, r int) {
		for _, p := range open[id].Prereqs {
			if _, ok := open[p.ID]; ok && r < rank[p.ID] {
				rank[p.ID] = r
				lift(p.ID, r)
			}
		}
	}
	waiting := make(map[skills.ID]int, len(open))
	for id, gap := range open {
		lift(id, rank[id])
		for _, p := range gap.Prereqs {
			if _, ok := open[p.ID]; ok {
				waiting[id]++
			}
		}
	}

	steps := make([]Step, 0, len(open))
	done := make(map[skills.ID]bool, len(open))
	for len(steps) < len(open) {
		var ready []skills.ID
		for id := range open {
			if !done[id] && waiting[id] == 0 {
				ready = append(ready, id)
			}
		}
		if len(ready) == 0 {
			var stuck []string
			for id := range open {
				if !done[id] {
					stuck = append(stuck, g.Name(id))
				}
			}
			sort.Strings(stuck)
			return nil, fmt.Errorf("%w among %s", ErrCycle, strings.Join(stuck, ", "))
		}
		sort.Slice(ready, func(i, j int) bool {
			if rank[ready[i]] != rank[ready[j]] {
				return rank[ready[i]] < rank[ready[j]]
			}
			return ready[i] < ready[j]
		})
		next := ready[0]
		done[next] = true
		steps = append(steps, describe(g, open[next]))
		for id, gap := range open {
			for _, p := range gap.Prereqs {
				if p.ID == next && !done[id] {
					waiting[id]--
				}
			}
		}
	}
	return steps, nil
}

// describe fills in the teaching content of a step from templates. The text
// is deliberately generic; the agent can sharpen it but never has to.
func describe(g *skills.Graph, gap Gap) Step {
	s := Step{Gap: gap, From: max(gap.Have, gap.Achieved), Resource: g.Doc(gap.Skill)}
	name := gap.Name
	s.Objective = fmt.Sprintf("Take %s from %s to %s.", name, s.From, gap.Required)
	switch gap.Required {
	case skills.Aware:
		s.Exercise = fmt.Sprintf("Read an overview of %s and explain in five sentences what it is for and when not to use it.", name)
		s.Criteria = []string{"You can explain the core idea without notes", "You can name one alternative and the trade-off"}
		s.Outcome = fmt.Sprintf("You can follow a conversation about %s and know where it fits.", name)
	case skills.Working:
		s.Exercise = fmt.Sprintf("Build one small, working thing with %s end to end, following the official getting-started guide, then change it in a way the guide does not cover.", name)
		s.Criteria = []string{"It runs from a clean checkout", "You made one change beyond the tutorial", "You can explain every line you wrote"}
		s.Outcome = fmt.Sprintf("You can do routine tasks in %s with the docs open.", name)
	case skills.Proficient:
		s.Exercise = fmt.Sprintf("Build a small but realistic feature with %s: handle errors, write tests for it, and review it against the community style guide.", name)
		s.Criteria = []string{"Tests cover the happy path and one failure", "Errors are handled the idiomatic way", "A linter or formatter passes", "You can justify the structure to a reviewer"}
		s.Outcome = fmt.Sprintf("You can deliver production work in %s without supervision.", name)
	default:
		s.Exercise = fmt.Sprintf("Take something you built with %s and make it better in a measurable way: profile it, fix the bottleneck, and write up the trade-offs.", name)
		s.Criteria = []string{"You measured before and after", "You can teach the trade-off to a colleague", "You reviewed someone else's code or a well-known open-source project"}
		s.Outcome = fmt.Sprintf("You can make design decisions in %s and mentor others.", name)
	}
	if c := gap.Credit; c != nil {
		s.Transfer = fmt.Sprintf("You know %s, so reuse %s. Slow down for %s.", g.Name(c.From), c.Carries, c.Differs)
	}
	return s
}

// Schedule is the calendar view of the remaining effort.
type Schedule struct {
	Sessions      int       // sessions left at the current pace
	Finish        time.Time // projected date of the last session
	MinutesNeeded int       // minutes per day needed to hit the deadline; 0 if no deadline
	OnTrack       bool      // false when a deadline is set and the pace misses it
}

// NewSchedule lays the remaining hours out over one session per day starting
// today. deadline may be the zero time for "no deadline".
func NewSchedule(hoursLeft float64, minutesPerDay int, today, deadline time.Time) Schedule {
	s := Schedule{OnTrack: true, Finish: today}
	if minutesPerDay <= 0 || hoursLeft <= 0 {
		return s
	}
	minutes := hoursLeft * 60
	s.Sessions = int(math.Ceil(minutes / float64(minutesPerDay)))
	s.Finish = today.AddDate(0, 0, s.Sessions-1)
	if !deadline.IsZero() {
		days := int(deadline.Sub(today).Hours()/24) + 1
		if days < 1 {
			days = 1
		}
		s.MinutesNeeded = int(math.Ceil(minutes / float64(days)))
		s.OnTrack = !s.Finish.After(deadline)
	}
	return s
}

// Mission is the piece of a step that fits into one session.
type Mission struct {
	Skill    skills.ID
	Name     string
	Session  int // 1-based
	Sessions int
	Minutes  int
	Phase    string
	Task     string
	// NextPhase and ToNext give a nearer milestone than the end of the step:
	// the phase that follows and the sessions left until it. Empty and 0 in
	// the last phase.
	NextPhase string
	ToNext    int
}

// NewMission sizes the next session of a step to the learner's daily budget.
func NewMission(s Step, minutesDone, minutesPerDay int) Mission {
	total := max(int(math.Ceil(s.Hours*60)), 1) // what is still open, so a reopened step starts a fresh count
	per := max(minutesPerDay, 1)
	m := Mission{
		Skill: s.Skill, Name: s.Name, Minutes: per,
		Sessions: int(math.Ceil(float64(total) / float64(per))),
	}
	if left := total - minutesDone; left > 0 {
		m.Minutes = min(per, left)
	}
	m.Session = min(minutesDone/per+1, m.Sessions)
	until := func(share float64, phase string) {
		m.NextPhase = phase
		m.ToNext = max(int(math.Ceil((share*float64(total)-float64(minutesDone))/float64(per))), 1)
	}
	switch share := float64(minutesDone) / float64(total); {
	case share < 0.25:
		m.Phase = "Orient"
		until(0.25, "Build")
		m.Task = "Skim the official introduction and write down the five concepts you will need."
		if s.Transfer != "" {
			m.Task = "Map it onto what you know. " + s.Transfer
		}
	case share < 0.8:
		m.Phase = "Build"
		until(0.8, "Verify")
		m.Task = s.Exercise
	default:
		m.Phase = "Verify"
		m.Task = "Check your work against the completion criteria: " + strings.Join(s.Criteria, "; ") + "."
	}
	return m
}
