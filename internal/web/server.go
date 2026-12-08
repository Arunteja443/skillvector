// Package web is the HTTP interface: server-rendered pages and form posts.
package web

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"skillvector/internal/agent"
	"skillvector/internal/learner"
	"skillvector/internal/plan"
	"skillvector/internal/skills"
	"skillvector/internal/store"
)

//go:embed templates static
var assets embed.FS

// Server holds the dependencies of the HTTP handlers.
type Server struct {
	Graph  *skills.Graph
	Store  *store.Store
	Agent  *agent.Strategist
	Faults *agent.Injector
	Log    *slog.Logger
	Clock  func() time.Time // defaults to time.Now

	clockOffset atomic.Int64 // demo control: days added to the clock
	pages       map[string]*template.Template
}

var pageNames = []string{"home", "start", "dashboard", "profile", "gaps", "path", "agent", "history"}

// Handler builds the routes. It panics if a template does not parse, which
// can only happen through a programming error and is caught by any test.
func (s *Server) Handler() http.Handler {
	if s.Clock == nil {
		s.Clock = time.Now
	}
	s.pages = make(map[string]*template.Template, len(pageNames))
	for _, name := range pageNames {
		s.pages[name] = template.Must(template.New("layout.html").Funcs(funcs).
			ParseFS(assets, "templates/layout.html", "templates/"+name+".html"))
	}
	static, err := fs.Sub(assets, "static")
	if err != nil {
		panic(err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "ok") })
	mux.HandleFunc("GET /{$}", s.handle(s.home))
	mux.HandleFunc("POST /learners", s.handle(s.createLearner))
	mux.HandleFunc("POST /demo", s.handle(s.createDemo))
	mux.HandleFunc("POST /dev/fault", s.handle(s.setFault))
	mux.HandleFunc("POST /dev/clock", s.handle(s.setClock))

	mux.HandleFunc("GET /l/{id}", s.handle(s.page("dashboard")))
	mux.HandleFunc("GET /l/{id}/start", s.handle(s.page("start")))
	mux.HandleFunc("GET /l/{id}/peek", s.handle(s.peek))
	mux.HandleFunc("POST /l/{id}/intake", s.handle(s.intake))
	mux.HandleFunc("POST /l/{id}/intake/preview", s.handle(s.intakePreview))
	mux.HandleFunc("GET /l/{id}/profile", s.handle(s.page("profile")))
	mux.HandleFunc("GET /l/{id}/gaps", s.handle(s.page("gaps")))
	mux.HandleFunc("GET /l/{id}/path", s.handle(s.page("path")))
	mux.HandleFunc("GET /l/{id}/agent", s.handle(s.page("agent")))
	mux.HandleFunc("GET /l/{id}/history", s.handle(s.page("history")))

	mux.HandleFunc("POST /l/{id}/delete", s.handle(s.deleteLearner))
	mux.HandleFunc("POST /l/{id}/profile", s.handle(s.saveBasics))
	mux.HandleFunc("POST /l/{id}/claims", s.handle(s.saveClaim))
	mux.HandleFunc("POST /l/{id}/goal", s.handle(s.saveGoal))
	mux.HandleFunc("POST /l/{id}/change", s.handle(s.applyChange))
	mux.HandleFunc("POST /l/{id}/status", s.handle(s.setStatus))
	mux.HandleFunc("POST /l/{id}/session", s.handle(s.logSession))
	mux.HandleFunc("POST /l/{id}/cue", s.handle(s.saveCue))
	mux.HandleFunc("POST /l/{id}/missed", s.handle(s.ackMissed))
	mux.HandleFunc("POST /l/{id}/agent", s.handle(s.ask))
	mux.HandleFunc("POST /l/{id}/proposals/{pid}", s.handle(s.decide))
	mux.HandleFunc("POST /l/{id}/assess", s.handle(s.startQuiz))
	mux.HandleFunc("POST /l/{id}/assess/grade", s.handle(s.gradeQuiz))

	// Reject cross-site form posts: the app has no login, so the browser's
	// own origin headers are the CSRF defence.
	return http.NewCrossOriginProtection().Handler(s.secure(mux))
}

func (s *Server) now() time.Time {
	return s.Clock().AddDate(0, 0, int(s.clockOffset.Load()))
}

func (s *Server) secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		next.ServeHTTP(w, r)
	})
}

