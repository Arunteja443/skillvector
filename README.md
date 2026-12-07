# SkillVector

**What you already know is a head start.** SkillVector takes a developer's current
skills and a goal (a role, a stack or a project) and returns the shortest ordered
learning path: what to skip, what carries over from another stack, what is left,
and what to do in today's 20 minutes.

Built for the Proxify "Go beyond your stack" hackathon.

| | |
|---|---|
| **Stack** | **Go** (1.25+), standard library only: no third-party modules |
| Interface | Server-rendered web UI |
| Agent LLM | Any OpenAI-compatible endpoint; developed against a local llama.cpp server |
| Storage | One JSON file per learner in `./data` |

## Run it

You need Go 1.25 or newer. Nothing else.

    go run .

Open <http://127.0.0.1:8090> and click **Load a demo learner** (a fictional senior
Python developer who wants to become a Go backend engineer), or start your own profile.

Everything except the agent's answers works with no LLM at all. With no LLM the
Strategist page says so and answers in a labelled fallback mode.

### With an LLM (optional)

Point it at any OpenAI-compatible chat completions endpoint that supports tool calls:

    # local, no account: llama.cpp with a tool-calling model
    llama-server -hf Qwen/Qwen3-4B-GGUF:Q4_K_M --jinja --port 11434 -c 8192 --reasoning off --alias Qwen3-4B
    go run . -llm-model Qwen3-4B

    # or a hosted endpoint
    LLM_BASE_URL=https://api.openai.com/v1 LLM_MODEL=gpt-4o-mini LLM_API_KEY=... go run .

`LLM_API_KEY` is read from the environment only and is never stored or logged.
Flags: `-addr`, `-data`, `-llm-url`, `-llm-model`, `-llm-timeout` (`go run . -h`).

### Test it

    go test ./...                # about 105 cases, no internet, no LLM needed
    go test -race ./...
    gofmt -l . && go vet ./...   # both print nothing

Against a real model (opt-in; checks invariants, not wording). Last run against
Qwen3-4B on llama.cpp: 4 of 4 passed.

    SKILLVECTOR_LIVE_LLM=http://127.0.0.1:11434/v1 LLM_MODEL=Qwen3-4B go test ./internal/agent -run Live -v

## The five core capabilities

| Capability | Where | What happens |
|---|---|---|
| Skill profile | **Profile** | Skills with level and years, current role, goal (preset role/stack/project or your own), time per day, target date. Aliases (`k8s`, `postgres`, `ts`) resolve to the official skill; unknown names become custom skills; nothing is duplicated. A level held for a short time is counted lower. |
| Gap analysis | **Gaps** | Starts from the official `skills.json`. Each required skill gets a verdict: **skip** (you have it), **adapt** (transfer credit from a skill you know) or **learn**, with the reason it is there and the hours. Add or remove skills; removing a prerequisite another step still needs is refused. |
| Learning path | **Path** | Steps in prerequisite order, each with objective, reason, estimate, exercise, completion criteria, expected outcome and a documentation link. Three strategies (fastest, balanced, deep) with their cost. |
| Progress check | **Today**, **Path**, **History** | Mark steps started, completed, blocked or skipped (with a reason). The next step and remaining effort update. When the path changes (goal, pace, scope, missed days) the plan is recalculated, completed work is kept, and the change is recorded with what changed and why. |
| Agent feature | **Strategist** | An LLM that reads your real plan through tools, argues with you, and proposes revisions. The planner validates each proposal; you apply or reject it. Every tool call is shown. |

## How the agent works, and how it fails

The model gets four read tools (`get_profile`, `get_gap_analysis`,
`get_learning_path`, `inspect_skill`) and one write-shaped tool,
`propose_plan_revision`, which takes typed changes (`skip_step`, `move_before`,
`set_level`, `add_skill`, `remove_skill`, `set_minutes`, `set_strategy`).

- The model **cannot change state**. A proposal goes through the same
  `State.Apply` validation as the UI's own buttons. If the planner rejects it
  (unknown skill, moving a step before its prerequisite, bad level) the rejection
  goes back to the model as a tool result so it can correct itself or explain.
