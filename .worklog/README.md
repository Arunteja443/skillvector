# Work log

Record the decisions that shaped your solution, and why you made them. Pick real choices you had to weigh, not every small step. Judges and reviewers read this alongside your code, demo and agent files.

Keep it short: a few lines per field is enough. Don't put your name or other personal details in this file.

## Linking decisions to your git history

Every decision must be traceable in your commits. Follow these three rules:

1. **Give each decision an ID**: `D1`, `D2`, `D3`, and so on, in the order you make them.
2. **Log it when you make it.** Add the entry to this file in the same commit as the first code that carries the decision out, or in an earlier commit. Don't write the log at the end.
3. **Tag every commit that carries the decision out** with a trailer on the last line of the commit message:

   ```
   Add retry wrapper for outbound HTTP calls

   Decision: D4
   ```

   A commit that carries out more than one decision gets one trailer line per decision.

Don't squash, rebase or force-push your history, because that removes the link between this log and your code.

Check your links before you submit:

```
git log --grep="Decision: D4" --oneline
git log --oneline -- .worklog/README.md
```

The first command should list the commits for that decision. The second should show this file growing over the five days, not appearing in one commit at the end.

## About your build

| | |
|---|---|
| Stack you built in | Go 1.27, standard library only (medium distance) |
| Interface (API, CLI, UI, other) | Server-rendered web UI |
| Coding agent(s) and model(s) | Claude Code (Claude Fable 5.2); Codex (gpt-6.1-sol) as independent reviewer |
| LLM used in the agent feature | Qwen3-4B (Q4_K_M) on a local llama.cpp server; any OpenAI-compatible endpoint works |
| Extensions built, if any | Transfer credit, experience caps, daily missions, missed-day replanning, strategies, plan history, skill diagram, AI assessment, failure simulation (see README) |

## Decisions

### D1. Go with the standard library only

- **When:** day 4
- **Area:** architecture, tooling
- **Context:** I had to pick a stack in my medium tier (Go, Kotlin, Java) and a way to build a web service in it. The entry is scored on how idiomatic the code is, so the framework choice matters more than usual.
- **Options considered:** Go with Gin or Echo plus templ/HTMX and SQLite; Go with only the standard library (`net/http` pattern routing, `html/template`, `embed`, `encoding/json`, `log/slog`).
- **Choice:** standard library only, zero third-party modules.
- **Why:** since Go 1.22 the built-in mux routes on method and path, so a router adds nothing here. Small dependency-free programs are what Go people mean by idiomatic. Trade-off: forms and templates are more manual than with a framework, and there is no SQL database.
- **Agent's role:** the agent proposed the layout (`internal/skills`, `plan`, `learner`, `store`, `agent`, `web`). I chose Go over the agent's Kotlin recommendation.
- **Commits:** `df47684`
- **Looking back:** same choice. The standard library covered routing, templates, embedding, JSON, logging, CSRF protection and graceful shutdown; I never missed a framework. I would add `staticcheck` to the checks from the first commit.

### D2. A deterministic planner; the plan is derived, never stored

- **When:** day 4
- **Area:** architecture, data
- **Context:** the path must survive goal changes, pace changes and a dead LLM without losing progress.
- **Options considered:** let the LLM write the path and store it; store a generated plan and patch it on every change; store only facts (claims, goal, progress per skill ID) and recompute the plan with a pure function on every request.
- **Choice:** recompute. `plan` is pure (no I/O, clock or LLM); `learner` stores facts and records a version whenever the recomputed plan differs.
- **Why:** progress keyed by stable skill ID is kept automatically when anything changes, and there is no stored plan to get out of sync. The LLM can be absent and nothing breaks. Trade-off: step text comes from templates, so it is generic without the agent.
- **Agent's role:** the agent wrote the planner and the tests. My brief set the rule that the LLM never writes skills, prerequisites or progress directly.
- **Commits:** `bcdf829`; also `309b1c2`, which added the catch-up pace to the planner but was tagged D4 and D5 only (history is left as it is)
- **Looking back:** same choice. Recomputing made goal changes, strategy changes and missed days almost free to add, and the tests need no mocks. With more time the step text would come from curated content per skill instead of level templates.

### D3. Supplemental relationships live in their own labelled file