// handle adapts a handler that returns an error. Errors the visitor can fix
// were already turned into redirects by the handlers; what arrives here is
// either "no such learner" or a genuine server fault, which is logged and
// shown without detail.
func (s *Server) handle(h func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var tooBig *http.MaxBytesError
		if r.Method == http.MethodPost {
			// Parse here, once, and refuse on error. FormValue would swallow
			// the error and let a handler act on whatever did parse.
			if err := r.ParseForm(); errors.As(err, &tooBig) {
				http.Error(w, "Request too large. Nothing was changed.", http.StatusRequestEntityTooLarge)
				return
			} else if err != nil {
				http.Error(w, "Malformed form. Nothing was changed.", http.StatusBadRequest)
				return
			}
		}
		err := h(w, r)
		switch {
		case err == nil:
		case errors.Is(err, store.ErrNotFound):
			http.Error(w, "No such learner.", http.StatusNotFound)
		case errors.As(err, &tooBig):
			http.Error(w, "Request too large.", http.StatusRequestEntityTooLarge)
		default:
			s.Log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
			http.Error(w, "Something went wrong on our side. Your data was not changed.", http.StatusInternalServerError)
		}
	}
}

// back redirects to a page of the learner with a flash message. A
// learner.ErrInvalid becomes an error message; any other error is returned.
func (s *Server) back(w http.ResponseWriter, r *http.Request, page, msg string, err error) error {
	q := url.Values{}
	switch {
	case errors.Is(err, learner.ErrInvalid):
		q.Set("err", strings.TrimPrefix(err.Error(), "invalid: "))
	case err != nil:
		return err
	case msg != "":
		q.Set("msg", msg)
	}
	target := "/l/" + r.PathValue("id")
	if page != "" {
		target += "/" + page
	}
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
	return nil
}

// mutate runs fn on the learner inside one atomic store update, then records
// a plan version if fn changed the plan. fn returns the cause the history
// will show for that version.
func (s *Server) mutate(r *http.Request, fn func(st *learner.State, v *learner.View) (cause string, err error)) error {
	now := s.now()
	return s.Store.Update(r.PathValue("id"), func(st *learner.State) error {
		v, err := learner.Build(s.Graph, st, now)
		if err != nil {
			return err
		}
		cause, err := fn(st, v)
		if err != nil {
			return err
		}
		if v, err = learner.Build(s.Graph, st, now); err != nil {
			return fmt.Errorf("%w: %v", learner.ErrInvalid, err)
		}
		st.Record(v, cause, false, now)
		return nil
	})
}

// ---- pages ------------------------------------------------------------------

type pageData struct {
	Page     string
	L        *learner.State
	V        *learner.View
	Msg, Err string
	Now      time.Time

	// demo controls, shown on every page
	Fault  agent.Fault
	Faults any
	Offset int64
	Back   string

	Learners     []*learner.State // home
	Goals        []skills.Goal    // home, profile
	Skills       []skills.Skill   // profile, gaps: for the datalist
	Options      []learner.Option // path, dashboard
	Diagram      *diagram         // gaps
	Stars        []star           // home, start, dashboard: the 3D skill space
	Destinations []destination    // start: preset goals ranked by head start
	LLM          string           // agent: "" when reachable, otherwise why not
	Model        string
	PassMark     int
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, d pageData) error {
	d.Msg, d.Err = r.URL.Query().Get("msg"), r.URL.Query().Get("err")
	d.Fault, d.Faults, d.Offset, d.Back = s.Faults.Current(), agent.Faults, s.clockOffset.Load(), r.URL.Path
	d.Now, d.PassMark = s.now(), agent.PassMark
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	return s.pages[d.Page].Execute(w, d)
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) error {
	list, err := s.Store.List()
	if err != nil {
		return err
	}
	return s.render(w, r, pageData{Page: "home", Learners: list, Stars: newStars(s.Graph, nil)})
}

func (s *Server) page(name string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		st, err := s.Store.Get(r.PathValue("id"))
		if err != nil {
			return err
		}
		v, err := learner.Build(s.Graph, st, s.now())
		if err != nil {
			return err
		}
		if name == "dashboard" && len(st.Goal.Targets) == 0 { // nothing to show yet: start the journey
			http.Redirect(w, r, "/l/"+st.ID+"/start", http.StatusSeeOther)
			return nil
		}
		d := pageData{Page: name, L: st, V: v, Goals: s.Graph.Goals(), Skills: v.Graph.All(), Stars: newStars(v.Graph, v)}
		switch name {
		case "start":
			d.Destinations = s.destinations(st)
		case "dashboard", "path":
			d.Options = v.Compare(s.Graph)
		case "gaps":
			d.Diagram = newDiagram(v)
		case "agent":
			d.Model = s.Agent.LLM.Model
			if err := s.Agent.LLM.Ping(r.Context()); err != nil {
				d.LLM = agent.Describe(err)
			}
		}
		return s.render(w, r, d)
	}
}

// ---- learners ---------------------------------------------------------------

