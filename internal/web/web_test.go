package web

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"skillvector/internal/agent"
	"skillvector/internal/skills"
	"skillvector/internal/store"
)

// app is the whole service wired to a temp directory and a fake LLM.
type app struct {
	t      *testing.T
	site   *httptest.Server
	client *http.Client
	faults *agent.Injector
	dir    string
	llm    *httptest.Server
	mu     sync.Mutex
	script []string // assistant "message" JSON objects, served in order; guarded by mu
	during func()   // if set, runs once while the next LLM request is in flight
}

// mission returns the skill ID the Today page offers to log a session for.
func (a *app) mission(base string) string {
	a.t.Helper()
	m := regexp.MustCompile(`action="` + base + `/session"[^>]*>\s*<input type="hidden" name="skill" value="(\d+)"`).FindStringSubmatch(a.get(base))
	if m == nil {
		a.t.Fatal("no mission form on the Today page")
	}
	return m[1]
}

// status posts a form without following the redirect and returns the status.
func (a *app) status(path, contentType, body string) int {
	a.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, a.site.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		a.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func (a *app) say(messages ...string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.script = messages
}

func newApp(t *testing.T) *app {
	t.Helper()
	a := &app{t: t, dir: t.TempDir(), faults: &agent.Injector{}}
	a.llm = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			fmt.Fprint(w, `{"data":[]}`)
			return
		}
		a.mu.Lock()
		during := a.during
		a.during = nil
		a.mu.Unlock()
		if during != nil {
			during()
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if len(a.script) == 0 {
			http.Error(w, "no script", http.StatusInternalServerError)
			return
		}
		fmt.Fprintf(w, `{"choices":[{"message":%s}]}`, a.script[0])
		a.script = a.script[1:]
	}))
	t.Cleanup(a.llm.Close)
	a.start()
	return a
}

// start (re)creates the server over the same data directory, as a process
// restart would.
func (a *app) start() {
	a.t.Helper()
	if a.site != nil {
		a.site.Close()
	}
	b, err := os.ReadFile("../../skills.json")
	if err != nil {
		a.t.Fatal(err)
	}
	g, err := skills.Load(b)
	if err != nil {
		a.t.Fatal(err)
	}
	st, err := store.Open(a.dir)
	if err != nil {
		a.t.Fatal(err)
	}
	srv := &Server{
		Graph: g, Store: st, Faults: a.faults, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Clock: func() time.Time { return time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC) },
		Agent: &agent.Strategist{Graph: g, MaxTurns: 6, Budget: 5 * time.Second, LLM: &agent.Client{
			BaseURL: a.llm.URL + "/v1", Model: "fake", HTTP: &http.Client{Transport: a.faults}, Timeout: 2 * time.Second, Retries: 1, Backoff: time.Millisecond,
		}},
	}
	a.site = httptest.NewServer(srv.Handler())
	a.t.Cleanup(a.site.Close)
	a.client = a.site.Client()
}

func (a *app) get(path string) string {
	a.t.Helper()
	resp, err := a.client.Get(a.site.URL + path)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		a.t.Fatalf("GET %s: %s\n%s", path, resp.Status, body)
	}
	return string(body)
}

// post submits a form and returns the page it redirects to, which carries
// the flash message.
func (a *app) post(path string, kv ...string) string {
	a.t.Helper()
	form := url.Values{}
	for i := 0; i < len(kv); i += 2 {
		form.Add(kv[i], kv[i+1])
	}
	resp, err := a.client.PostForm(a.site.URL+path, form)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		a.t.Fatalf("POST %s: %s\n%s", path, resp.Status, body)
	}
	return string(body)
}

func (a *app) demo() (base string) {
	a.t.Helper()
	resp, err := a.client.PostForm(a.site.URL+"/demo", nil)
	if err != nil {
		a.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.Request.URL.Path // /l/{id}
}

func has(t *testing.T, page string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(page, w) {
			t.Errorf("page does not contain %q", w)
		}
	}
}

func (a *app) skillID(name string) string {
	b, _ := os.ReadFile("../../skills.json")
	g, _ := skills.Load(b)
	id, ok := g.Resolve(name)
	if !ok {
		a.t.Fatalf("no skill %q", name)
	}
	return fmt.Sprint(int(id))
}

