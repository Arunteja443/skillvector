# Three-minute demo script

Screen recording only. Before recording: start the LLM and `go run .`, open
<http://127.0.0.1:8090>, delete old learners, keep the browser at 100% zoom.

| Time | Screen | Do | Say |
|---|---|---|---|
| 0:00 | Home | Show the page; drag the sky once. | "SkillVector, built in Go with only the standard library. My home stack is not Go." |
| 0:10 | Home → Today | Click **Load a demo learner**. The camera flies to her next star. Point at the green constellation, the route and the pulsing Golang. | "A senior Python developer who wants to be a Go backend engineer. Every star is a skill in Proxify's graph: green is what she already has, the dashed line is her path." |
| 0:12 | Home → Start (optional, replaces 0:10) | Type a name, **Start a profile**, click **Show me an example** (stars light up as it types), then **That's me**, hover the goal cards (the sky draws each road), then **Chart this course** on Go Backend Engineer. | "Or start from nothing: I describe myself in a sentence, the stars light up as I type, and goals are ranked by how far I already am." |
| 0:20 | **Profile** | Scroll the skills table. Add `k8s`, Working, 1 year. Point at Docker "counted as Aware". | "Skill profile: skills, levels, years, role, goal, time per day. Aliases resolve to the official graph. A level held for five months is counted lower." |
| 0:40 | **Gaps** | Show the diagram and the verdict column. Add `Redis`. Try to remove `Linux` (refused). Remove `Microservices`. | "Gap analysis from Proxify's skill graph. Skip, adapt or learn. Python saves 30% of Go. I can add and remove skills; removing a prerequisite is refused." |
| 1:05 | **Path** | The camera pulls back to the whole route. Hover two steps (it flies to each star). Show the strategy cards, then step 1 with its exercise and criteria. Point at "Waits for: Linux" on Docker. | "The path, prerequisites first. Each step has an exercise and completion criteria. Docker waits for Linux." |
| 1:20 | **Strategist** | Click **Docker before Linux**. Watch the stars it inspected pulse in turn; open "What it did". | "The agent reads my real plan through tools. It tried to move Docker first, the planner rejected it, and it explains why." |
| 1:40 | **Strategist** | Click **I already know Git**. Click **Apply** on the proposal. | "Here it proposes a change. It cannot apply it: the planner validated it and I confirm." |
| 1:55 | **Path → Today** | Open step Linux, tick the criteria, **Mark complete** (its star flares, Docker unlocks). On Today click **Done — log 20 minutes** (the rhythm strip fills, the message names the next milestone), set time per day to 10, **Replan**. | "Progress: what is done, what is next, and how close the next milestone is. Change the pace and the plan is re-timed without losing anything." |
| 2:15 | **Profile → History** | Set goal to *Kotlin + Spring Boot stack*. Open **History**. Set the goal back to Go. | "Change the goal: completed steps are kept, and the history says what changed and why." |
| 2:30 | Demo controls (bottom right) | Set failure simulation to **Provider down**. Ask **Review my plan**. | "Now the LLM call fails. The answer is labelled fallback and comes from the planner, not a fake AI reply." |
| 2:40 | **Path** | Click through Path and Today; complete or start a step. | "Everything else keeps working." |
| 2:48 | Demo controls | Set simulation to **Off**, ask again. Set the clock 4 days ahead, open **Today**. | "It recovers on the next call. And after four missed days: nothing lost, new date, or a catch-up pace." |

If time is short, drop the 2:15 row; the missed-days banner already shows "what
happens if the path changes".

The sky sits behind every page and the navigation is the icon dock on the left. On Today, clicking any star shows what adding that skill would cost; use it if a scene runs short.

The Docker-before-Linux scene must come before Linux is completed: once Linux is done there is no prerequisite left to violate.
