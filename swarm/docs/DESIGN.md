# Operating Swarm from a phone

Make **Now** the default screen. In one glance the operator should know whether new work can start, what the agents are building, and which decision is theirs. In one tap they should be able to pause the whole swarm. A second visit, hours later, should explain what changed and let them follow the evidence back to the work that caused it.

Swarm's unit of work is a mission. Several Gnosh sessions can take independent todos from the same project and contribute to one shared mem. A mission binds a project and a root todo. Its action DAG says which work can proceed in parallel. A roadmap connects these mission subgraphs through goals and hard prerequisites. A programme groups roadmaps. One mission can serve several goals. Keep one identity for it wherever it appears. [Swarm model](../README.md) · [Roadmap contract](../roadmap/README.md)

## What breaks on the current console

The measurements below are from the rendered application at branch base `d25990d`, on 2 December 2026. They are CSS pixels from the top of the document at scroll position zero. The deployment had finished its scripted work. The local seed was still building. The two origins served identical embedded HTML. [148 captures with route and viewport index](audit/README.md)

| Operator task | What happened | Consequence |
| --- | --- | --- |
| Open the console on a phone and see who is working | The root opens Roadmap. On the deployed phone capture the Missions heading starts at y=2,632. On Overview, seven metric tiles push Running now to y=890 on both phones. The screen ends at 844. | The operator has to choose a different page and scroll to answer the first question. [Entry](audit/live/phone/roadmap.png) · [Overview during work](audit/local/phone/overview.png) |
| Intervene at a checkpoint | Local Fleet reported three pending decisions. Their heading begins at y=1,495 under active sessions. In the queue, the only action is “View the frame.” The sign-off ID wraps almost one letter per line beside this button. | A waiting person can inspect the frame but cannot submit a decision. A pending input can also have unfinished prerequisites. [First viewport](audit/local/phone/fleet.png) · [Decision cards](audit/local/phone/fleet-decisions.png) |
| Decide whether the release succeeded | The deployed release mission says “Done” while the selected nested mirror upload says “Failed.” The client computes terminal mission state from root frames. The daemon checks every action. | A release operator could sign off on the wrong result. The failed child, its attempt and any later recovery need distinct states. [Contradiction on one screen](audit/live/desktop/mission-failure.png) · [Client aggregation](../console/assets/model.js) · [Daemon aggregation](../internal/swarm/model.go) |
| Zoom out to see the plan | The deployed explorer renders 24 missions and 182 dependency paths. Reapplying its projection to the served objectives gives 91 reciprocal pairs. For example, the gateway and storage migration each appear to require the other. The last aggregate objective that mentions a mission wins ownership. Fit shrinks the first mission label to a 2 px-high bounding box on the phone. | The highlighted critical path has no reliable scheduling meaning. Zoom buttons and pinch already exist. The defect is in the relationships and the level of detail. [Fitted graph](audit/live/phone/graph.png) · [Graph projection and gestures](../console/assets/graphs.js) |
| Find out why a change happened | At deployed journal rev 541, History is 84,392 px tall on phone and 32,419 px on desktop. The phone journal heading starts at y=7,109, after the replayed state. The seeded director writes its reason for spawning the mirror escalation to a diagnostic log. | A reader can replay state and still miss the cause. The in-memory log ring is a poor place for the only explanation. [History entry](audit/live/phone/history.png) · [Journal rows](audit/live/phone/history-journal.png) · [Demo director](../internal/demo/director.go) |
| Decide whether capacity or retries need attention | The deployment has 147 attempts without worker IDs. Workers says no worker has run an attempt. Overview shows 68 retries and zero retried attempts loaded. The metrics series increments retries on a driver error event. | Missing attribution looks like idle capacity. A transient driver error and a newly admitted retry are different events. The local worker actually has evidence. [Deployed workers](audit/live/phone/workers.png) · [Overview](audit/live/desktop/overview.png) · [Local worker](audit/local/desktop/worker.png) · [Metric counter](../internal/swarm/insight.go) |

There are good parts worth keeping. A todo already links its prerequisites, dependents, attempt output and session. The history comparison can show exactly which action changed between two revisions. Slash-separated action IDs survive in deep links. These are the building blocks of the new inspector. [Todo](audit/local/desktop/todo.png) · [Revision comparison](audit/live/desktop/history-diff.png) · [Stack at an attempt revision](audit/local/phone/mem-stack.png)

