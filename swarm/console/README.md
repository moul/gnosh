# Gnosh Swarm console

The control room shows scheduler status, running work, human checkpoints, goal completion and recent events. Select a goal, checkpoint or run to open its graph. The timeline links journal transitions to the affected nodes. The exported demo uses its embedded journal.

This package holds the server and the static assets, embedded with `embed.FS`. The binary is [`cmd/swarm-console`](../cmd/swarm-console).

## Run

From `swarm/`:

```sh
# Synthetic journal (no daemon):
go run ./cmd/swarm-console -step 12s
# One binary: swarmd in-process on DIR, with the built-in simulator driver:
go run ./cmd/swarm-console -listen 127.0.0.1:7341 -data .run/data
# The same, seeded with the "Q1 launch" demo roadmap when the store is empty:
go run ./cmd/swarm-console -listen 127.0.0.1:7341 -data .run/data -seed-demo
# An external swarmd:
go run ./cmd/swarm-console -daemon-socket /path/to/state/swarm.sock
# Offline, self-contained demo page:
go run ./cmd/swarm-console -export demo.html
```

Open the printed address. In the demo, select **Accept the manifest validator?** on Home, then follow its cause to the missing tool. In Graph, tap nodes to move between programme, roadmap, mission, todo and attempt. Drag to pan, pinch or use **+** and **−** to zoom, press **0** to fit, **/** to search across levels and **Esc** to go up. **More** opens the fleet and diagnostic views. **Next event** advances the exported journal.

`-seed-demo` (with `-data`) submits four missions through the swarmd API when the store holds none: "Ship the docs site" (ends done), "Harden the release pipeline" (ends done), "Triage the open issues" (one action fails on a rate limit, its retry succeeds) and "Gno realm: on-chain mission leases" (held on an operator input). The built-in simulator paces them over about a minute, with two workers sharing the parallel steps of a mission. A restart with a non-empty store seeds nothing.

An optional `-roadmap FILE.json` supplies an object with a title and an objectives array. Each objective uses id, title, requires (objective IDs) and missions (daemon mission IDs). With no roadmap file, each daemon mission appears as an objective and only the daemon's action dependencies are available.

When `-listen` is a loopback address the server also requires a loopback `Host` header, which guards against DNS rebinding. Listening on another address (for example `:7341` in a container) drops that check; put the console behind an authenticating proxy, since it shows prompts and proofs. `GET /healthz` answers `ok`.

## Connected contract

The console reads `GET /v1/missions` through the daemon's Unix socket and serves it to the browser. The projection preserves action paths, dependencies, prompts, session IDs, run keys, revisions and proof text and digest. Pending operator inputs appear as checkpoints when their prerequisites have succeeded. Each new snapshot replaces the previous projection. During a socket outage the browser retains its last view and retries. Reads use the selected project.

The switcher opens each project under `/p/PROJECT/`. Home reads the effective scheduler mode and human queue from `GET /console/v1/p/PROJECT/autopilot/status`. The unscoped status route supplies the daemon-wide queue. A globally paused or draining scheduler holds every project. By default the button displays **Read-only control**. Setting `SWARM_CONSOLE_CONTROL_STUB=1` on a daemon-backed console enables real pause and resume writes. The project button posts a JSON action to `/console/v1/p/PROJECT/autopilot/control`. Its unscoped counterpart operates on the whole daemon. Human decisions use swarmctl.

The timeline uses durable daemon journal revisions or demo event sequence numbers. Select **Follow latest** to release a pinned event. `#/timeline/REV` opens that event directly. Graph links use `#/graph` for the programme, `#/graph/@roadmap` for the roadmap, `#/graph/MISSION` for a mission, `#/graph/MISSION/TODO` for a todo and `#/graph/MISSION/TODO/attempt/N` for an attempt. A slash inside a todo ID is encoded as `%2F`. The demo also records causal observations and plan changes. Live nodes and journal entries show the recorded reason and link to the causal revision. Notes and scored goals use `#/graph/@project/ID`. **More → Graph replay** opens the project graph as it stood at each step.

## Read-only views and their routes

Every view is a hash route, so you can link to it (`#/overview`, `#/todo/MISSION/ACTION`, `#/worker/w1`, `#/session/ID`, `#/mem/MISSION/SESSION`, `#/history/MISSION/REV`, `#/log`, `#/doctor`, `#/graph/MISSION`, `#/metrics`). Each view reads a GET route under `/console/v1/p/PROJECT/`, which proxies the daemon's diagnostic route of the same name:

| Console route | Daemon route | What it returns |
|---|---|---|
| `history?mission=&after=&limit=`, `history/state?rev=` | `/v1/journal`, `/v1/journal/state` | the journal, and its replay at a revision |
| `attempts?mission=&action=&session=&worker=&limit=` | `/v1/attempts` | every attempt replayed from the journal: start, end, duration, worker, session, outcome (`running`, `succeeded`, `failed`, `cancelled`, `timed_out`), error, exit code, bounded output, and whether a retry followed and when |
| `exec/MISSION/ACTION` | `/v1/exec/...` | one todo's execution detail: the action, the retry policy that applies, its attempts, the attempts left and the next retry time |
| `mem`, `mem/MISSION`, `mem/MISSION/stack?session=&rev=` | `/v1/mem...` | the mission's mem tree, and a session's stack of mem frames at a revision with its push and pop events |
| `logs`, `metrics`, `doctor` | `/v1/logs`, `/v1/metrics`, `/v1/doctor` | the log ring, the time series, and the checks grouped by `area` |
| `doctor/history` | (console) | the last 360 doctor runs, one status per check |

**Retry policy.** An action may carry `retry: {max_attempts, backoff_seconds, backoff_factor, timeout_seconds}`. If the field is omitted, the action gets one attempt with no timeout, as before. A failed or timed-out attempt goes back to pending until `now + backoff_seconds * backoff_factor^(n-1)`, and a cancelled one is never retried. **Execution output.** A driver's terminal report may add `output: {text, tool_calls, stdout, stderr}`, `exit_code` and `outcome: "cancelled"`. The store keeps the output bounded (16 KiB per stream, 50 tool calls) in the journal, so attempts survive a restart and scrub with the history.

## Browser verification

Needs Node 20 and Playwright with its Chromium installed. Set `PLAYWRIGHT_MODULE` to an existing Playwright module if needed. From `swarm/` run `make browser-check`, which builds `swarm-console`, `swarmd` and `swarmsim` into `console/.work/`, exports the demo and runs `node browser.cjs`.

The check walks the offline demo, then seeds two concurrent missions in a temporary state directory, verifies the same session IDs and simulator PIDs after restarting swarmd, and checks that each proof appears on the correct mission. It also verifies that a project pause and resume leave the global mode running, and exercises phone layouts, graph gestures, cause links and timeline scrubbing. Desktop and phone screenshots go in `.work/` by default. Set `SWARM_UX_DIR` to choose their destination.
