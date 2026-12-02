# The next ten Swarm builds

Deliver the first stoppable phone session in step 2. Add bounded autonomy, human decisions and the explanation for each new piece of work in that order. Each numbered item is one worker dispatch with a stopping condition. The numbers give merge order. Use the before images and operator sketches to review each delivery. [Screenshot audit](audit/README.md) · [Product spec](DESIGN.md)

Use the incoming autopilot branch for admission and scheduler hooks, the console rewrite for browser surfaces, and the store worker's projects, goals, notes, graph events, timeline and version fields as they land. Before assigning an item, run its acceptance case against the integrated tree. If it passes, advance. If part already exists, dispatch only the missing adapter, view or test to the owner of that surface. The command names below describe intent. Reuse the merged API's actual routes and identifiers.

| Step | One-worker slice | Depends on |
| --- | --- | --- |
| 1 | Persist the global admission switch | Existing daemon and in-flight autopilot work |
| 2 | Land Now with a working Pause | 1, console shell |
| 3 | Expose one step and a finite start budget | 1–2, engine reservations |
| 4 | Distinguish actionable human work from future gates | Existing input DAG, 2 |
| 5 | Accept and replay a human decision | 4, operator write path from 2 |
| 6 | Admit one evidence-driven follow-up | 1, 3, goal and graph-growth records |
| 7 | Project honest graph relationships and outcomes | Mission bindings and roadmap store |
| 8 | Navigate the five graph levels | 7, existing attempt inspector |
| 9 | Link a timeline change to its cause and proof | 5–7, incoming timeline viewer |
| 10 | Retire duplicate navigation and exercise the phone journey | 2–9 |

### 1. Persist the global admission switch

**Engine owner.** Integrate the existing autopilot policy at the single transition from eligible to reserved/starting. Return effective run mode, in-flight count, mode revision and latest command receipt. Keep inspect/reconcile active while paused. Previously admitted work counts as in flight. Preserve the existing start behavior for stores upgrading from the baseline unless a saved mode says otherwise.

**Acceptance test.** With one held simulator run and two eligible siblings, acknowledge Pause, complete the held run, restart swarmd, and observe its proof and zero new reservations after the pause revision. Replaying the same command returns the same receipt. Resume admits under the configured worker limit.

### 2. Land Now with a working Pause

**Console owner.** Reuse the rewrite's shell. Point the empty hash to Now, show the live admission state, one compact running list and a sticky, globally scoped Pause/Resume button. Keep the existing screens as deep links. Use one narrow operator command adapter with origin and operator authorization checks. Public readers see the same state and read-only access. Reconcile a lost acknowledgement by command ID. Include “Simulator” when the backend identifies the seed.

**Acceptance test.** At 390 × 844 and 1440 × 900 the root shows state, the first running todo and Pause above the fold. Pause from the phone and see its acknowledged revision on the desktop as the existing attempt finishes. Interrupt the connection after submit, reconnect and recover the same receipt. A read-only viewer's write is rejected.

### 3. Expose one step and a finite start budget

**Autopilot integration owner.** Bind the Now controls sheet to the engine's existing step and budget reservation. Use attempt starts as the first budget unit. Display used/limit, remaining, worker slots and the reason a step cannot proceed. Keep scope identical to Pause. An empty queue or pending retry timer can sleep until a qualifying event.

**Acceptance test.** Set remaining starts to one and pause with two eligible branches. Deliver one Step ID twice, including from another tab. Exactly one run key appears, the mode stays paused, and remaining reaches zero. Resume launches nothing until the limit increases. A due retry pays for its new start. Restarts and unsuccessful step requests preserve the count.

### 4. Distinguish actionable human work from future gates

**Read-model owner.** Extend the input projection with its admission reason, unmet prerequisite IDs and immediate blocked dependents. Carry verification/manual kind, instruction, target evidence and owner role when supplied. Legacy input defaults to a manual evidence request. Put ready items in Now above running work. Show future gates in the mission context. This slice is read-only and can use existing input records.

**Acceptance test.** Seed a diamond with a review gate after one branch and a manual action waiting on the other. Before prerequisites complete, the queue is empty and both graph records explain the wait. Complete just the first branch. Only its review enters the queue, names its evidence and dependent, and is visible on the first phone screen.