The problem is most obvious when following one failure. Open the release mission, select `sign/upload-mirror`, then open its execution detail. The attempt contains an error, but its dependents list is empty. The standby mission appears elsewhere on the roadmap. The relationship an operator needs is “this failure prompted that mission.” It is causal, crosses a mission boundary and belongs on both records. [Failed attempt](audit/live/desktop/todo-failure.png) · [Scripted spawn rule](../internal/demo/scenario.go)

## What can be trusted at this revision

| Subject | Available today | Contract for the redesign |
| --- | --- | --- |
| Execution | The daemon admits ready Gnosh actions by priority up to its worker limit. It persists a run key before calling the driver, reconciles existing attempts and supports retry/backoff policies. | Report the daemon's admission decision, actual in-flight attempts and next retry time. Count a second attempt only when it is admitted. [Scheduler](../internal/swarm/scheduler.go) · [Attempt replay](../internal/swarm/exec.go) |
| Mem and goals | Connected Mem derives a tree from action paths and reads session notes. The roadmap package models coherent project reads, success criteria, shared goals, evidence and relaunch intents. The console feed projects a simpler mission snapshot. | Label source and freshness. Gnosh mem owns holds, todo state and results. Swarm owns scheduling, cross-action constraints, run bindings and receipts. Show goal evidence separately from execution progress. Missing or stale mem leaves dependent admission waiting for a fresh read. [Mem projection](../internal/swarm/insight.go) · [Roadmap views](../roadmap/views.go) · [Feed projection](../console/daemon.go) |
| Growth | Agents can propose planning actions, record observations and attach independent evidence. The goal loop that proposes another turn is a prototype. The seeded director uses scripted triggers and delayed approvals. | A proposal earns an execution binding through an explicit, durable admission decision. Show who or what proposed, approved and started it. Label demo actors “Scripted review” and the environment “Simulator.” [Agent mutations](../sdk/agentapi/plan.go) · [Goal loop](../goalloop/README.md) · [Seed triggers](../internal/demo/scenario.go) |
| Time and control | The store journal has a global revision. Mission revisions, project-local mem cursors and the console snapshot cursor each have their own scope. The browser reads GET projections. The local socket already accepts ready input actions with evidence text. | Use the store journal revision for Swarm event permalinks. Carry the project and its opaque cursor when joining mem. Introduce a narrowly authorized browser write path and return the committed receipt before showing success. [Journal](../internal/swarm/journal.go) · [Input handler](../internal/swarm/store.go) · [Connected console](../console/README.md) |

## Ranked changes

The sketches use a fictional release. Counts illustrate interactions. The build order and the team boundary for each slice are in the [dispatch roadmap](ROADMAP.md).

### 1. Put the operator on Now

Above the fold, give the operator a global control, the most urgent actionable item and the current work. This fixes the first-visit failure even when they have only a few seconds. Sort ready gates by the work they unblock, then oldest first. Show an exhausted retry alongside gates if it needs a person. Keep healthy parallel work visible below it. A mission with both a running branch and a failed branch must surface both.

```text
Now       Graph       Timeline                            Diagnostics
All missions · Building          2 running · 4 ready     [Pause swarm]
Budget 6 of 20 starts used                              [Controls]

Needs you (1)                         Running (2)
Review the standby mirror       [>]   Check manifest    Verify samples
Release · holds Publish               Release           Storage
Compare checksums, then approve       attempt 2 · 32s   attempt 1 · 8s

Latest change   Backup upload added after the mirror failed      [Why?]
```

With nothing to review, move current work up. With nothing runnable, put the reason in that space and link to the outstanding input, retry timer, exhausted budget or completed goal. A quiet swarm with all known goals evaluated should show its last result and what will wake it.

**Acceptance.** At both target sizes, with a ready gate and two independent attempts, Pause, the gate title and one running todo are visible without scrolling. From a cold open, a reader can identify which branch is held and which is still moving. At zero work the heading names the actual idle reason.

### 2. Make continuous building controllable

The default policy after the operator enables autopilot is “while work is eligible.” After a receipt, re-evaluate prerequisites and goals, admit ready work within the limit and record why. A measured gap can produce a bounded proposal for a follow-up mission or todo. Deduplicate by cause, target and outstanding intent. Park a goal on repeated equivalent evidence or no progress. Wake it on new relevant evidence, a new eligible todo, a due retry or an accepted human decision. Parking makes indefinite operation feasible without inventing busywork.