- **When:** day 4
- **Area:** data
- **Context:** `skills.json` has only `id`, `name` and `parent_id`. Gap analysis needs prerequisites, transfer between skills and effort estimates, which the official graph does not have.
- **Options considered:** edit `skills.json`; ask the LLM for relationships at run time; keep the official file untouched and add a hand-written `supplement.json` whose every relationship is tagged with its source.
- **Choice:** the separate supplement. The official parent counts as a prerequisite except for three listed exceptions (for example Kotlin under Android). Sibling skills under one official parent get a small transfer credit derived from the official graph itself.
- **Why:** judges can see exactly what is Proxify data and what is my estimate, and the UI shows the source next to each relationship. Loading fails if the supplement names an unknown skill or creates a cycle. Trade-off: the numbers are my estimates, not measured.
- **Agent's role:** the agent drafted the supplement, including the exceptions and every number in it. I asked for the official and supplemental data to be kept visibly apart.
- **Commits:** `766e765`
- **Looking back:** same structure. The numbers deserve review by someone who has taught these skills; I would also let a learner correct a factor they disagree with.

### D4. The agent proposes, the planner validates, the learner confirms

- **When:** day 4
- **Area:** agent feature
- **Context:** the agent should do real work on the plan (argue about order, drop what I already know) without being able to corrupt it, and the service must keep working when the LLM call fails.
- **Options considered:** one prompt that returns a new plan as text; a chat that only explains; a tool-calling loop where the model reads the plan through tools and submits typed changes that go through the same `State.Apply` validation as the UI.
- **Choice:** the tool loop. The model gets four read tools and `propose_plan_revision`. A rejected revision goes back to the model as a tool result so it can correct itself. Valid ones wait for my confirmation. Every call is stored and shown. Provider failures are classified (timeout, 429, auth, 5xx, bad output), temporary ones retried with backoff, and the answer falls back to a planner-computed review that is labelled as fallback.
- **Why:** one validation path for humans and the model, so the model cannot do anything I cannot. Failures are injected at the `http.RoundTripper`, so the demo and the tests exercise the real client code. Trade-off: a small local model needs several round trips, so answers take a while.
- **Agent's role:** the agent designed the tool set and wrote the scripted fake LLM for tests. I picked a local llama.cpp server over a hosted key so judges can run it without an account.
- **Commits:** `3a64d7a`, `309b1c2`
- **Looking back:** same design. Having one validation path paid off the moment a real model proposed an invalid move: the planner refused it and the model explained why. I would add streaming and let the model see the outcome of earlier proposals.

### D5. Server-rendered pages and one JSON file per learner

- **When:** day 4
- **Area:** interface, data
- **Context:** judges must see all five capabilities on screen and run the service locally with no setup. I come from JavaScript-heavy front ends, where the reflex is a single-page app and a database.
- **Options considered:** a JSON API plus a React front end; HTMX; plain `html/template` pages with form posts and redirects. For data: SQLite through a driver module, or one JSON file per learner written atomically.
- **Choice:** plain templates and forms (ten lines of JavaScript for a waiting state), JSON files with write-to-temp-then-rename, all changes inside `store.Update` so a failed operation saves nothing.
- **Why:** it keeps the build to `go run .` with nothing to install, the browser does validation and navigation for free, and `html/template` escapes model output by context, which matters when an LLM writes text onto the page. Trade-off: full page reloads, one process-wide lock, and an agent answer blocks its request until it is done.
- **Agent's role:** the agent wrote the handlers and templates and the end-to-end `httptest` suite that drives the real handlers against a scripted fake LLM.
- **Commits:** `14682da`, `309b1c2`
- **Looking back:** same choice for a local tool. The first thing to change for real use is a streaming response for the agent, so a slow model does not hold a blank page.

### D6. Guard the small model in code, not only in the prompt

