// Package skills loads the official Proxify skill graph and layers this
// project's supplemental model (prerequisites, transfer, effort) on top of it.
//
// The two sources are never mixed silently: every relationship carries a
// Source so callers can show where it came from.
package skills

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

//go:embed supplement.json
var supplementJSON []byte

// ID identifies a skill. Official IDs come from skills.json; custom,
// user-defined skills are allocated from CustomBase upwards.
type ID int

// CustomBase is the first ID used for user-defined skills.
const CustomBase ID = 100000

// Level is a proficiency level from None (0) to Expert (4).
type Level int

const (
	None Level = iota
	Aware
	Working
	Proficient
	Expert
)

var levelNames = [...]string{"None", "Aware", "Working", "Proficient", "Expert"}

func (l Level) String() string {
	if l < None || l > Expert {
		return fmt.Sprintf("Level(%d)", int(l))
	}
	return levelNames[l]
}

// Valid reports whether l is one of the five defined levels.
func (l Level) Valid() bool { return l >= None && l <= Expert }

// Clamp returns l limited to the valid range.
func (l Level) Clamp() Level { return min(max(l, None), Expert) }

// Skill is one node of the graph.
type Skill struct {
	ID       ID     `json:"id"`
	Name     string `json:"name"`
	ParentID *ID    `json:"parent_id"`
}

// Source says where a relationship comes from.
type Source string

const (
	Official     Source = "official"
	Supplemental Source = "supplemental"
)

// Prereq is a skill that should be learned before another one.
type Prereq struct {
	ID     ID
	Source Source
	Why    string
}

// Transfer describes how much knowing one skill shortens learning another.
type Transfer struct {
	Factor  float64 // share of the effort saved at full proficiency in the source skill
	Basis   string  // human-readable origin of the factor
	Carries string
	Differs string
}

// Goal is a preset learning goal: a role, a stack or a project.
type Goal struct {
	ID      string
	Kind    string
	Name    string
	Targets []GoalTarget
}

// GoalTarget is a skill a goal requires at a level.
type GoalTarget struct {
	Skill ID
	Level Level
}

// Graph is the immutable skill graph. It is safe for concurrent use.
type Graph struct {
	skills   map[ID]Skill
	names    map[string]ID // normalised name or alias -> ID
	prereqs  map[ID][]Prereq
	pairs    map[[2]ID]Transfer
	groups   map[ID][]group
	sibling  float64
	hours    map[ID]float64
	defHours float64
	docs     map[ID]string
	goals    []Goal
}

type group struct {
	Transfer
	members map[ID]bool
}

type supplement struct {
	Aliases         map[string]string `json:"aliases"`
	NotPrerequisite []struct {
		Skill, Parent string
	} `json:"not_prerequisite"`
	Prerequisites []struct {
		Skill, Requires, Why string
	} `json:"prerequisites"`
	TransferGroups []struct {
		Name             string
		Factor           float64
		Skills           []string
		Carries, Differs string
	} `json:"transfer_groups"`
	Transfers []struct {
		A, B             string
		Factor           float64
		Carries, Differs string
	} `json:"transfers"`
	SiblingFactor float64 `json:"sibling_factor"`
	Hours         struct {
		Default float64
		BySkill map[string]float64 `json:"by_skill"`
	} `json:"hours"`
	Docs  map[string]string `json:"docs"`
	Goals []struct {
		ID, Kind, Name string
		Targets        [][2]any
	} `json:"goals"`
}

// Load builds the graph from the official skills.json bytes and the embedded
// supplement. It fails if the supplement refers to a skill the official graph
// does not have, or if the combined prerequisites contain a cycle.
func Load(official []byte) (*Graph, error) {
	return load(official, supplementJSON)
}