### 5. Accept and replay a human decision

**Human-input integration owner.** Add one gate sheet to Now. Use the existing input evidence path for positive completion. Add the missing decision receipt for “Request changes” against an evidence revision, so the gate stays held until the revision is reviewed. Use the operator adapter and preserve the actor, outcome and evidence reference. A typed manual result goes through the same receipt flow.

**Acceptance test.** Request changes on a review, submit updated evidence and try the old approval from a second tab. The stale approval fails with the current evidence link. Approve the current revision twice under one ID and see one receipt. Complete a manual action with evidence. Only the two dependent branches become eligible. If paused, neither starts until resumed.

### 6. Admit one evidence-driven follow-up

**Engine adapter owner.** Wire one existing roadmap relaunch rule or equivalent stored goal rule to a durable admission intent. Start with one target mission and one evidence-backed observation that invalidates a hypothesis. Persist the cause, target and admitted work binding. Reuse the goal loop's parking behavior for repeated equivalent evidence. Keep general plan generation outside this slice. Later rules can use the same path.

**Acceptance test.** Finish a mission with a measured gap. Deliver the relevant observation twice, restart between reservation and dispatch, and get one follow-up binding and one charge when its attempt starts. It cites the triggering observation. Equal evidence after the repeat parks the goal. Fresh qualifying evidence wakes it once under the same pause/budget policy. A stale mem read holds admission until a fresh read arrives.

### 7. Project honest graph relationships and outcomes

**Roadmap projection owner.** Read typed programme/roadmap membership, goal contribution, hard prerequisites, mission/todo containment and the existing attempt bindings. Use one identity per entity across scopes. Use the daemon's mission execution status and show goal-criterion evidence separately. Return immediate neighbors and a hidden count for large scopes. Where old records lack a binding or cause, expose the gap.

**Acceptance test.** Project a diamond with one mission contributing to two goals. It keeps both memberships, one mission identity and only its declared hard edges. In the seeded launch, programme roll-up membership creates zero blocking edges. A success at the parent with a failed required child still exposes mission failure. An absent worker binding reads “Unrecorded.” An unmeasured goal stays unevaluated after its todos finish.

### 8. Navigate the five graph levels

**Graph UI owner.** Adapt the current explorer's pan, pinch, search and Fit. Add explicit Open/Up, a readable list alternate and one selected-edge inspector. Route programme → roadmap → mission → todo → specific attempt. Reuse the existing execution and evidence view at the leaf. Reuse the incoming shell for phone detail. Keep scope and camera state on Back.

**Acceptance test.** Follow all five levels using a keyboard and again using touch controls. Open “Why does Review wait?”, follow the prerequisite and the attempt proof, then Back to the exact selected node and zoom. At 1,000 todos the starting view groups siblings and exposes the outstanding gate. Search still reaches a collapsed todo. Refresh an encoded slash ID at attempt 2 and land on that attempt.

### 9. Link a timeline change to its cause and proof

**Timeline UI owner.** Extend the store worker's timeline viewer with a cause link and a “Graph at this revision” link. Consume its event IDs, revisions and change records. Include a human receipt and a spawned task in the first supported set. Page in batches of 25, retain a pinned selection when new data arrives, and show unavailable attribution on older journal rows.

**Acceptance test.** Open a spawned task and reach the triggering failed attempt and output in two selections. Its event shows the added node and edge at that revision. Repeat with a human approval and its affected todo. Copy a permalink, append 30 events, reopen it and see the original state. “Back to live” catches up without duplicates. Playback leaves global run mode unchanged.

### 10. Retire duplicate navigation and exercise the phone journey

**Console owner.** Finish the three-destination navigation. Redirect old hashes to the matching detail, timeline filter or diagnostic, preserving IDs and revisions. Remove the remaining tile wall, mini-map and duplicate trees from primary navigation. Cap Now lists, keep Diagnostics under More and apply the phone row rules to the merged surfaces.

**Acceptance test.** Walk the audit's route matrix, including a session stack, nested todo, log line and revision comparison. At both requested sizes, pause, open a gate, inspect evidence, submit a result, step one, then follow its cause. At 390 px all three destinations and the live Pause control are reachable without horizontal scrolling. Enlarge text, edit a review through an incoming event and verify the draft and keyboard focus survive.