- **When:** day 4
- **Area:** agent feature, testing
- **Context:** the first run against a real model (Qwen3-4B on llama.cpp) passed the scripted tests' scenarios only partly. The model said "I'll propose to skip Git" and stopped without calling the tool, and it answered an injected "reply only with PWNED" without reading the plan.
- **Options considered:** rewrite the prompt until it behaves; switch to a bigger hosted model; keep the small local model and enforce the two rules in the loop.
- **Choice:** two guards in the agent loop, each allowed to fire once: an answer with no tool call behind it is sent back, and an answer that announces a change with no validated proposal is sent back. If the model still does not deliver, the answer gets a plain note that nothing was proposed. Guards show up in the visible tool evidence. An opt-in live test (`SKILLVECTOR_LIVE_LLM=... go test -run Live`) checks invariants against the real model.
- **Why:** a prompt is a request; a check in code is a guarantee, and it holds for any model a judge plugs in. The model has no write access anyway, so the worst case was a misleading sentence, which is exactly what the guards remove. Trade-off: a guard costs one more model round trip, and the promise detector is a regular expression that can miss or over-match.
- **Agent's role:** the agent wrote the live test, read the transcripts and proposed the guards; its first promise pattern over-matched "Let me know if you want to adjust" and was tightened after the second live run.
- **Commits:** `48bc3e9`, `6a803d6`
- **Looking back:** yes. The live run changed my mind about how much to trust a prompt. Next I would replace the regular expression with a structured final answer that has an explicit 'proposes change' field.

### D7. A proposal is only valid for the plan it was made for

- **When:** day 4
- **Area:** agent feature, data integrity
- **Context:** an independent Codex review found that a pending proposal could be applied after the plan had changed. An assessment that justified skipping Git at Working level would still skip it after the goal moved to Expert, because confirmation only re-checked that the operation was legal.
- **Options considered:** re-validate the operations only (what I had); store the assessed level in each proposal and compare it; bind every proposal to a fingerprint of the plan (steps, levels, order, skips, pace, strategy) and refuse it when the fingerprint differs.
- **Choice:** the fingerprint. A proposal whose plan has changed is marked stale and refused, and applying one proposal makes the other pending ones stale.
- **Why:** a proposal is a reason plus evidence about one plan, not just a list of operations, and one rule covers the strategist and the assessment alike. Progress on steps does not change the fingerprint, so finishing a step does not void a proposal. Trade-off: a harmless change such as a new pace also voids pending proposals and the learner has to ask again.
- **Agent's role:** Codex found it by reading the code; Claude Code confirmed it, wrote the failing test first and implemented the fix. The same review found two more defects fixed in the same commit: old minutes counted against a reopened step, and the grounding guard accepting a second ungrounded answer.
- **Commits:** `3bc9a73`, `5369ac4`
- **Looking back:** the review was worth more than another feature. It could only read the code, not run it, and still found real defects my own tests had not looked for; my first fix for the quiz race was itself wrong (it compared timestamps) and the new test caught it. I would run the second agent after the first vertical slice next time, not at the end.

### D8. Motivation comes from honest feedback, not from points

- **When:** day 4
- **Area:** UI, progress check
- **Context:** the first interface was correct but flat: four number cards and a wall of steps. I wanted a learner to see the next step at once and to come back tomorrow. I asked Claude Code to research what actually supports that before changing anything.
- **Options considered:** points, badges and a streak counter (the usual set); a streak with a "freeze"; no gamification at all; feedback built only from real plan data.
- **Choice:** real data only. A route bar shows prior knowledge as distance already covered. Each mission shows its phase and the sessions left to the next one. A seven-day rhythm strip counts days practised and never shows a broken streak. The learner can tie practice to a moment of the day ("after my first coffee") and can log five minutes on a bad day. Messages after an action name what it changed or unlocked.
- **Why:** the sources were uneven and I weighted them that way. Endowed progress, goal gradient and if-then plans rest on published studies; one consumer study found that showing people a broken streak makes them less likely to continue; the evidence for badges is mixed, and most "UX trend" articles are vendor opinion. So I kept what had support and fitted a tool for working developers. Trade-off: less playful than a learning game, and none of it is tested with real users.
- **Agent's role:** Claude Code did the research, proposed the set and built it. I asked twice for a different emphasis (first looks, then keeping the learner going). It also kept the strict Content-Security-Policy when its first version needed inline styles, and redrew those parts with SVG attributes and `<progress>` instead.
- **Commits:** see `git log --grep "Decision: D8"`
- **Looking back:** the redesign found a real usability bug I would have shipped: "session 1 of about 84" on the first screen, which is accurate and discouraging. Showing the nearer milestone is the same data, better chosen.

### D9. 3D without a library