- A valid proposal waits for the learner and is bound to the plan it was made
  for. If the goal, scope, pace or strategy changes first, it is refused as
  stale: evidence about one plan does not authorise a change to another.
- Two guards run in code, because a prompt is only a request: an answer with
  no planner-answered tool call behind it is sent back once, and a second such
  answer is dropped for the fallback. An answer that announces a change without
  a validated proposal is also sent back once. Guard hits are shown with the tool calls.
- Provider failures are classified: timeout, rate limit, bad credentials,
  outage, unusable output. Temporary ones are retried with backoff, bounded.
  When the model still cannot answer, the learner gets a plan review **computed
  by the planner**, labelled *Fallback* with the reason. No fake AI answer.
- The AI assessment ("I know this — test me") has no fallback on purpose: with no
  LLM it says it is unavailable and changes nothing.

**See it fail:** open *Demo controls* in the bottom right corner of any page and choose a
failure (provider down, timeout, 429, 401, 503, malformed JSON, empty reply,
invalid tool arguments). The failure is injected at the HTTP transport, so the
real client code handles it. Profile, gaps, path and progress keep working; set
it back to *Off* and the agent recovers on the next question.

## Extensions

1. **Transfer credit** between skills, with what carries over and what differs, and hours saved.
2. **Experience-capped claims** and **inferred prerequisites** (knowing PostgreSQL implies SQL).
3. **Daily missions** sized to 10/20/30/60 minutes, in orient/build/verify phases.
4. **Missed-day replanning**: keep the pace and accept the new date, or a suggested catch-up pace.
5. **Target date check**: warns when the pace misses it and offers the pace that meets it.
6. **Three strategies** compared side by side.
7. **Plan version history** with a diff and a cause for every change.
8. **Skill dependency diagram** (inline SVG) showing official and supplemental edges.
9. **AI competency assessment**: three generated questions, graded, turned into a skip proposal you confirm. Provisional evidence, labelled as such.
10. **Challenge mode**: argue with the strategist about order, scope and pace.
11. **LLM failure simulation** and a demo clock.

## What is official and what is not

`skills.json` is Proxify's file, byte for byte. It has only `id`, `name` and
`parent_id`. Everything else — extra prerequisites, transfer factors, effort
hours, preset goals, documentation links — is this project's own estimate in
[`internal/skills/supplement.json`](internal/skills/supplement.json). The two are
never mixed silently: each relationship carries its source and the UI shows it.

## Code map

    main.go                 wiring, flags, graceful shutdown
    internal/skills         official graph + labelled supplement
    internal/plan           pure planner: gaps, transfer, ordering, schedule, missions
    internal/learner        one learner's state, validated changes, plan versions
    internal/store          JSON file per learner, atomic writes
    internal/agent          LLM client, tools, strategist, fallback, fault injection
    internal/web            handlers, templates, static files

The plan is never stored. It is recomputed from facts (claims, goal, progress per
skill ID) on every request, which is why a goal change cannot lose progress and
why the service does not need the LLM.

## Safety notes

Listens on localhost only by default. No login: learner IDs are random and the
server rejects cross-site form posts. Templates escape all output, including
model output. The store rejects IDs that are not 16 hex characters. Request
bodies are limited to 64 KB. Do not expose it to a network as is.

## Submission files

- Decision log: [`.worklog/README.md`](.worklog/README.md)
- Agent configuration: [`AGENTS.md`](AGENTS.md), [`CLAUDE.md`](CLAUDE.md)
- Stack tiers table from the starter kit: [`STACK_TIERS.md`](STACK_TIERS.md)
- Three-minute demo script: [`DEMO.md`](DEMO.md)

## Known limits

- Step exercises and criteria come from level templates, so they read generic for some skills.
- Completion is self-reported against criteria; the AI assessment is provisional evidence.
- History records changes to the plan. Completing a step or logging time is progress and shows on the Path page.
- An independent Codex review read the code but could not run it in its sandbox; its three High and six Medium findings are fixed (see D7 in the work log).
- The promise guard is a regular expression and can miss or over-match.
- A small local model gives short, sometimes clumsy answers; the guarantees come from the planner, not the model.