func (s *Server) createLearner(w http.ResponseWriter, r *http.Request) error {
	st := learner.New(store.NewID(), "")
	if err := st.SetBasics(r.FormValue("name"), "", "", 20, "", learner.Day(s.now())); err != nil {
		http.Redirect(w, r, "/?err="+url.QueryEscape(strings.TrimPrefix(err.Error(), "invalid: ")), http.StatusSeeOther)
		return nil
	}
	if err := s.Store.Create(st); err != nil {
		return err
	}
	http.Redirect(w, r, "/l/"+st.ID+"/start", http.StatusSeeOther)
	return nil
}

// createDemo seeds a fictional learner so the whole flow can be seen at once.
func (s *Server) createDemo(w http.ResponseWriter, r *http.Request) error {
	now := s.now()
	st := learner.New(store.NewID(), "Sam (demo)")
	st.Role, st.Style = "Senior Python Developer", "hands-on"
	for _, c := range []struct {
		name  string
		level skills.Level
		years float64
	}{
		{"Python", skills.Expert, 8}, {"Django", skills.Proficient, 5}, {"PostgreSQL", skills.Proficient, 5},
		{"REST API", skills.Proficient, 6}, {"Docker", skills.Proficient, 0.4},
	} {
		id, _ := s.Graph.Resolve(c.name)
		if err := st.SetClaim(id, c.level, c.years); err != nil {
			return err
		}
	}
	goal, _ := s.Graph.Goal("go-backend")
	if err := st.SetGoal(presetGoal(goal)); err != nil {
		return err
	}
	v, err := learner.Build(s.Graph, st, now)
	if err != nil {
		return err
	}
	st.Record(v, "Goal set: "+goal.Name, false, now)
	if err := s.Store.Create(st); err != nil {
		return err
	}
	http.Redirect(w, r, "/l/"+st.ID, http.StatusSeeOther)
	return nil
}

func presetGoal(g skills.Goal) learner.Goal {
	out := learner.Goal{Kind: g.Kind, Name: g.Name}
	for _, t := range g.Targets {
		out.Targets = append(out.Targets, plan.Target{Skill: t.Skill, Level: t.Level})
	}
	return out
}

func (s *Server) deleteLearner(w http.ResponseWriter, r *http.Request) error {
	if err := s.Store.Delete(r.PathValue("id")); err != nil {
		return err
	}
	http.Redirect(w, r, "/?msg="+url.QueryEscape("Learner deleted."), http.StatusSeeOther)
	return nil
}

// ---- profile ----------------------------------------------------------------

func (s *Server) saveBasics(w http.ResponseWriter, r *http.Request) error {
	minutes, _ := strconv.Atoi(r.FormValue("minutes"))
	err := s.mutate(r, func(st *learner.State, v *learner.View) (string, error) {
		return "Profile changed", st.SetBasics(r.FormValue("name"), r.FormValue("role"), r.FormValue("style"), minutes, r.FormValue("deadline"), v.Today)
	})
	return s.back(w, r, "profile", "Profile saved.", err)
}

func (s *Server) saveClaim(w http.ResponseWriter, r *http.Request) error {
	level, lerr := strconv.Atoi(r.FormValue("level"))
	years, yerr := strconv.ParseFloat(r.FormValue("years"), 64)
	name := r.FormValue("skill")
	msg := "Skill saved."
	err := s.mutate(r, func(st *learner.State, v *learner.View) (string, error) {
		if lerr != nil || yerr != nil {
			return "", fmt.Errorf("%w: level and years must be numbers", learner.ErrInvalid)
		}
		id, err := st.ResolveOrCreate(s.Graph, name)
		if err != nil {
			return "", err
		}
		if id >= skills.CustomBase {
			msg = "Saved as a custom skill: it is not in the official graph, so it has no prerequisites or transfer credit."
		}
		return "Your skills changed: " + s.Graph.WithCustom(st.Custom).Name(id), st.SetClaim(id, skills.Level(level), years)
	})
	return s.back(w, r, cameFrom(r, "profile"), msg, err)
}

func (s *Server) saveGoal(w http.ResponseWriter, r *http.Request) error {
	err := s.mutate(r, func(st *learner.State, v *learner.View) (string, error) {
		goal, err := s.parseGoal(r, st)
		if err != nil {
			return "", err
		}
		return "Goal set: " + goal.Name, st.SetGoal(goal)
	})
	if r.FormValue("from") == "start" { // the guided start lands on Today, where the route is drawn
		return s.back(w, r, "", "Course charted. Your first mission is below.", err)
	}
	return s.back(w, r, "gaps", "Goal set. Here is what stands between you and it.", err)
}

