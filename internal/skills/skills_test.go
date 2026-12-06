package skills

import (
	"os"
	"strings"
	"testing"
)

func official(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../../skills.json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestLoadOfficialGraph(t *testing.T) {
	g, err := Load(official(t))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(g.All()); n != 100 {
		t.Errorf("got %d skills, want the 100 in skills.json", n)
	}
	if len(g.Goals()) == 0 {
		t.Error("no preset goals loaded")
	}
}

func TestResolve(t *testing.T) {
	g, err := Load(official(t))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct{ in, want string }{
		{"golang", "Golang"}, {"Go", "Golang"}, {"k8s", "Kubernetes"}, {" react ", "React.js"},
		{"REACT.JS", "React.js"}, {"c#", "C#"}, {"C++", "C++"}, {"node js", "Node.js"}, {"Postgres", "PostgreSQL"},
	}
	for _, tt := range tests {
		id, ok := g.Resolve(tt.in)
		if !ok || g.Name(id) != tt.want {
			t.Errorf("Resolve(%q) = %q, %v; want %q", tt.in, g.Name(id), ok, tt.want)
		}
	}
	if _, ok := g.Resolve("Haskell"); ok {
		t.Error("Resolve(Haskell) found a skill that is not in the graph")
	}
}

func TestPrereqSources(t *testing.T) {
	g, _ := Load(official(t))
	id := func(n string) ID { v, _ := g.Resolve(n); return v }

	got := map[string]Source{}
	for _, p := range g.Prereqs(id("Kubernetes")) {
		got[g.Name(p.ID)] = p.Source
	}
	if got["DevOps"] != Official || got["Docker"] != Supplemental {
		t.Errorf("Kubernetes prereqs = %v; want DevOps official and Docker supplemental", got)
	}
	if p := g.Prereqs(id("Kotlin")); len(p) != 0 {
		t.Errorf("Kotlin should not require Android, got %v", p)
	}
}

func TestTransferSpecificity(t *testing.T) {
	g, _ := Load(official(t))
	id := func(n string) ID { v, _ := g.Resolve(n); return v }
	tests := []struct {
		from, to string
		basis    string // substring; "" means no transfer
	}{
		{"JavaScript", "TypeScript", "pairing"},
		{"Python", "Golang", "group"},
		{"Jenkins", "Grafana", "official graph"},
		{"Figma", "Golang", ""},
		{"Golang", "Golang", ""},
	}
	for _, tt := range tests {
		tr, ok := g.Transfer(id(tt.from), id(tt.to))
		if ok != (tt.basis != "") || !strings.Contains(tr.Basis, tt.basis) {
			t.Errorf("Transfer(%s, %s) = %+v, %v; want basis containing %q", tt.from, tt.to, tr, ok, tt.basis)
		}
	}
}

func TestLoadRejectsBadSupplement(t *testing.T) {
	tests := []struct{ name, extra, want string }{
		{"unknown skill", `{"hours":{"default":1},"prerequisites":[{"skill":"Golang","requires":"Haskell"}]}`, "unknown skill"},
		{"cycle", `{"hours":{"default":1},"prerequisites":[{"skill":"SQL","requires":"PostgreSQL"}]}`, "cycle"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := load(official(t), []byte(tt.extra))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("load error = %v; want one containing %q", err, tt.want)
			}
		})
	}
}

func TestWithCustomDoesNotShadowOfficial(t *testing.T) {
	g, _ := Load(official(t))
	c := g.WithCustom([]Skill{{ID: CustomBase, Name: "Temporal"}, {ID: CustomBase + 1, Name: "golang"}})
	if id, ok := c.Resolve("temporal"); !ok || id != CustomBase {
		t.Errorf("custom skill not resolvable: %v %v", id, ok)
	}
	if id, _ := c.Resolve("golang"); id >= CustomBase {
		t.Error("a custom skill shadowed an official one")
	}
	if _, ok := g.Resolve("temporal"); ok {
		t.Error("WithCustom modified the base graph")
	}
}