// The five core capabilities, end to end through the HTTP interface.
func TestCoreFlow(t *testing.T) {
	a := newApp(t)

	// Skill profile: create, add skills (one by alias, one custom), set a goal.
	page := a.post("/learners", "name", "Ada")
	base := regexp.MustCompile(`/l/[0-9a-f]{16}`).FindString(page)
	if base == "" {
		t.Fatal("no learner link on the page after creating a learner")
	}
	a.post(base+"/profile", "name", "Ada", "role", "Frontend Developer", "style", "hands-on", "minutes", "30", "deadline", "")
	a.post(base+"/claims", "skill", "ts", "level", "3", "years", "4")
	a.post(base+"/claims", "skill", "postgres", "level", "4", "years", "0.3")
	page = a.post(base+"/claims", "skill", "Temporal", "level", "2", "years", "1")
	has(t, page, "custom skill", "TypeScript", "Temporal", "Aware") // the Expert claim with 0.3 years is counted as Aware
	if strings.Count(a.post(base+"/claims", "skill", "TypeScript", "level", "3", "years", "5"), `name="skill" value="TypeScript"`) != 2 {
		t.Error("re-adding a skill under its real name duplicated it") // one update form + one remove form
	}

	// Gap analysis: starts from the official graph; add and remove skills.
	page = a.post(base+"/goal", "preset", "go-backend")
	has(t, page, "Gap analysis", "Golang", "carried over from TypeScript", "Linux", "supplemental")
	has(t, a.post(base+"/change", "page", "gaps", "op", "add_skill", "skill", "redis"), "Add redis to the plan", "You added this to the analysis")
	has(t, a.post(base+"/change", "page", "gaps", "op", "remove_skill", "skill", "Linux"), "is a prerequisite of Docker")
	has(t, a.post(base+"/change", "page", "gaps", "op", "remove_skill", "skill", "Microservices"), "Put back")

	// Learning path: ordered steps with content.
	page = a.get(base + "/path")
	has(t, page, "Learning path", "Objective.", "Exercise.", "Done when all of these are true", "Waits for: Linux", "fastest", "deep")
	if strings.Index(page, ">Linux <") > strings.Index(page, ">Docker <") {
		t.Error("Docker is listed before its prerequisite Linux")
	}

	// Progress: complete a step, see what is next, change the path.
	has(t, a.post(base+"/status", "skill", a.skillID("Docker"), "status", "completed"), "finish Linux first")
	has(t, a.post(base+"/status", "skill", a.skillID("Git"), "status", "completed"), "Git: Completed.")
	has(t, a.post(base+"/session", "skill", a.mission(base), "minutes", "30"), "Logged 30 minutes", "Today's mission", "1 of the last 7 days", "Today's session is logged")
	has(t, a.post(base+"/cue", "cue", "my first coffee"), `value="my first coffee"`)
	// The skill space is drawn from a list in the page: the next step and a completed one are marked.
	has(t, a.get(base), `class="sky"`, `data-state="next"`, `data-state="done" data-step="`)
	has(t, a.get("/"), `data-state="next" data-step="1" data-progress="0">Golang`)
	has(t, a.post(base+"/change", "op", "set_minutes", "minutes", "10"), "Change pace to 10 min/day")
	a.post(base+"/goal", "preset", "kotlin-stack")
	page = a.get(base + "/history")
	has(t, page, "Spring Boot stack", "Removed Golang", "Added Kotlin", "Kept 1 completed step", "Pace 30 -&gt; 10 min/day")

	// Restart: everything is still there.
	a.start()
	has(t, a.get(base+"/profile"), "Frontend Developer", "Temporal", "Spring Boot stack")
	has(t, a.post(base+"/goal", "preset", "go-backend"), "Gap analysis")
	has(t, a.get(base+"/path"), `status completed">Completed`)
}