```text
All missions · Paused     2 finishing · 4 ready     [Resume] [Step one]
Starts   6 used / 20      Parallel slots  2 / 4     [Edit budget]
Last admission   Verify samples · ready after manifest proof       [Why?]
```

| Operator intent | Observable daemon behavior |
| --- | --- |
| Pause swarm | One tap anywhere in live mode. Acknowledge after the admission gate is durable. Existing reservations, including “starting,” can finish. Keep inspecting them and recording receipts. Show “Paused · 2 finishing.” |
| Step one | While paused, atomically reserve at most one eligible attempt using the normal priority, budget, prerequisites and free-slot rules. Remain paused. If none qualifies, explain why and consume zero. A double tap with the same command ID receives the same receipt. |
| Resume | Re-evaluate the current frontier. Persist the choice over restart. Show waiting for budget, evidence or a person when that prevents admission. A gate answer while paused changes readiness only. |
| Edit budget | First release counts attempt starts, including retries, across the daemon. Display units, scope, limit, used and remaining. Reserve at admission. Lowering a limit below usage leaves remaining at zero. Raising an exhausted limit makes work eligible under the saved run mode. Require explicit selection for an unlimited budget. |

Model the operator setting (enabled or paused) separately from the reason work is moving or waiting. In enabled mode, show “Building” while attempts run, “Waiting for review” with a link to the gate, “Retry at 14:06” with a timer, “Budget used” with the limit, or “Idle · watching for work” when the frontier is empty. A goal with unresolved criteria and no productive proposal reads “Parked” with its wake condition. An evaluated goal links its result. These states let an operator distinguish useful waiting from a stuck planner.

Keep “All missions” beside the control even inside a mission filter. The state belongs to the daemon across browser tabs. On a lost response, show “Checking pause…” and reconcile the same command. On a stale/unreachable connection show the last confirmed state and timestamp. Later writes require fresh authority. Historical pages label the route back to live controls.

**Acceptance.** Race Pause with two ready branches and one running attempt. After the acknowledged revision, subsequent journal entries contain zero fresh admissions until Step or Resume. The in-flight receipt still lands. Restart the daemon, repeat one Step command from two tabs, and observe exactly one new run key and one budget charge. A parked goal receiving the same observation twice launches no extra work.

### 3. Put human work into the mission flow

A verification asks for a judgment on specific evidence. A manual action asks someone to do work and record the result. Both need an owner or role, a reason, a readiness state, affected dependents and a receipt. A generic “pending decision” card hides all five.

```text
Review standby upload                 Release / Publish
Why now     Primary upload failed. Backup checksum is ready.
Evidence    Expected digest ↗     Backup receipt ↗
On approval   Publish becomes eligible. Docs can keep building.
[Approve]   [Request changes]

Switch the release mirror             Assigned to release operator
Instruction    Select standby in release settings and verify it responds.
Receipt        [Reference or result                         ] [Record done]
```

Show only ready items in “Needs you.” An upcoming gate belongs on the graph with its unmet prerequisite. A review names the exact evidence revision. A request for changes records why and keeps dependents held for revised evidence. A manual task requires completion evidence. Reuse the socket's input semantics for a positive receipt. Persist the distinct review outcome for changes requested. An independent reviewer rule, where configured, applies on the server. Keep read-only deployments browsable. Expose commands only to an authorized operator, with same-origin request protection and a server-side readiness check.

**Acceptance.** In a fork/join mission, answering too early or using stale evidence returns the current reason and preserves the hold. A second delivery of an accepted answer returns the original receipt. A conflicting answer is reported. Approval releases only its dependents, a request for changes remains visible, and the unrelated branch progresses. A person can complete either task from Now without visiting Fleet or using a shell.

### 4. Give Graph a truthful zoom hierarchy

Replace the three independent graph renderings with one explorer. Give it two operations. Pan, pinch and +/− change magnification. **Open scope** and **Up** change the entities and edges being drawn. Double tapping a selected group can open its scope. At a level where labels would become illegible, collapse siblings into a named group with counts and a visible open affordance. Fit should always offer a readable list of the same selection.