func load(official, extra []byte) (*Graph, error) {
	var list []Skill
	if err := json.Unmarshal(official, &list); err != nil {
		return nil, fmt.Errorf("skills: parse official graph: %w", err)
	}
	g := &Graph{
		skills:  make(map[ID]Skill, len(list)),
		names:   make(map[string]ID, len(list)),
		prereqs: make(map[ID][]Prereq),
		pairs:   make(map[[2]ID]Transfer),
		groups:  make(map[ID][]group),
		hours:   make(map[ID]float64),
		docs:    make(map[ID]string),
	}
	for _, s := range list {
		if _, dup := g.skills[s.ID]; dup {
			return nil, fmt.Errorf("skills: duplicate id %d", s.ID)
		}
		g.skills[s.ID] = s
		g.names[Normalize(s.Name)] = s.ID
	}

	var sup supplement
	if err := json.Unmarshal(extra, &sup); err != nil {
		return nil, fmt.Errorf("skills: parse supplement: %w", err)
	}
	// id resolves a supplement name; the first failure is kept and reported once.
	var bad error
	id := func(name string) ID {
		v, ok := g.names[Normalize(name)]
		if !ok && bad == nil {
			bad = fmt.Errorf("skills: supplement refers to unknown skill %q", name)
		}
		return v
	}

	notPrereq := make(map[[2]ID]bool)
	for _, n := range sup.NotPrerequisite {
		notPrereq[[2]ID{id(n.Skill), id(n.Parent)}] = true
	}
	for _, s := range list {
		if s.ParentID == nil {
			continue
		}
		if _, ok := g.skills[*s.ParentID]; !ok {
			return nil, fmt.Errorf("skills: %q has unknown parent %d", s.Name, *s.ParentID)
		}
		if notPrereq[[2]ID{s.ID, *s.ParentID}] {
			continue
		}
		g.prereqs[s.ID] = append(g.prereqs[s.ID], Prereq{
			ID: *s.ParentID, Source: Official, Why: "its parent in the official skill graph",
		})
	}
	for _, p := range sup.Prerequisites {
		g.prereqs[id(p.Skill)] = append(g.prereqs[id(p.Skill)], Prereq{ID: id(p.Requires), Source: Supplemental, Why: p.Why})
	}
	for _, t := range sup.Transfers {
		tr := Transfer{Factor: t.Factor, Basis: "supplemental pairing", Carries: t.Carries, Differs: t.Differs}
		g.pairs[[2]ID{id(t.A), id(t.B)}] = tr
		g.pairs[[2]ID{id(t.B), id(t.A)}] = tr
	}
	for _, tg := range sup.TransferGroups {
		gr := group{
			Transfer: Transfer{Factor: tg.Factor, Basis: "supplemental group: " + tg.Name, Carries: tg.Carries, Differs: tg.Differs},
			members:  make(map[ID]bool, len(tg.Skills)),
		}
		for _, n := range tg.Skills {
			gr.members[id(n)] = true
		}
		for m := range gr.members {
			g.groups[m] = append(g.groups[m], gr)
		}
	}
	for alias, name := range sup.Aliases {
		g.names[Normalize(alias)] = id(name)
	}
	for name, h := range sup.Hours.BySkill {
		g.hours[id(name)] = h
	}
	for name, url := range sup.Docs {
		g.docs[id(name)] = url
	}
	for _, sg := range sup.Goals {
		goal := Goal{ID: sg.ID, Kind: sg.Kind, Name: sg.Name}
		for _, t := range sg.Targets {
			name, _ := t[0].(string)
			lvl, _ := t[1].(float64)
			if !Level(lvl).Valid() || lvl == 0 {
				return nil, fmt.Errorf("skills: goal %q has invalid level for %q", sg.Name, name)
			}
			goal.Targets = append(goal.Targets, GoalTarget{Skill: id(name), Level: Level(lvl)})
		}
		g.goals = append(g.goals, goal)
	}
	if bad != nil {
		return nil, bad
	}
	g.sibling = sup.SiblingFactor
	g.defHours = sup.Hours.Default
	if g.defHours <= 0 {
		return nil, fmt.Errorf("skills: supplement default hours must be positive")
	}
	if cyc := g.cycle(); cyc != nil {
		return nil, fmt.Errorf("skills: prerequisite cycle: %s", g.join(cyc))
	}
	return g, nil
}