// parseGoal reads either a preset goal or a custom one written as
// "Golang:3, Docker, Redis:2" (level defaults to Working).
func (s *Server) parseGoal(r *http.Request, st *learner.State) (learner.Goal, error) {
	if preset := r.FormValue("preset"); preset != "" {
		g, ok := s.Graph.Goal(preset)
		if !ok {
			return learner.Goal{}, fmt.Errorf("%w: unknown preset goal", learner.ErrInvalid)
		}
		return presetGoal(g), nil
	}
	goal := learner.Goal{Kind: r.FormValue("kind"), Name: r.FormValue("name")}
	for _, part := range strings.Split(r.FormValue("targets"), ",") {
		if strings.TrimSpace(part) == "" {
			continue
		}
		name, lvl, hasLevel := strings.Cut(part, ":")
		level := skills.Working
		if hasLevel {
			n, err := strconv.Atoi(strings.TrimSpace(lvl))
			if err != nil {
				return learner.Goal{}, fmt.Errorf("%w: level in %q must be a number from 1 to 4", learner.ErrInvalid, strings.TrimSpace(part))
			}
			level = skills.Level(n)
		}
		id, err := st.ResolveOrCreate(s.Graph, name)
		if err != nil {
			return learner.Goal{}, err
		}
		goal.Targets = append(goal.Targets, plan.Target{Skill: id, Level: level})
	}
	return goal, nil
}

// ---- plan and progress ------------------------------------------------------

func (s *Server) applyChange(w http.ResponseWriter, r *http.Request) error {
	ch := learner.Change{
		Op: r.FormValue("op"), Skill: r.FormValue("skill"), Before: r.FormValue("before"),
		Strategy: r.FormValue("strategy"), Reason: r.FormValue("reason"),
	}
	ch.Minutes, _ = strconv.Atoi(r.FormValue("minutes"))
	err := s.mutate(r, func(st *learner.State, _ *learner.View) (string, error) {
		return ch.String(), st.Apply(s.Graph, []learner.Change{ch}, s.now())
	})
	return s.back(w, r, pageOf(r), ch.String()+".", err)
}

// pageOf returns the learner page a form asked to return to.
func pageOf(r *http.Request) string {
	switch p := r.FormValue("page"); p {
	case "", "profile", "gaps", "path", "agent", "history":
		return p
	}
	return ""
}

func (s *Server) setStatus(w http.ResponseWriter, r *http.Request) error {
	id, _ := strconv.Atoi(r.FormValue("skill"))
	status := learner.StepStatus(r.FormValue("status"))
	var msg string
	err := s.mutate(r, func(st *learner.State, v *learner.View) (string, error) {
		name := v.Graph.Name(skills.ID(id))
		msg = fmt.Sprintf("%s: %s.", name, statusLabel(status))
		cause := strings.TrimSuffix(msg, ".")
		if open := v.UnlockedBy(name); status == learner.Completed && len(open) > 0 {
			msg += " That unlocks " + strings.Join(open, " and ") + "."
		}
		return cause, st.SetStatus(v, skills.ID(id), status, r.FormValue("reason"), s.now())
	})
	return s.back(w, r, "path", msg, err)
}

func (s *Server) saveCue(w http.ResponseWriter, r *http.Request) error {
	err := s.mutate(r, func(st *learner.State, v *learner.View) (string, error) {
		return "Practice cue changed", st.SetCue(r.FormValue("cue"))
	})
	return s.back(w, r, "", "Saved. A plan tied to a moment of your day is easier to keep.", err)
}