// The guided start: a sentence becomes skills, goals are ranked by head
// start, and any star can be asked what it would take.
func TestGuidedStart(t *testing.T) {
	a := newApp(t)
	page := a.post("/learners", "name", "Maya")
	base := regexp.MustCompile(`/l/[0-9a-f]{16}`).FindString(page)
	has(t, page, "What do you do, Maya?")
	has(t, a.get(base), "What do you do, Maya?") // Today has nothing to show yet and leads here

	preview := a.post(base+"/intake/preview", "text", "8 years of Python and a bit of Docker")
	has(t, preview, `"name":"Python"`, `"level":"Proficient"`, `"name":"Docker"`, `"level":"Aware"`)
	if strings.Contains(a.get(base+"/profile"), `name="skill" value="Python"`) {
		t.Error("the preview changed the profile")
	}
	has(t, a.post(base+"/intake", "text", "nothing technical here"), `class="flash err"`, "no skill from the graph")

	page = a.post(base+"/intake", "text", "I'm a senior Python developer with 8 years of Python and Django, PostgreSQL and REST APIs daily, and a bit of Docker.")
	has(t, page, "Understood 5 skills", "Where could you go?", "Go Backend Engineer", "already yours", `data-state="have"`)
	has(t, a.post(base+"/claims", "from", "start", "skill", "Docker", "level", "2", "years", "1"), "What I understood")

	page = a.post(base+"/goal", "from", "start", "preset", "go-backend")
	has(t, page, "Course charted", "Today's mission", `data-state="next"`)
	has(t, a.get(base+"/peek?skill="+a.skillID("Kubernetes")), "Not on your path", "Add to my path")
	has(t, a.get(base+"/peek?skill="+a.skillID("Python")), "You have this")
	has(t, a.get(base+"/peek?skill="+a.skillID("Linux")), "of your path")
}

// The agent proposes, the planner validates, the learner confirms.
func TestAgentProposalFlow(t *testing.T) {
	a := newApp(t)
	base := a.demo()
	args, _ := json.Marshal(`{"reason":"You use Git daily","changes":[{"op":"skip_step","skill":"Git","reason":"daily use for 8 years"}]}`)
	a.say(
		`{"role":"assistant","content":"","tool_calls":[{"id":"1","type":"function","function":{"name":"get_learning_path","arguments":"{}"}}]}`,
		`{"role":"assistant","content":"","tool_calls":[{"id":"2","type":"function","function":{"name":"propose_plan_revision","arguments":`+string(args)+`}}]}`,
		`{"role":"assistant","content":"Git can go: you use it daily. Confirm the proposal to skip it."}`,
	)
	page := a.post(base+"/agent", "question", "I already know Git")
	has(t, page, "LLM · fake", "Git can go", "get_learning_path", "propose_plan_revision", "Skip Git (daily use for 8 years)", "waiting for you")
	if strings.Contains(a.get(base+"/path"), `status skipped">Skipped`) {
		t.Fatal("the proposal was applied before the learner confirmed it")
	}
	has(t, a.post(base+"/proposals/p1", "decision", "apply", "page", "agent"), "Applied: You use Git daily")
	has(t, a.get(base+"/path"), `status skipped">Skipped`)
	has(t, a.get(base+"/history"), "Proposal from the strategist applied", "Skipped Git")
}

// With the LLM failing, every page still works and the agent answers in a
// clearly labelled fallback mode; turning the fault off restores it.
func TestDegradesAndRecovers(t *testing.T) {
	a := newApp(t)
	base := a.demo()
	a.post("/dev/fault", "fault", "down", "back", base+"/agent")

	for _, p := range []string{"", "/profile", "/gaps", "/path", "/history"} {
		has(t, a.get(base+p), "Failure simulation is on")
	}
	has(t, a.get(base+"/agent"), "Fallback mode", "provider unavailable")
	page := a.post(base+"/agent", "question", "Review my plan")
	has(t, page, "Fallback · provider unavailable", "no model wrote it", "h left over", "Next: ")
	has(t, a.post(base+"/assess", "skill", a.skillID("Golang")), "AI assessment is unavailable right now (provider unavailable)", "Nothing changed")
	has(t, a.post(base+"/status", "skill", a.skillID("Git"), "status", "completed"), "Git: Completed.")

	a.post("/dev/fault", "fault", "", "back", base+"/agent")
	a.say(`{"role":"assistant","content":"","tool_calls":[{"id":"1","type":"function","function":{"name":"get_learning_path","arguments":"{}"}}]}`,
		`{"role":"assistant","content":"Back."}`)
	has(t, a.post(base+"/agent", "question", "Still there?"), "LLM · fake", "Back.")
}