| Scope | Show at this level | Example selection and next move |
| --- | --- | --- |
| Programme | Roadmap summaries, open gates, active/blocked mission counts. Count shared missions once in the total. | Release programme → Delivery roadmap |
| Roadmap | Goals, criteria, contributing mission subgraphs and recorded hard prerequisites. A mission can appear under two goal filters with the same ID. | Mirrored release → Publish mission |
| Mission | Root todo, its parallel branches, human gates and the join. Keep containment visually separate from scheduling. | Publish → Upload mirror |
| Todo | Immediate prerequisites and dependents, readiness reason, holder, attempts and next eligible time. | Upload mirror → Attempt 2 |
| Attempt | One execution receipt, worker/session if known, timings, stored prompt, bounded output and proof. Link to the cause and any work the result created. | Attempt 2 → checksum evidence → review gate |

```text
Delivery / Publish / Upload mirror                 [Up] [−] [+] [Fit]
 Sign ──requires──> Upload primary ──┐
      └─requires──> Upload mirror  ──┴─> Review checksums → Publish
                    └─attempt 2  ···produced···> Receipt 17
 Selected edge   Review requires mirror proof     Declared in plan ↗
```

In this sketch arrows run prerequisite → dependent. Label the selected edge in a grammatical sentence with both endpoints. Group membership (“part of”), hard prerequisites (“requires”), provenance (“spawned by”, “verified by”) and run bindings (“attempt of”) have distinct labels, strokes and accessible text. Only hard prerequisites participate in admission or a critical path. Treat a shared goal or a slash in a path as insufficient evidence of dependency. Show “Reason unavailable” where old records lack one. Never infer a causal edge from adjacent timestamps.

Use stable typed identities. Encode the full todo path as an ID, and identify an attempt by mission, action and attempt/run binding. A historical link includes the journal revision. Preserve parent selection, camera, filter and keyboard focus on Back. At 1,000 actions render the focused neighborhood with expandable counts and search over the entire scope. Grouping must still reveal any hidden gate or failure.

**Acceptance.** Starting on a phone, navigate all five levels and back using labeled controls without pinching. Select a dependency to read exactly what it blocks and why. A diamond DAG stays a diamond, a shared mission has one identity, and the 24-mission fixture no longer gains reciprocal edges from programme membership. Opening a nested failed todo cannot show an unqualified successful mission.

### 5. Make the timeline answer “why did this work appear?”

Use one durable timeline at global, mission and todo scope. Promote decisions, admissions, failures, retries, human responses and changes to the work graph. Keep heartbeats, polls and raw stdout in Diagnostics or attempt detail. A driver message may give supporting detail. Only a recorded relationship should claim to have caused a change.

```text
14:02  Mirror upload failed                     attempt 1 · receipt ↗
14:03  Standby task added                       +1 todo · +1 dependency
       Because   Mirror upload failed ↗         By   Release planner
       Impact    Publish now awaits a checksum  [Graph at this revision]
14:06  Checksum accepted                        review receipt ↗
       Next      Publish became ready           [Open todo]
```

Carry journal revision, timestamp, actor/source, typed subject, before/after, reason and causal references as available. Pair a graph change with its previous revision and the exact changed nodes/edges. Link child to cause and cause to consequences. The current stack reader replays frame state at a journal revision but reads notes from the run's current `mem.json`. Label those notes “Latest” until a versioned note is available for that revision. [Stack replay](../internal/swarm/exec.go)

Keep legacy rows with partial attribution. Group repetitive attempts under the todo, expand on demand, page older entries and preserve the reader's scroll and focus when new entries arrive. “3 new events” returns to the head. Historical mode pins every historical panel it can reconstruct and labels unavailable fields.

**Acceptance.** From a spawned mission, reach the triggering failure and its recorded output in at most two selections. Copy the event link, reload after more work completes, and see the same scope, revision and graph delta. Replay controls affect only the reader. A skipped or repeated poll resumes from the last durable revision without duplicating a row. A legacy event with missing provenance never becomes a made-up explanation.

### 6. Delete the duplicate destinations

Ten top-level links make the operator choose a data type before asking a question. On the phone only Overview, Roadmap, Missions and Fleet fit fully in the initial nav strip. Keep three primary destinations with stable roles. Now operates, Graph explores dependencies and Timeline explains changes. Diagnostics sits in an overflow menu. The selected mission, todo, attempt, worker or session opens in context and can still be bookmarked.