func (s *Server) logSession(w http.ResponseWriter, r *http.Request) error {
	minutes, _ := strconv.Atoi(r.FormValue("minutes"))
	skill, _ := strconv.Atoi(r.FormValue("skill"))
	msg := fmt.Sprintf("Logged %d minutes.", minutes)
	err := s.mutate(r, func(st *learner.State, v *learner.View) (string, error) {
		if err := st.LogSession(v, skills.ID(skill), minutes, s.now()); err != nil {
			return "", err
		}
		// Say what the session changed: feedback on real progress, not a score.
		if after, err := learner.Build(s.Graph, st, s.now()); err == nil {
			msg += fmt.Sprintf(" You have practised on %d of the last 7 days.", after.WeekDone)
			if m := after.Mission; m != nil && m.ToNext > 0 && m.Skill == skills.ID(skill) {
				msg += fmt.Sprintf(" %d more session%s and %s moves from %s to %s.", m.ToNext, plural(m.ToNext), m.Name, strings.ToLower(m.Phase), strings.ToLower(m.NextPhase))
			}
		}
		return "Session logged", nil
	})
	return s.back(w, r, "", msg, err)
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// ackMissed records that the learner saw the slipped date and keeps the pace.
// The steps do not change, so the version is forced.
func (s *Server) ackMissed(w http.ResponseWriter, r *http.Request) error {
	now := s.now()
	err := s.Store.Update(r.PathValue("id"), func(st *learner.State) error {
		v, err := learner.Build(s.Graph, st, now)
		if err != nil {
			return err
		}
		if v.MissedDays == 0 {
			return fmt.Errorf("%w: no missed days to reschedule", learner.ErrInvalid)
		}
		cause := fmt.Sprintf("Rescheduled after %d missed day(s): finish moved %d day(s) to %s",
			v.MissedDays, v.Slip, v.Schedule.Finish.Format(learner.DateLayout))
		st.MissedAcked = v.Today.AddDate(0, 0, -1).Format(learner.DateLayout)
		st.Record(v, cause, true, now)
		return nil
	})
	return s.back(w, r, "", "Rescheduled. Completed work and logged minutes are kept.", err)
}

// ---- agent ------------------------------------------------------------------

func (s *Server) ask(w http.ResponseWriter, r *http.Request) error {
	question := strings.TrimSpace(r.FormValue("question"))
	if question == "" || len(question) > 1000 {
		return s.back(w, r, "agent", "", fmt.Errorf("%w: ask a question of at most 1000 characters", learner.ErrInvalid))
	}
	st, err := s.Store.Get(r.PathValue("id"))
	if err != nil {
		return err
	}
	// The LLM call runs outside the store lock and on a copy; only its
	// result is written back.
	run, proposal := s.Agent.Ask(r.Context(), st, question, s.now())
	if run.Mode == "fallback" {
		s.Log.Warn("strategist fell back", "reason", run.Failure, "ms", run.Millis)
	}
	err = s.Store.Update(st.ID, func(st *learner.State) error {
		st.AddRun(run, proposal)
		return nil
	})
	return s.back(w, r, "agent", "", err)
}

func (s *Server) decide(w http.ResponseWriter, r *http.Request) error {
	accept := r.FormValue("decision") == "apply"
	var stale error
	msg := "Proposal rejected. Nothing changed."
	err := s.mutate(r, func(st *learner.State, _ *learner.View) (string, error) {
		p, err := st.Decide(s.Graph, r.PathValue("pid"), accept, s.now())
		if p == nil {
			return "", err
		}
		stale = err // the proposal is now marked stale, and that must be saved
		if accept && err == nil {
			msg = "Applied: " + p.Reason
		}
		return "Proposal from the " + p.Source + " applied: " + p.Reason, nil
	})
	if err == nil {
		err = stale
	}
	return s.back(w, r, pageOf(r), msg, err)
}

func (s *Server) startQuiz(w http.ResponseWriter, r *http.Request) error {
	id, _ := strconv.Atoi(r.FormValue("skill"))
	st, err := s.Store.Get(r.PathValue("id"))
	if err != nil {
		return err
	}
	v, err := learner.Build(s.Graph, st, s.now())
	if err != nil {
		return err
	}
	step, ok := v.Step(skills.ID(id))
	if !ok || !step.Open() {
		return s.back(w, r, "path", "", fmt.Errorf("%w: that is not an open step", learner.ErrInvalid))
	}
	background := st.Role
	if step.Credit != nil {
		background += ", knows " + v.Graph.Name(step.Credit.From)
	}
	if st.Style != "" {
		background += ", learns best " + st.Style
	}
	questions, err := s.Agent.Quiz(r.Context(), step.Name, step.Required, background)
	if err != nil {
		s.Log.Warn("assessment unavailable", "reason", agent.Describe(err))
		return s.back(w, r, "path", "", fmt.Errorf("%w: the AI assessment is unavailable right now (%s). Nothing changed; you can still complete or skip the step yourself",
			learner.ErrInvalid, agent.Describe(err)))
	}
	err = s.Store.Update(st.ID, func(st *learner.State) error {
		if st.Assessments == nil {
			st.Assessments = make(map[skills.ID]learner.Assessment)
		}
		st.Assessments[step.Skill] = learner.Assessment{ID: store.NewID(), At: s.now(), Level: step.Required, Questions: questions}
		return nil
	})
	return s.back(w, r, "path", "Three questions are waiting on the "+step.Name+" step.", err)
}

func (s *Server) gradeQuiz(w http.ResponseWriter, r *http.Request) error {
	id, _ := strconv.Atoi(r.FormValue("skill"))
	skill := skills.ID(id)
	answers := r.PostForm["answer"]
	st, err := s.Store.Get(r.PathValue("id"))
	if err != nil {
		return err
	}
	quiz, ok := st.Assessments[skill]
	if !ok || quiz.Graded || len(answers) != len(quiz.Questions) {
		return s.back(w, r, "path", "", fmt.Errorf("%w: there is no open assessment for that step", learner.ErrInvalid))
	}
	name := s.Graph.WithCustom(st.Custom).Name(skill)
	score, feedback, err := s.Agent.Grade(r.Context(), name, quiz.Level, quiz.Questions, answers)
	if err != nil {
		s.Log.Warn("grading unavailable", "reason", agent.Describe(err))
		return s.back(w, r, "path", "", fmt.Errorf("%w: grading is unavailable right now (%s). Your questions are kept; try again later",
			learner.ErrInvalid, agent.Describe(err)))
	}
	msg := fmt.Sprintf("Assessment: %d/100. Below the pass mark of %d, so the step stays.", score, agent.PassMark)
	err = s.Store.Update(st.ID, func(st *learner.State) error {
		// The model ran outside the lock, so the world may have moved. The
		// result is only written to the very quiz that was graded, once.
		cur, ok := st.Assessments[skill]
		if !ok || cur.Graded || cur.ID != quiz.ID {
			return fmt.Errorf("%w: this assessment was replaced or already graded while the answers were being checked; nothing changed", learner.ErrInvalid)
		}
		cur.Answers, cur.Score, cur.Feedback, cur.Graded = answers, score, feedback, true
		st.Assessments[skill] = cur
		if score < agent.PassMark {
			return nil
		}
		v, err := learner.Build(s.Graph, st, s.now())
		if err != nil {
			return err
		}
		step, ok := v.Step(skill)
		if !ok || !step.Open() || step.Required != cur.Level {
			msg = fmt.Sprintf("Assessment: %d/100 at %s level, but the plan changed while you were answering, so no skip is proposed. Take it again for the current plan.", score, cur.Level)
			return nil
		}
		reason := fmt.Sprintf("AI assessment %d/100 at %s level (provisional evidence, not proof)", score, cur.Level)
		p, err := st.Propose(s.Graph, "assessment", "Skip "+step.Name+": "+reason,
			[]learner.Change{{Op: "skip_step", Skill: step.Name, Reason: reason}}, s.now())
		if err != nil {
			return err
		}
		st.AddRun(learner.AgentRun{
			At: s.now(), Question: "Assessment of " + step.Name, Answer: feedback, Mode: "llm", Model: s.Agent.LLM.Model,
		}, p)
		msg = fmt.Sprintf("Assessment: %d/100. That suggests you can skip this step — confirm the proposal below.", score)
		return nil
	})
	return s.back(w, r, "path", msg, err)
}

// ---- demo controls ----------------------------------------------------------

// local returns p if it is a path on this site, and "/" otherwise.
func local(p string) string {
	if strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//") && !strings.Contains(p, "\\") {
		return p
	}
	return "/"
}

