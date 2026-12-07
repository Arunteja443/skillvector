# AGENTS.md

SkillVector: a Go service that turns a developer's skills and a goal into a
dependency-ordered learning path. Built for the Proxify "Go beyond your stack"
hackathon. Read `README.md` for the product and `.worklog/README.md` for decisions.

## Layout

- `main.go` wires everything; embeds the official `skills.json`.
- `internal/skills` official graph + `supplement.json` (our own, labelled, estimates).
- `internal/plan` pure planner: gap analysis, transfer credit, path order, schedule.
- `internal/learner` one learner's state and the only operations that change it.
- `internal/store` JSON file per learner, atomic writes.
- `internal/agent` LLM client, tools, strategist, fallback.
- `internal/web` handlers, templates, static files.

## Commands

    go run .                 # serve on http://127.0.0.1:8090
    go test ./...            # all tests; none need a network or an LLM
    gofmt -l . && go vet ./...   # must print nothing

## Rules

- Standard library only. Do not add a module without a decision-log entry.
- `internal/plan` stays pure: no I/O, no clock, no LLM. Pass time in.
- Never edit `skills.json`. New relationships go in `supplement.json`.
- The LLM never mutates state. It proposes `learner.Change` values; `State.Apply`
  validates them and the learner confirms.
- All state changes go through `store.Update` so a failed operation saves nothing.
- Errors: wrap with `%w`, check with `errors.Is`; user-fixable input wraps `learner.ErrInvalid`.
- Tests are table-driven and use `httptest` fakes for the LLM. No real provider in `go test`.
- No secrets, keys, personal paths or emails in code, logs, data or commits.

## Decisions and commits

Each real decision gets an entry in `.worklog/README.md` in (or before) the first
commit that carries it out, and that commit ends with a `Decision: Dn` trailer.
Never squash, rebase, amend pushed commits or force-push.

## Done means

`gofmt`, `go vet` and `go test ./...` are clean, the feature was exercised in the
running app, and the README still describes what the app really does.

## Session logs

`scripts/export-session-logs.sh <claude project log dir>` writes redacted copies of the
Claude Code session logs to `agent-logs/`. Read the output before committing it.
