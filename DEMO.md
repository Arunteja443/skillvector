# Three-minute demo script

Screen recording only. Before recording: start the LLM and `go run .`, open
<http://127.0.0.1:8090>, delete old learners, keep the browser at 100% zoom.

| Time | Screen | Do | Say |
|---|---|---|---|
| 0:00 | Home | Show the page. | "SkillVector, built in Go with only the standard library. My home stack is not Go." |
| 0:10 | Home → Today | Click **Load a demo learner**. | "A senior Python developer who wants to be a Go backend engineer." |
| 0:20 | **Profile** | Scroll the skills table. Add `k8s`, Working, 1 year. Point at Docker "counted as Aware". | "Skill profile: skills, levels, years, role, goal, time per day. Aliases resolve to the official graph. A level held for five months is counted lower." |
| 0:40 | **Gaps** | Show the diagram and the verdict column. Add `Redis`. Try to remove `Linux` (refused). Remove `Microservices`. | "Gap analysis from Proxify's skill graph. Skip, adapt or learn. Python saves 30% of Go. I can add and remove skills; removing a prerequisite is refused." |
| 1:05 | **Path** | Show the strategy cards, then step 1. Open step Linux, tick the criteria, **Mark complete**. | "The path, prerequisites first. Each step has an exercise and completion criteria. Docker was waiting for Linux and is now unlocked." |
| 1:25 | **Today** | Click **Done — log 20 minutes**. Change time per day to 10 and **Replan**. | "Progress: what is done, what is next. Change the pace and the plan is re-timed without losing anything." |
| 1:40 | **Profile → History** | Set goal to *Kotlin + Spring Boot stack*. Open **History**. | "Change the goal: completed steps are kept, and the history says what changed and why." Set the goal back to Go. |
| 1:55 | **Strategist** | Click **Docker before Linux**. Open "What it did". | "The agent reads my real plan through tools. It tried to move Docker first, the planner rejected it, and it explains why." |
| 2:15 | **Strategist** | Click **I already know Git**. Click **Apply** on the proposal. | "Here it proposes a change. It cannot apply it: the planner validated it and I confirm." |
| 2:30 | Demo controls | Set failure simulation to **Provider down**. Ask **Review my plan**. | "Now the LLM call fails. The answer is labelled fallback and comes from the planner, not a fake AI reply." |
| 2:40 | **Path** | Click through Path and Today; complete or start a step. | "Everything else keeps working." |
| 2:48 | Demo controls | Set simulation to **Off**, ask again. Set the clock 4 days ahead, open **Today**. | "It recovers on the next call. And after four missed days: nothing lost, new date, or a catch-up pace." |

If time is short, drop the 1:40 row; the missed-days banner already shows "what
happens if the path changes".