func (s *Server) setFault(w http.ResponseWriter, r *http.Request) error {
	if !s.Faults.Set(agent.Fault(r.FormValue("fault"))) {
		http.Error(w, "Unknown fault.", http.StatusBadRequest)
		return nil
	}
	s.Log.Info("failure simulation changed", "fault", r.FormValue("fault"))
	http.Redirect(w, r, local(r.FormValue("back")), http.StatusSeeOther)
	return nil
}

func (s *Server) setClock(w http.ResponseWriter, r *http.Request) error {
	days, err := strconv.Atoi(r.FormValue("days"))
	if err != nil || days < 0 || days > 365 {
		http.Error(w, "Days must be between 0 and 365.", http.StatusBadRequest)
		return nil
	}
	s.clockOffset.Store(int64(days))
	http.Redirect(w, r, local(r.FormValue("back")), http.StatusSeeOther)
	return nil
}

// ---- template helpers -------------------------------------------------------

func statusLabel(s learner.StepStatus) string {
	switch s {
	case learner.InProgress:
		return "In progress"
	case learner.Completed:
		return "Completed"
	case learner.Blocked:
		return "Blocked"
	case learner.Skipped:
		return "Skipped"
	}
	return "Not started"
}

var funcs = template.FuncMap{
	"hrs":   func(h float64) string { return strconv.FormatFloat(h, 'f', 1, 64) },
	"pct":   func(f float64) int { return int(f*100 + 0.5) },
	"num":   func(v any) string { return fmt.Sprintf("%d", v) },
	"day":   func(t time.Time) string { return t.Format("Mon 2 Jan 2006") },
	"stamp": func(t time.Time) string { return t.Format("2 Jan 15:04") },
	"label": statusLabel,
	"levels": func() []skills.Level {
		return []skills.Level{skills.Aware, skills.Working, skills.Proficient, skills.Expert}
	},
	"custom":  func(id skills.ID) bool { return id >= skills.CustomBase },
	"trusted": func(c plan.Claim) skills.Level { return min(c.Level, plan.ExperienceCap(c.Years)) },
	"lastVersion": func(vs []learner.Version) *learner.Version {
		if len(vs) == 0 {
			return nil
		}
		return &vs[len(vs)-1]
	},
	"prev": func(steps []learner.StepView, i int) *learner.StepView {
		for j := i - 1; j >= 0; j-- {
			if steps[j].Open() {
				return &steps[j]
			}
		}
		return nil
	},
	// doneShare is the part of the from-zero effort finished here, in percent,
	// so the route bar can draw it next to the share prior knowledge covers.
	"doneShare": func(v *learner.View) int {
		return (100 - int(v.Analysis.KnownShare*100+0.5)) * v.Percent / 100
	},
	"verdict": func(g plan.Gap) string {
		switch {
		case g.Status == plan.Met:
			return "skip"
		case g.Credit != nil || g.Status == plan.Partial:
			return "adapt"
		}
		return "learn"
	},
	"reverse": func(v any) any {
		switch s := v.(type) {
		case []learner.Version:
			out := make([]learner.Version, len(s))
			for i, x := range s {
				out[len(s)-1-i] = x
			}
			return out
		case []learner.AgentRun:
			out := make([]learner.AgentRun, len(s))
			for i, x := range s {
				out[len(s)-1-i] = x
			}
			return out
		}
		return v
	},
}