func TestAssessmentCreatesProposal(t *testing.T) {
	a := newApp(t)
	base := a.demo()
	quiz, _ := json.Marshal(`{"questions":["Q one?","Q two?","Q three?"]}`)
	grade, _ := json.Marshal(`{"score":85,"feedback":"Solid on branching."}`)
	a.say(`{"role":"assistant","content":`+string(quiz)+`}`, `{"role":"assistant","content":`+string(grade)+`}`)
	git := a.skillID("Git")
	has(t, a.post(base+"/assess", "skill", git), "Three questions are waiting", "Q two?")
	page := a.post(base+"/assess/grade", "skill", git, "answer", "a", "answer", "b", "answer", "c")
	has(t, page, "85/100", "confirm the proposal", "provisional evidence, not proof", "Proposed by the assessment")
}

func TestMissedDaysAreRescheduled(t *testing.T) {
	a := newApp(t)
	base := a.demo()
	a.post(base+"/session", "skill", a.mission(base), "minutes", "20")
	a.post("/dev/clock", "days", "4", "back", base)
	has(t, a.get(base), "You missed 3 days. Nothing is lost.")
	page := a.post(base + "/missed")
	has(t, page, "Rescheduled.")
	if strings.Contains(page, "You missed") {
		t.Error("the missed-days notice is still shown after rescheduling")
	}
	has(t, a.get(base+"/history"), "Rescheduled after 3 missed day(s)")
}

func TestBadInputIsRejected(t *testing.T) {
	a := newApp(t)
	base := a.demo()
	tests := []struct {
		path string
		form []string
		want string
	}{
		{"/claims", []string{"skill", "Git", "level", "9", "years", "1"}, "level must be between 0 and 4"},
		{"/claims", []string{"skill", "Git", "level", "x", "years", "1"}, "must be numbers"},
		{"/claims", []string{"skill", "!!!", "level", "2", "years", "1"}, "skill name must contain"},
		{"/profile", []string{"name", "Sam", "minutes", "0"}, "between 5 and 600"},
		{"/profile", []string{"name", "Sam", "minutes", "20", "deadline", "2020-01-01"}, "from today onwards"},
		{"/goal", []string{"preset", "nope"}, "unknown preset"},
		{"/goal", []string{"name", "X", "kind", "project", "targets", "Golang:9"}, "target levels"},
		{"/goal", []string{"name", "X", "kind", "project", "targets", "Golang, golang"}, "only once"},
		{"/goal", []string{"name", "X", "kind", "hobby", "targets", "Golang"}, "role, stack or project"},
		{"/status", []string{"skill", "99999", "status", "completed"}, "not a step"},
		{"/status", []string{"skill", a.skillID("Golang"), "status", "done"}, "unknown status"},
		{"/change", []string{"op", "rm_rf"}, "unknown op"},
		{"/agent", []string{"question", "  "}, "ask a question"},
		{"/proposals/p9", []string{"decision", "apply"}, "not pending"},
	}
	for _, tt := range tests {
		if page := a.post(base+tt.path, tt.form...); !strings.Contains(page, tt.want) || !strings.Contains(page, `class="flash err"`) {
			t.Errorf("POST %s %v: no error containing %q", tt.path, tt.form, tt.want)
		}
	}
	// A custom goal with a typo must not leave a stray custom skill behind.
	if strings.Contains(a.get(base+"/profile"), "golang") {
		t.Error("a rejected goal left data behind")
	}

	resp, _ := a.client.Get(a.site.URL + "/l/ffffffffffffffff")
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown learner: %s", resp.Status)
	}
	req, _ := http.NewRequest(http.MethodPost, a.site.URL+base+"/session", strings.NewReader("minutes=20"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if resp, _ := a.client.Do(req); resp.StatusCode != http.StatusForbidden {
		t.Errorf("cross-site POST: %s; want 403", resp.Status)
	}
	if got := local("//evil.example"); got != "/" {
		t.Errorf("open redirect: %q", got)
	}
}

// A broken or oversized form must change nothing, even when the fields that
// did parse (here: in the query string) form a valid request.
func TestFormParseErrorsAreRejected(t *testing.T) {
	a := newApp(t)
	base := a.demo()
	before, _ := os.ReadFile(a.dir + "/" + strings.TrimPrefix(base, "/l/") + ".json")
	const form = "application/x-www-form-urlencoded"
	valid := base + "/change?op=set_minutes&minutes=60"

	if got := a.status(valid, form, "x="+strings.Repeat("a", 70<<10)); got != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized body: status %d; want 413", got)
	}
	if got := a.status(valid, form, "bad=%zz"); got != http.StatusBadRequest {
		t.Errorf("malformed body: status %d; want 400", got)
	}
	if got := a.status(valid, form, ""); got != http.StatusSeeOther {
		t.Errorf("well-formed request: status %d; want the usual redirect", got)
	}
	after, _ := os.ReadFile(a.dir + "/" + strings.TrimPrefix(base, "/l/") + ".json")
	if string(before) == string(after) {
		t.Fatal("the well-formed control request did not change the state; the test proves nothing")
	}
	if !strings.Contains(string(after), `"minutes_per_day": 60`) {
		t.Error("control request did not set the pace")
	}
}

