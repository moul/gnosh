# Operating the Swarm autopilot

Each project has its own driver, queue, journal and worker pool under `projects/ID/`. The scheduler runs up to `swarmd -workers N` claims per project and wakes on journal changes. Driver sessions and delayed retries use the reconciliation interval. The root switch in `autopilot.jsonl` governs every pool, including projects created while it is paused.

```sh
export SWARM_SOCKET=/path/to/state/swarm.sock
swarmctl autopilot pause
swarmctl autopilot step
swarmctl autopilot status
swarmctl autopilot resume
swarmctl project create garden -title Garden
swarmctl autopilot drain -project garden
swarmctl -project garden autopilot resume -mission beds
```

Pause and drain stop new claims and allow already claimed sessions to finish. Drain reports its distinct mode and active count. Step arms one dispatch at its scope, even when work is waiting on a prerequisite. Dispatch consumes the permission durably. A pause at another applicable scope still holds. All controls survive daemon restart.

## Goal planning

The planner reads the same goal nodes, edges and derived states as the project graph and the score timeline. Notes can be prerequisites. Use `PUT /v1/p/ID/nodes/GOAL` with `kind: "goal"`, a title, prerequisite node IDs in `depends_on`, and ordered mission outcomes in `requires`. The socket's goal submission endpoint creates the same graph node and can attach requirements to a goal that already has scores. Create prerequisite nodes first. `swarmctl -project garden goal` accepts the same outcomes through `-requires JSON_ARRAY` and prerequisite IDs through `-depends A,B`. `requires` lists mission outcomes in order. A successful existing mission can fulfill a requirement. The deterministic planner creates a planning todo for the next missing mission, then derives a work todo and an optional verification todo from the objective and criterion. It feeds the previous required mission's receipts into the next work prompt. A pending or failed required mission keeps the goal open.

```sh
curl -fsS --unix-socket "$SWARM_SOCKET" -H 'Content-Type: application/json' \
  http://swarm/v1/p/garden/autopilot/goals -d '{
    "id":"plant","title":"Prepare a planting guide",
    "requires":[
      {"mission":"beds","objective":"Draft the guide.","verify":"Check the spacing table."},
      {"mission":"publish","objective":"Prepare the reviewed guide for publication."}
    ]}'
```

A `gate` or `human` action in a mission definition accepts a `prompt` and `depends_on`. Status lists ready checkpoints with their waiting times. Rejection adds a repair todo with the review comment and the previous receipts. The gate returns to the queue after the repair succeeds.

```sh
swarmctl -project garden gate reject beds/review -m 'Include the missing table.'
swarmctl -project garden gate approve beds/review -m 'Table checked.'
swarmctl -project garden human done beds/calendar -m 'Spring date selected.'
```

## Socket contract

Project paths below are relative to `/v1/p/ID`. Unqualified mission and graph paths use `demo`. An unqualified autopilot command with no scope operates the global switch. Global status includes total worker capacity, active claims, waiting decisions and the status of each project.

| Method and path | Request or result |
| --- | --- |
| GET /autopilot/status | Effective mode, reason, worker limit, active count, controls, usage, limits, goals and waiting queue. Optional mission or project query. |
| POST /autopilot/{pause,resume,step,drain} | JSON object with optional mission or project. An empty body addresses the routed project. Returns status. |
| POST /autopilot/goals | Creates a goal with prerequisite edges and ordered mission requirements. Returns the graph node. Repeating the request is idempotent. |
| POST /autopilot/limits | Set policy. Omitted fields take their defaults. |
| POST /gate/{approve,reject}/{mission}/{action...} | JSON object with a required message. |
| POST /human/done/{mission}/{action...} | Optional message carrying the manual output. |
| GET /provenance/{node...} | Causal chain, starting at the requested node. IDs use goal/PROJECT/ID, mission/ID, todo/MISSION/ACTION or attempt/RUN_KEY. |
| GET /journal?after=REV | Ordered graph changes, human decisions, worker claims, receipts, controls and guards. |

The default guard caps a todo at 20 attempts. Each todo's retry policy determines whether it retries. Six failures in the latest eight completed attempts pause that project by default. Configure these thresholds with `max_attempts`, `failure_window` and `failure_percent`.

A driver may include `"usage":{"tokens":240,"cost_micros":800}` on its terminal report. Per-mission and UTC-day limits use the same fields under `per_mission` and `per_day`. Zero disables that particular spending limit. Cost is in millionths of a US dollar. Accounting uses completed receipts, so concurrent work can exceed a limit before its usage is known. A guard records its reason and holds its scope until an operator resumes or steps. An exhausted budget is checked again on admission.

## Store upgrades

Schema v3 moves older autopilot goals into the scored project graph. Mission IDs and journal revisions stay stable. A legacy goal that shares an ID with a mission receives a distinct goal ID, and planner and provenance references follow it. Legacy project labels move into `demo`. If their controls disagree at upgrade, a pause or drain takes precedence over a step or resume. The old daemon-wide switch carries across to the root journal.

## Planner drivers

Pass `swarmd -planner EXEC` to replace the built-in planner. The daemon invokes `EXEC plan` once per planning attempt with JSON on stdin containing `run_key`, `goal`, `requirement` and optional `previous_result`. Return a JSON object with the same `run_key`, a mission-level `why`, and `todos`. Each todo supplies its `id`, `kind`, `prompt`, `why` and optional `depends_on`. The output may also include terminal `usage`. The daemon validates the whole graph before publishing it and binds each cause to the actual planner attempt. Reconciliation may call the driver again with the same key after a restart. Drivers should replay the proposal for that key.
