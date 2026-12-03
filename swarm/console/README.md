# Gnosh Swarm console

Live is the project landing page. Running cards show the worker, its current tool or latest message, and the last three conversation events. Select a worker or run to open the full conversation, shell and memory. **Esc** or browser Back returns to the previous view and restores its timeline selection and scroll position.

The worker timeline covers the last one, five or fifteen minutes. Scrub to hold the window and see which runs were active at that instant. **Follow now** resumes the clock. Home retains scheduler controls, human checkpoints and goal progress.

This package holds the server and the static assets, embedded with `embed.FS`. The binary is [`cmd/swarm-console`](../cmd/swarm-console).

## Run

From `swarm/`:

```sh
# Synthetic journal (no daemon):
go run ./cmd/swarm-console -step 12s
# One binary: swarmd in-process on DIR, with the built-in simulator driver:
go run ./cmd/swarm-console -listen 127.0.0.1:7341 -data .run/data
# The same, seeded with the "v2.0 launch" demo programme when the store is empty:
go run ./cmd/swarm-console -listen 127.0.0.1:7341 -data .run/data -seed-demo
# An external swarmd:
go run ./cmd/swarm-console -daemon-socket /path/to/state/swarm.sock
# Offline, self-contained demo page:
go run ./cmd/swarm-console -export demo.html
```