func TestMalformedFormsLeaveTheFileUntouched(t *testing.T) {
	a := newApp(t)
	base := a.demo()
	file := a.dir + "/" + strings.TrimPrefix(base, "/l/") + ".json"
	before, _ := os.ReadFile(file)
	a.status(base+"/change?op=set_minutes&minutes=60", "application/x-www-form-urlencoded", "x="+strings.Repeat("a", 70<<10))
	a.status(base+"/change?op=set_minutes&minutes=60", "application/x-www-form-urlencoded", "bad=%zz")
	if after, _ := os.ReadFile(file); string(before) != string(after) {
		t.Error("a rejected form changed the stored state")
	}
}

// A Today page left open in another tab must not book minutes on a step
// that is no longer the next one.
func TestStaleMissionFormIsRefused(t *testing.T) {
	a := newApp(t)
	base := a.demo()
	old := a.mission(base)
	a.post(base+"/change", "page", "path", "op", "move_before", "skill", "Git", "before", "Golang")
	if now := a.mission(base); now == old {
		t.Fatal("reordering did not change the next step; the test proves nothing")
	}
	page := a.post(base+"/session", "skill", old, "minutes", "20")
	has(t, page, "your plan moved on", "Nothing was logged")
	if strings.Contains(a.get(base+"/path"), "20 minutes logged") {
		t.Error("the stale session was logged anyway")
	}
}

// While the model grades quiz A, the learner starts quiz B for the same
// step. A's result must not overwrite B or produce a proposal.
func TestGradeOfAReplacedQuizIsDiscarded(t *testing.T) {
	a := newApp(t)
	base := a.demo()
	git := a.skillID("Git")
	msg := func(v string) string {
		b, _ := json.Marshal(v)
		return `{"role":"assistant","content":` + string(b) + `}`
	}
	a.say(msg(`{"questions":["A one?","A two?","A three?"]}`),
		msg(`{"questions":["B one?","B two?","B three?"]}`),
		msg(`{"score":95,"feedback":"Excellent."}`))
	a.post(base+"/assess", "skill", git)

	a.mu.Lock()
	a.during = func() { a.post(base+"/assess", "skill", git) } // quiz B arrives mid-grading
	a.mu.Unlock()
	page := a.post(base+"/assess/grade", "skill", git, "answer", "x", "answer", "y", "answer", "z")

	has(t, page, "replaced or already graded", "B two?")
	if strings.Contains(page, "95/100") || strings.Contains(page, "Proposed by the assessment") {
		t.Error("the result of the replaced quiz was stored or turned into a proposal")
	}
}

// Passing at Working level proves nothing about Expert: if the plan now asks
// for more, the old proposal is void.
func TestAssessmentProposalDiesWithThePlan(t *testing.T) {
	a := newApp(t)
	base := a.demo()
	git := a.skillID("Git")
	msg := func(v string) string {
		b, _ := json.Marshal(v)
		return `{"role":"assistant","content":` + string(b) + `}`
	}
	a.say(msg(`{"questions":["Q1?","Q2?","Q3?"]}`), msg(`{"score":88,"feedback":"Good."}`))
	a.post(base+"/assess", "skill", git)
	has(t, a.post(base+"/assess/grade", "skill", git, "answer", "x", "answer", "y", "answer", "z"), "at Working level", "Proposed by the assessment")

	a.post(base+"/change", "page", "path", "op", "set_strategy", "strategy", "deep")
	page := a.post(base+"/proposals/p1", "decision", "apply", "page", "path")
	has(t, page, "the plan changed since this was proposed")
	if strings.Contains(page, `status skipped">Skipped`) {
		t.Error("Git was skipped at a higher level on evidence for a lower one")
	}
}