// cameFrom sends a form on the guided start page back there.
func cameFrom(r *http.Request, page string) string {
	if r.FormValue("from") == "start" {
		return "start"
	}
	return page
}

// ---- guided start -----------------------------------------------------------

// intake turns a sentence about the learner into skills on the profile.
func (s *Server) intake(w http.ResponseWriter, r *http.Request) error {
	var msg string
	err := s.mutate(r, func(st *learner.State, v *learner.View) (string, error) {
		heard, err := st.Hear(v.Graph, r.FormValue("text"))
		msg = fmt.Sprintf("Understood %d skill%s. Correct anything I got wrong, then pick where to go.", len(heard), plural(len(heard)))
		return "Skills described in a sentence", err
	})
	return s.back(w, r, "start", msg, err)
}

// intakePreview answers while the learner is still typing. It changes nothing.
func (s *Server) intakePreview(w http.ResponseWriter, r *http.Request) error {
	st, err := s.Store.Get(r.PathValue("id"))
	if err != nil {
		return err
	}
	text := r.FormValue("text")
	heard, _ := learner.Listen(s.Graph.WithCustom(st.Custom), text[:min(len(text), 2000)])
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	return json.NewEncoder(w).Encode(heard)
}

// destination is a preset goal seen from where the learner stands today.
type destination struct {
	Goal    skills.Goal
	Covered float64 // share of the effort prior knowledge already covers
	Hours   float64
	Steps   int
	Finish  time.Time
	Route   string // the open steps in order, as star ids, for the preview in the sky
}

// destinations ranks the preset goals by how much of each the learner
// already covers, so the head start is visible before a goal is chosen.
func (s *Server) destinations(st *learner.State) []destination {
	var out []destination
	for _, g := range s.Graph.Goals() {
		c := st.Clone()
		if c.SetGoal(presetGoal(g)) != nil {
			continue
		}
		v, err := learner.Build(s.Graph, c, s.now())
		if err != nil {
			continue
		}
		d := destination{Goal: g, Covered: v.Analysis.KnownShare, Hours: v.HoursLeft, Finish: v.Schedule.Finish}
		var ids []string
		for _, step := range v.Steps {
			if step.Open() {
				d.Steps++
				ids = append(ids, strconv.Itoa(int(step.Skill)))
			}
		}
		d.Route = strings.Join(ids, ",")
		out = append(out, d)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Covered > out[j].Covered })
	return out
}