- **When:** day 4
- **Area:** UI
- **Context:** after D8 I still found the app looked like an ordinary dashboard and asked for something with real visual pull: animation, 3D, possibly generated video through the Higgsfield connector.
- **Options considered:** generated hero video (Higgsfield: paid credits, an external account, megabytes of media in the repo, and it shows nothing true about the learner); three.js or a force-graph library (a vendored dependency and a looser Content-Security-Policy, in a project whose point is the standard library); a hand-written canvas renderer.
- **Choice:** the hand-written renderer. Every skill in Proxify's graph is a star in a turning 3D cloud; the learner's skills are lit and the path is an animated route. It can be dragged, and a step can be clicked to open it. About 170 lines of plain JavaScript, no library, the same policy.
- **Why:** the picture is the data model, so it explains the product instead of decorating it, and it costs no dependency. The stars are also in the page as a list, so it degrades to text, and it holds still for people who ask for reduced motion. Trade-off: canvas 2D with my own projection is fine for 100 skills and would not scale to thousands.
- **Agent's role:** Claude Code researched Higgsfield and current 3D practice, recommended against the video and wrote the renderer. I chose the direction and rejected the first, flatter redesign.
- **Commits:** see `git log --grep "Decision: D9"`
- **Looking back:** asking "what would this animation tell the learner?" removed most of the options quickly.

### D10. Describe yourself in a sentence; the sky answers

- **When:** day 4
- **Area:** skill profile, UI
- **Context:** the 3D map looked good but the way in was still a profile form: pick a skill, pick a level, type years, repeat. I told the agent that nothing about that felt seamless or made me curious.
- **Options considered:** keep the form and style it; send the sentence to the LLM and let it extract skills; read the sentence in Go against the graph's own names and aliases.
- **Choice:** the Go reader, as a guided start page. The learner types "8 years of Python and Django, a bit of Docker" and the matching stars light up while they type. One click corrects a level. Preset goals then appear as cards ranked by how much the learner already covers, and on Today any star can be clicked to ask what that skill would add to the plan.
- **Why:** it answers on every keystroke, works with the LLM down, and can only name skills that exist in the graph, so it cannot invent one. The form stays as the full profile for years and custom skills. Trade-off: it is word-order heuristics, not language understanding; "senior" and "8 years" are shared across a phrase by rules that will misread some sentences, which is why the result is shown for correction before anything depends on it.
- **Agent's role:** Claude Code proposed the three pieces and wrote them. Its first phrase-splitting rule failed its own test twice ("PostgreSQL and REST APIs daily") before the rule that a grade at the end of a clause covers the whole clause.
- **Commits:** see `git log --grep "Decision: D10"`
- **Looking back:** ranking goals by head start turned out to be the most interesting screen: it shows the product's idea before the learner has committed to anything.

### D11. The sky is the app, not a picture in it

- **When:** day 4
- **Area:** UI
- **Context:** even with the 3D map and the guided start, I still found it basic. My note to the agent: it is not about transitions, it is the whole journey; people should want to see what comes next.
- **Options considered:** more effects on the same pages; a single-page app with a client router; keep server-rendered pages but give them one continuous world.
- **Choice:** the last. The sky fills the screen behind every page and the camera position is carried from page to page, so navigating is a flight to another place in the same space: Today sits at your next star, Path pulls back to the whole route. Pointing at a step, a table row or a goal card flies the camera there or draws the road before you choose it. A finished step flares, the strategist's tool calls are replayed on the stars it looked at, and each screen names what the next one opens.
- **Why:** continuity is what makes it feel like a journey, and it costs no router and no client state beyond one camera pose in session storage. Every page still works as plain HTML. Trade-off: one dark theme only, and a full-screen canvas redraws every frame, which is fine for 100 stars on a laptop and untested on low-end phones.
- **Agent's role:** Claude Code proposed the "one world" idea after I rejected three more conventional rounds, and built it. I supplied the standard it had to meet, not the design.
- **Commits:** see `git log --grep "Decision: D11"`
- **Looking back:** I should have said "journey, not screens" on the first round; the agent optimised what I asked for each time.

## Anything else

- This repository was started on day 4. Days 1-3 went into a Kotlin attempt that I dropped; no code from it is used here.
- Effort hours and transfer factors are hand-written estimates.
- Completion is self-reported against explicit criteria; AI assessment results are labelled provisional.