| Current surface | Destination and cut |
| --- | --- |
| Overview + Fleet | Merge current runs and ready human work into Now. Delete the front-page tile wall, miniature roadmap, duplicate uptime/feed labels and second cursor readout. Put capacity behind the running count. |
| Roadmap + Graph + Missions | Merge into Graph at different scopes. Retire the separate node-card drawing and the all-missions table below it. Keep a searchable mission list as Graph's alternate view. |
| Mission Memory + Mem | Give the mission one todo tree. Put facts, rules, notes, session holds and historical stack behind the selected todo/session. Remove the global session directory above the phone tree. |
| Prompt and run + Results + Observations + Attempts | Give the selected todo an attempt inspector with prompt, output, evidence and relevant observations. Keep mission-level evidence browsable. Collapse empty sections and full digests. |
| History + overview journal + run lifecycle | Route all three into one filtered Timeline, with revision compare on demand. |
| Log + Metrics + Doctor + worker/session indexes | Keep searchable diagnostics under More. Link from a failure directly to the filtered log, attempt or relevant health check. Retain the full charts for investigation. |

**Sketch.** `Now | Graph | Timeline       More → Diagnostics`. Desktop detail opens next to its list. Phone detail opens on its own screen with the scope title and Back. Preserve old hash links, including encoded slashes, session IDs, log lines and revision comparisons, by resolving them to their equivalent detail or diagnostic lens.

**Acceptance.** Every current navigation destination and entity link in the audit matrix resolves after migration. Three primary destinations fit without sideways scrolling. The mission → todo → attempt → evidence path requires no global navigation. Back returns to the same selection. An old link to a missing entity explains what is unavailable.

### 7. Design density around the first phone viewport

The local decision card squeezes “sign-off” into a narrow column. Desktop's full-width data tables also put the most useful phone fields offscreen. Prioritize a readable subject, state, reason and one next action. Use one column on a phone, two short lines per ordinary row, and a full-width button for a human decision.

```text
All missions   Building       [Pause swarm]
2 running · 4 ready           Budget 6/20
─────────────────────────────────────────
Needs you · 1
Review standby checksum              4m
Holds Publish                  [Review]
─────────────────────────────────────────
Running
Verify samples                 32s   ›
Check manifest                 18s   ›
─────────────────────────────────────────
Latest    Mirror retry admitted      ›
─────────────────────────────────────────
     Now           Graph        Timeline
```

Keep Pause reachable in live contexts with a sticky control row. Pad content for safe areas and the bottom navigation. Target 44 × 44 CSS px for controls, 16 px for primary text, at least 14 px for supporting prose. Use a word and an icon alongside status colour. Put IDs in details with Copy. Show the top three attention items and five runs, then a link with the remaining count. Page the timeline in batches of 25. On desktop keep the same priority order, align comparable rows and give the remainder of the width to evidence. Keep one ordinary page scroll. Reserve local gestures for the graph canvas and explicit code viewers.

**Acceptance.** At 390 × 844 and 1440 × 900 the priority items in change 1 fit. With a long title, nested path, on-screen keyboard or enlarged text, controls remain reachable and the document has no horizontal overflow. At 200% zoom labels reflow. Keyboard users can enter and leave the graph, open equivalent list items, submit a review and return to the invoking row. Incoming events preserve a partially entered review.

## Console patterns worth borrowing

- **GitHub Actions** puts review on the waiting job and lets the reviewer choose an outcome with a comment. Borrow the placement and display what that specific decision releases. That addresses Swarm's “View the frame” dead end. [Reviewing deployments](https://docs.github.com/en/actions/how-tos/deploy/configure-and-manage-deployments/review-deployments)
- **Temporal Web UI** exposes execution inputs, outputs, failure and event history together. Borrow the ability to investigate one execution with the surrounding history intact. This is the right home for a Swarm retry or delayed admission. [Temporal UI](https://docs.temporal.io/evaluate/understanding-temporal#temporal-ui)
- **LangSmith** lets the reader select an event or tool call in a trajectory and inspect the exact run in a side panel. Borrow that transition from “what changed” to the prompt, tool result and evidence, while keeping the parent mission visible. [Viewing traces](https://docs.langchain.com/langsmith/view-traces)
- **Argo Workflows** describes parallel branches and joins through explicit task dependencies. Borrow its small diamond as the initial mission example. An operator can predict which work continues while one branch waits for review. [DAG walkthrough](https://argo-workflows.readthedocs.io/en/latest/walk-through/dag/)

The first release is usable when an operator can leave two agents working, pause from a phone, inspect the cause of an added task, provide a human receipt and watch exactly the eligible work resume. The later charts can wait.
