# Gnosh Swarm console

The console opens a roadmap objective, its mission and action tree, the generated prompt and the linked run. The fleet lists active sessions and pending decisions. The fixture records how one observation adds a compatibility check and displaces a plan to rebuild the original fixture. The UI text is in English.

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

Open the address printed by the command. In the demo, select **Re-read the journals**, **Open the mission**, then **Prompt and run**. In the memory tab, open **Regenerate the fixture** and follow **OBS-07** to its cause. Open **Fleet** to see two sessions and the pending validation. **Next event** advances the synthetic journal.

`-seed-demo` (with `-data`) submits four missions through the swarmd API when the store holds none: "Ship the docs site" (ends done), "Harden the release pipeline" (ends done), "Triage the open issues" (one action fails on a rate limit, its retry succeeds) and "Gno realm: on-chain mission leases" (held on an operator input). The built-in simulator paces them over about a minute, with two workers sharing the parallel steps of a mission. A restart with a non-empty store seeds nothing.

An optional `-roadmap FILE.json` supplies an object with a title and an objectives array. Each objective uses id, title, requires (objective IDs) and missions (daemon mission IDs). With no roadmap file, each daemon mission appears as an objective and only the daemon's action dependencies are available.

When `-listen` is a loopback address the server also requires a loopback `Host` header, which guards against DNS rebinding. Listening on another address (for example `:7341` in a container) drops that check; put the console behind an authenticating proxy, since it shows prompts and proofs. `GET /healthz` answers `ok`.

## Connected contract

The console reads `GET /v1/missions` through the daemon's Unix socket and serves it to the browser. The projection preserves action paths, dependencies, prompts, session IDs, run keys, revisions and proof text and digest. Pending input actions appear in the decision list. Each new snapshot replaces the previous projection. During a socket outage the browser retains its last view and retries. The mode is read-only.

The daemon API currently exposes Swarm action snapshots. The synthetic scenario demonstrates mem observations, chronological logs and the reasons for additions and drops. For live missions those fields await an API from the daemon. The console renders the stored prompt, which is the prompt field published by Swarm.

## Read-only views and their routes

Every view is a hash route, so you can link to it (`#/overview`, `#/todo/MISSION/ACTION`, `#/worker/w1`, `#/session/ID`, `#/mem/MISSION/SESSION`, `#/history/MISSION/REV`, `#/log`, `#/doctor`, `#/graph/MISSION`, `#/metrics`). Each view reads a GET route under `/console/v1/`, which proxies the daemon's diagnostic route of the same name:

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

The check walks the offline demo, then seeds two concurrent missions in a temporary state directory, verifies the same session IDs and simulator PIDs after restarting swarmd, and checks that each proof appears on the correct mission. It captures the three offline views under `.work/`.