// peek answers "what would this skill take?" for a star on the map.
func (s *Server) peek(w http.ResponseWriter, r *http.Request) error {
	st, err := s.Store.Get(r.PathValue("id"))
	if err != nil {
		return err
	}
	v, err := learner.Build(s.Graph, st, s.now())
	if err != nil {
		return err
	}
	n, _ := strconv.Atoi(r.URL.Query().Get("skill"))
	sk, ok := v.Graph.Skill(skills.ID(n))
	if !ok {
		http.Error(w, "No such skill.", http.StatusNotFound)
		return nil
	}
	p := struct {
		L      *learner.State
		Name   string
		Step   *learner.StepView
		Have   skills.Level
		Effect []string
		Reason string
	}{L: st, Name: sk.Name}
	if step, ok := v.Step(sk.ID); ok {
		p.Step = step
	}
	for _, c := range st.Claims {
		if c.Skill == sk.ID {
			p.Have = min(c.Level, plan.ExperienceCap(c.Years))
		}
	}
	if p.Step == nil && p.Have == skills.None {
		if p.Effect, err = st.Preview(s.Graph, []learner.Change{{Op: "add_skill", Skill: sk.Name}}, s.now()); err != nil {
			p.Reason = strings.TrimPrefix(err.Error(), "invalid: ")
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	return s.pages["dashboard"].ExecuteTemplate(w, "peek", p)
}

// ---- skill space ------------------------------------------------------------

// star is one skill in the 3D skill space. The page carries the stars as a
// plain list; static/space.js draws them.
type star struct {
	ID, Parent int
	Name       string
	State      string // "", have, learn, next or done
	Step       int    // position in the learning path, 0 if it is not a step
	Progress   int    // percent of an open step already logged
}

// newStars marks every skill in the graph with what it means to the learner.
// With no learner it shows the example the home page describes in words.
func newStars(g *skills.Graph, v *learner.View) []star {
	state, step, progress := map[skills.ID]string{}, map[skills.ID]int{}, map[skills.ID]int{}
	if v == nil {
		for _, name := range []string{"Python", "Django", "REST API", "PostgreSQL", "SQL"} {
			if id, ok := g.Resolve(name); ok {
				state[id] = "have"
			}
		}
		for i, name := range []string{"Golang", "Linux", "Docker"} {
			if id, ok := g.Resolve(name); ok {
				state[id], step[id] = "learn", i+1
				if i == 0 {
					state[id] = "next"
				}
			}
		}
	} else {
		for _, c := range v.State.Claims {
			if c.Level > 0 {
				state[c.Skill] = "have"
			}
		}
		for _, gap := range v.Analysis.Gaps {
			if gap.Status == plan.Met {
				state[gap.Skill] = "have"
			}
		}
		for _, s := range v.Steps {
			step[s.Skill] = s.N
			if s.Open() && s.Hours > 0 {
				progress[s.Skill] = min(int(float64(s.Minutes)/(s.Hours*60)*100), 100)
			}
			switch {
			case !s.Open():
				state[s.Skill] = "done"
			case v.Next != nil && v.Next.Skill == s.Skill:
				state[s.Skill] = "next"
			default:
				state[s.Skill] = "learn"
			}
		}
	}
	all := g.All()
	out := make([]star, len(all))
	for i, sk := range all {
		out[i] = star{ID: int(sk.ID), Name: sk.Name, State: state[sk.ID], Step: step[sk.ID], Progress: progress[sk.ID]}
		if sk.ParentID != nil {
			out[i].Parent = int(*sk.ParentID)
		}
	}
	return out
}

// ---- skill diagram ----------------------------------------------------------

// diagram is a left-to-right drawing of the analysed skills: prerequisites
// on the left, the skills that need them on the right.
type diagram struct {
	W, H  int
	Nodes []node
	Edges []edge
}

type node struct {
	X, Y  int
	Name  string
	Class string
}

type edge struct {
	X1, Y1, X2, Y2 int
	Supplemental   bool
}

// D is the edge as an SVG path: a curve that leaves and arrives horizontally.
func (e edge) D() string {
	mid := (e.X1 + e.X2) / 2
	return fmt.Sprintf("M%d,%d C%d,%d %d,%d %d,%d", e.X1, e.Y1, mid, e.Y1, mid, e.Y2, e.X2, e.Y2)
}

func newDiagram(v *learner.View) *diagram {
	const colW, rowH, boxW, boxH = 220, 46, 160, 30
	gaps := v.Analysis.Gaps
	if len(gaps) == 0 {
		return nil
	}
	byID := make(map[skills.ID]plan.Gap, len(gaps))
	for _, g := range gaps {
		byID[g.Skill] = g
	}
	depth := make(map[skills.ID]int, len(gaps))
	var depthOf func(id skills.ID) int
	depthOf = func(id skills.ID) int {
		if d, ok := depth[id]; ok {
			return d
		}
		d := 0
		for _, p := range byID[id].Prereqs {
			d = max(d, depthOf(p.ID)+1)
		}
		depth[id] = d
		return d
	}
	d := &diagram{}
	rows := make(map[int]int)
	at := make(map[skills.ID]node, len(gaps))
	for _, g := range gaps {
		col := depthOf(g.Skill)
		n := node{X: 10 + col*colW, Y: 10 + rows[col]*rowH, Name: g.Name, Class: string(g.Status)}
		if step, ok := v.Step(g.Skill); ok {
			switch {
			case step.Status == learner.Completed, step.Status == learner.Skipped:
				n.Class = string(step.Status)
			case v.Next != nil && v.Next.Skill == g.Skill:
				n.Class += " next"
			}
		}
		rows[col]++
		at[g.Skill] = n
		d.Nodes = append(d.Nodes, n)
		d.W, d.H = max(d.W, n.X+boxW+10), max(d.H, n.Y+boxH+10)
	}
	for _, g := range gaps {
		to := at[g.Skill]
		for _, p := range g.Prereqs {
			from := at[p.ID]
			d.Edges = append(d.Edges, edge{
				X1: from.X + boxW, Y1: from.Y + boxH/2, X2: to.X, Y2: to.Y + boxH/2,
				Supplemental: p.Source == skills.Supplemental,
			})
		}
	}
	return d
}