// Normalize folds a skill name for matching: case, spaces and punctuation are
// ignored, but '+' and '#' are kept so C, C++ and C# stay distinct.
func Normalize(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '+' || r == '#' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// WithCustom returns a graph that also knows the given user-defined skills.
// Custom skills have no relationships. The receiver is not modified.
func (g *Graph) WithCustom(custom []Skill) *Graph {
	if len(custom) == 0 {
		return g
	}
	c := *g
	c.skills = make(map[ID]Skill, len(g.skills)+len(custom))
	c.names = make(map[string]ID, len(g.names)+len(custom))
	for k, v := range g.skills {
		c.skills[k] = v
	}
	for k, v := range g.names {
		c.names[k] = v
	}
	for _, s := range custom {
		c.skills[s.ID] = s
		if _, taken := c.names[Normalize(s.Name)]; !taken {
			c.names[Normalize(s.Name)] = s.ID
		}
	}
	return &c
}

// Resolve finds a skill by name or alias, ignoring case and punctuation.
func (g *Graph) Resolve(name string) (ID, bool) {
	id, ok := g.names[Normalize(name)]
	return id, ok
}

// Skill returns the skill with the given ID.
func (g *Graph) Skill(id ID) (Skill, bool) {
	s, ok := g.skills[id]
	return s, ok
}

// Name returns the skill's name, or a placeholder for an unknown ID.
func (g *Graph) Name(id ID) string {
	if s, ok := g.skills[id]; ok {
		return s.Name
	}
	return fmt.Sprintf("unknown skill %d", id)
}

// All returns every skill sorted by name.
func (g *Graph) All() []Skill {
	out := make([]Skill, 0, len(g.skills))
	for _, s := range g.skills {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// Prereqs returns the direct prerequisites of a skill.
func (g *Graph) Prereqs(id ID) []Prereq { return g.prereqs[id] }

// Transfer reports how knowing from shortens learning to. The most specific
// evidence wins: an explicit pairing, then a shared group, then being siblings
// under the same official parent.
func (g *Graph) Transfer(from, to ID) (Transfer, bool) {
	if from == to {
		return Transfer{}, false
	}
	if t, ok := g.pairs[[2]ID{from, to}]; ok {
		return t, true
	}
	var best Transfer
	for _, gr := range g.groups[to] {
		if gr.members[from] && gr.Factor > best.Factor {
			best = gr.Transfer
		}
	}
	if best.Factor > 0 {
		return best, true
	}
	a, b := g.skills[from], g.skills[to]
	if a.ParentID != nil && b.ParentID != nil && *a.ParentID == *b.ParentID && g.sibling > 0 {
		parent := g.Name(*a.ParentID)
		return Transfer{
			Factor:  g.sibling,
			Basis:   "official graph: both sit under " + parent,
			Carries: "shared " + parent + " fundamentals",
			Differs: "tool-specific APIs and conventions",
		}, true
	}
	return Transfer{}, false
}

// BaseHours is the estimated effort to take the skill from None to Proficient.
func (g *Graph) BaseHours(id ID) float64 {
	if h, ok := g.hours[id]; ok {
		return h
	}
	return g.defHours
}

// Doc returns a documentation link for the skill, or "" if none is curated.
func (g *Graph) Doc(id ID) string { return g.docs[id] }

// Goals returns the preset goals.
func (g *Graph) Goals() []Goal { return g.goals }

// Goal returns the preset goal with the given ID.
func (g *Graph) Goal(id string) (Goal, bool) {
	for _, goal := range g.goals {
		if goal.ID == id {
			return goal, true
		}
	}
	return Goal{}, false
}

// cycle returns the skills on a prerequisite cycle, or nil if there is none.
func (g *Graph) cycle() []ID {
	const (
		white = iota
		grey
		black
	)
	colour := make(map[ID]int, len(g.skills))
	var stack []ID
	var visit func(ID) []ID
	visit = func(n ID) []ID {
		colour[n] = grey
		stack = append(stack, n)
		for _, p := range g.prereqs[n] {
			switch colour[p.ID] {
			case grey:
				for i, s := range stack {
					if s == p.ID {
						return append([]ID(nil), stack[i:]...)
					}
				}
			case white:
				if c := visit(p.ID); c != nil {
					return c
				}
			}
		}
		stack = stack[:len(stack)-1]
		colour[n] = black
		return nil
	}
	for _, s := range g.All() { // sorted, so the reported cycle is deterministic
		if colour[s.ID] == white {
			if c := visit(s.ID); c != nil {
				return c
			}
		}
	}
	return nil
}

func (g *Graph) join(ids []ID) string {
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = g.Name(id)
	}
	return strings.Join(names, " -> ")
}