Open the printed address. In the demo, select **Accept the manifest validator?** on Home, then follow its cause to the missing tool. In Graph, tap nodes to move between programme, roadmap, mission, todo and attempt. Drag to pan, pinch or use **+** and **−** to zoom, press **0** to fit, **/** to search across levels and **Esc** to go up. The sidebar groups every view and can collapse to icons. On narrow screens the menu button opens the same navigation in a drawer. **Next event** advances the exported journal.

`-seed-demo` with the built-in simulator backfills a week of history and submits the v2.0 launch programme to an empty store. The director plays its checkpoints and follow-up missions. When the initial work settles, it submits a small release verification with two parallel checks and a report. It waits for the previous verification to finish and for the demo project’s effective autopilot mode to be running before submitting another. A restart continues from the stored missions.

An optional `-roadmap FILE.json` supplies an object with a title and an objectives array. Each objective uses id, title, requires (objective IDs) and missions (daemon mission IDs). With no roadmap file, each daemon mission appears as an objective and only the daemon's action dependencies are available.

When `-listen` is a loopback address the server also requires a loopback `Host` header, which guards against DNS rebinding. Listening on another address (for example `:7341` in a container) drops that check; put the console behind an authenticating proxy, since it shows prompts and proofs. `GET /healthz` answers `ok`.

## Viewer and admin access

To enable roles on a daemon-backed console, configure an authenticating reverse proxy and start the console on loopback.

```sh
go run ./cmd/swarm-console -data .run/data -listen 127.0.0.1:7341 \
  -identity-header X-Console-Identity -admins ops,reviewers
```

The console trusts this header because its listener is restricted to loopback. The proxy **MUST strip any client-supplied copy of the identity header and set the header itself** from the authenticated identity. It must send a loopback `Host` header to the console. Restrict direct access to the listener to trusted local processes, since they can also set the header. The console refuses to start with `-identity-header` on a non-loopback listen address.

`-admins` takes a comma-separated list and defaults to `SWARM_CONSOLE_ADMINS`. An explicit flag overrides the environment, including an empty list. Each request needs one header value matching a listed identity exactly, including case, for admin access. All other requests have viewer access. Viewers can open every read view and see a **read-only** badge in the control room. Write requests from viewers return HTTP 403 with a JSON error. `GET /api/whoami` returns the effective role and includes the identity only for a recognized admin.

Admins can pause, resume or step the scheduler and act on items under **Needs a human**. Approving or rejecting a gate requires a comment. Marking a human action done accepts an optional completion note. These actions write through the daemon socket.

With the default empty `-identity-header`, the legacy behavior applies. `SWARM_CONSOLE_CONTROL_STUB=1` enables pause and resume on a daemon-backed console. When roles are enabled, only the admin list grants write access.

## Connected contract

The console reads `GET /v1/missions` through the daemon's Unix socket and serves it to the browser. The projection preserves action paths, dependencies, prompts, session IDs, run keys, revisions and proof text and digest. Pending operator inputs appear as checkpoints when their prerequisites have succeeded. Each new snapshot replaces the previous projection. During a socket outage the browser retains its last view and retries. Reads use the selected project.

The switcher opens each project under `/p/PROJECT/`. Home reads the effective scheduler mode and human queue from `GET /console/v1/p/PROJECT/autopilot/status`. The unscoped status route supplies the daemon-wide queue. A globally paused or draining scheduler holds every project. Scheduler buttons post a JSON object with an `action` to `/console/v1/p/PROJECT/autopilot/control`. Its unscoped counterpart operates on the whole daemon. Checkpoint buttons post a JSON object with a `message` to `gate/approve/MISSION/ACTION`, `gate/reject/MISSION/ACTION` or `human/done/MISSION/ACTION` under the queued item's project.

The timeline uses durable daemon journal revisions or demo event sequence numbers. Select **Follow latest** to release a pinned event. `#/timeline/REV` opens that event directly. Graph links use `#/graph` for the programme, `#/graph/@roadmap` for the roadmap, `#/graph/MISSION` for a mission, `#/graph/MISSION/TODO` for a todo and `#/graph/MISSION/TODO/attempt/N` for an attempt. A slash inside a todo ID is encoded as `%2F`. The demo also records causal observations and plan changes. Live nodes and journal entries show the recorded reason and link to the causal revision. Notes and scored goals use `#/graph/@project/ID`. **Graph replay** opens the project graph as it stood at each step. Share a step with `#/replay/N`. Use **← / k** and **→ / j** to step, **Space** to play or pause, **Home / End** for the endpoints, **+ / −** to change speed, **f** to fit and **?** for shortcuts. Selecting a node shows its most recent event at the current step.

## Inspect a run

Open `/p/PROJECT/#/run/RUN_KEY` from Running now, a todo, the attempts list, the timeline or an attempt's graph panel. Conversation follows the run as the driver reports it. The Memory and Shell tabs have shareable URLs. Use **j** for the next run in the project timeline and **k** for the previous one. The navigation also offers the adjacent runs of the same mission and todo.

The gnosh driver reads the detached session's structured log and saves its capture under `control/MISSION/RUN_KEY/run.json` in the project store. Each run keeps up to 2,048 conversation events or 2 MiB of event JSON, with separate space for the final report and memory. The page marks shortened captures. Seeded and exported demos provide scripted examples. Older attempts use their journal and receipt. Viewers receive the note redaction policy on captured content. Admins can act on the run's project, dependent checkpoints and a todo whose latest attempt failed.

## Read-only views and their routes

Every view is a hash route, so you can link to it (`#/overview`, `#/todo/MISSION/ACTION`, `#/worker/w1`, `#/session/ID`, `#/mem/MISSION/SESSION`, `#/history/MISSION/REV`, `#/log`, `#/doctor`, `#/graph/MISSION`, `#/metrics`). Each view reads a GET route under `/console/v1/p/PROJECT/`, which proxies the daemon's diagnostic route of the same name:

| Console route | Daemon route | What it returns |
|---|---|---|
| `history?mission=&after=&limit=`, `history/state?rev=` | `/v1/journal`, `/v1/journal/state` | the journal, and its replay at a revision |
| `attempts?mission=&action=&session=&worker=&limit=` | `/v1/attempts` | every attempt replayed from the journal: start, end, duration, worker, session, outcome (`running`, `waiting`, `succeeded`, `failed`, `cancelled`, `timed_out`), error, exit code, bounded output, and whether a retry followed and when |
| `live` | `/v1/live` | active runs and runs finished in the last fifteen minutes, their worker, timing, outcome, and a short conversation preview for active runs |
| `runs/RUN_KEY` | `/v1/runs/RUN_KEY` | the attempt, captured conversation and memory, and adjacent run keys |
| `exec/MISSION/ACTION` | `/v1/exec/...` | one todo's execution detail: the action, the retry policy that applies, its attempts, the attempts left and the next retry time |
| `mem`, `mem/MISSION`, `mem/MISSION/stack?session=&rev=` | `/v1/mem...` | the mission's mem tree, and a session's stack of mem frames at a revision with its push and pop events |
| `logs`, `metrics`, `doctor` | `/v1/logs`, `/v1/metrics`, `/v1/doctor` | the log ring, the time series, and the checks grouped by `area` |
| `doctor/history` | (console) | the last 360 doctor runs, one status per check |

**Retry policy.** An action may carry `retry: {max_attempts, backoff_seconds, backoff_factor, timeout_seconds}`. If the field is omitted, the action gets one attempt with no timeout, as before. A failed or timed-out attempt goes back to pending until `now + backoff_seconds * backoff_factor^(n-1)`, and a cancelled one is never retried. **Execution output.** A driver's terminal report may add `output: {text, tool_calls, stdout, stderr}`, `exit_code` and `outcome: "cancelled"`. The store keeps the output bounded (16 KiB per stream, 50 tool calls) in the journal, so attempts survive a restart and scrub with the history.

## Browser verification

Needs Node 20 and Playwright with its Chromium installed. Set `PLAYWRIGHT_MODULE` to an existing Playwright module if needed. From `swarm/` run `make browser-check`, which builds `swarm-console`, `swarmd` and `swarmsim` into `console/.work/`, exports the demo and runs `node browser.cjs`.

The check walks the offline demo, then seeds two concurrent missions in a temporary state directory, verifies the same session IDs and simulator PIDs after restarting swarmd, and checks that each proof appears on the correct mission. It verifies the viewer badge, all six admin actions and the legacy project controls. It also exercises phone layouts, graph gestures, cause links and timeline scrubbing. Desktop and phone screenshots go in `.work/` by default. Set `SWARM_UX_DIR` to choose their destination.
