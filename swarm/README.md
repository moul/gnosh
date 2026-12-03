# Swarm

Swarm runs several Gnosh agents in parallel around one mission. A mission is a
subgraph of work: a DAG of actions, each a Gnosh session or an operator input,
that all share one Gnosh project and therefore one **mem**. Mem stays the
authority for the todo tree, holds and results; Swarm owns scheduling,
cross-action prerequisites, run bindings and result receipts. A **roadmap** is
a graph of graphs: goals and hard prerequisites between missions, where each
mission is its own action graph bound to a project and a root todo.

This directory is a separate Go module, `github.com/gnosh-ai/gnosh/swarm`. It
does not import the Gnosh engine; it drives the `gnosh` binary as a
subprocess.

## Run it locally

```sh
cd swarm
make run          # swarmd + console in one process on http://127.0.0.1:7341
```

`make run` starts `swarm-console -listen 127.0.0.1:7341 -data .run/data`: an
in-process swarmd on `.run/data/swarm.sock` with the built-in deterministic
simulator as driver, plus the web console reading it. Submit a mission over the
socket and watch it in the browser:

```sh
s=.run/data/swarm.sock
curl -fsS --unix-socket $s -X PUT -H 'Content-Type: application/json' http://swarm/v1/missions/branches \
  -d '{"actions":[{"id":"brief","kind":"input"},{"id":"left","kind":"gnosh","depends_on":["brief"],"prompt":"Check the left branch."},{"id":"right","kind":"gnosh","depends_on":["brief"],"prompt":"Check the right branch."}]}'
curl -fsS --unix-socket $s -X PUT -H 'Content-Type: application/json' http://swarm/v1/missions/branches/inputs/brief -d '{"text":"Reviewed"}'
```

`make run-split` runs the same with separate `swarmd` and `swarm-console`
processes. `make test` runs vet and the race tests, `make demo` the daemon
restart and 50-todo scenarios, `make browser-check` the Chromium check of the
console.

To drive real Gnosh sessions, use `cmd/swarm-gnosh` as the driver and point it
at the binaries: `SWARM_GNOSHCTL=/path/to/gnoshctl GNOSHCTL_BIN=/path/to/gnosh`.
Keep the Gnosh HOME, XDG profile and `GNOSHCTL_DIR` stable across restarts and
choose an `-engine-id` unique to that backend and profile.

## Layout and status

| Path | What | Status |
| --- | --- | --- |
| `cmd/swarmd`, `internal/swarm`, `internal/daemon` | Mission daemon: DAG scheduler, durable store, provisional API v1 on a Unix socket, driver contract with crash recovery | Working; acceptance tests cover restart with sessions in flight and a 50-todo mission |
| `cmd/swarmsim`, `internal/sim`, `internal/driver` | Deterministic process-backed driver | Working; used by tests and `make run` |
| `cmd/swarm-gnosh` | Driver that runs Gnosh sessions through `gnoshctl` | Working against Gnosh `3cd8e1e`; the real-Gnosh test is opt-in (`SWARM_TEST_REAL=1`) |
| `cmd/gnoshctl` | Headless Gnosh client: stream, start, find, events, pending/answer permissions, stop, resume, mem | Working; `demo.sh` needs a built `gnosh` and `scriptmodel` |
| `sdk`, `sdk/agentapi`, `sdk/gnoshtools`, `cmd/swarmctl` | Agent SDK and CLI/MCP server: read objective, propose action, record observation, attach evidence, request evaluation | Working; idempotent writes survive daemon restart; Gnosh role test is opt-in |
| `roadmap` | Roadmap v1alpha1 model, JSON Schema, validation and derived views | Working, provisional contract |
| `goalloop`, `cmd/goalloop-replay` | Goal loop proposing one action per turn, with a causal replay | Prototype; in-memory, not wired to swarmd |
| `console`, `cmd/swarm-console` | Read-only web console (roadmap, mission tree, prompt and run, fleet), assets embedded; can host swarmd | Working on daemon snapshots; mem observations and logs await a daemon API |
| `chain`, `cmd/swarm-chain` | Mission leases on a Gno dev chain (realm + shared Go/Gno rules) vs a shared daemon | Experiment; not wired to swarmd |
| `cmd/swarm-replay` | Two-worker failover replay verifier (QEMU lab glue optional) | Experiment; `-check` verifies the recorded run |
| `acceptance` | Black-box swarmd tests | Run with `go test ./acceptance` |

## Daemon API v1 (provisional)

| Request | Successful response |
| --- | --- |
| `GET /v1/health` | 200 with daemon storage health |
| `GET /v1/missions` | 200 with an array of missions ordered by ID |
| `PUT /v1/missions/{id}` | 201 with the mission, or 200 when replaying the same definition |
| `GET /v1/missions/{id}` | 200 with the current mission and actions |
| `PUT /v1/missions/{id}/inputs/{action}` | 200 with the mission after recording input evidence |

Agent routes for the SDK live under the same socket (see [sdk](sdk/README.md)).
The state directory and socket are private to the daemon user (mode 0700 /
0600); treat the socket as a local execution capability.

Each action has a unique ID, kind, optional prerequisites and optional integer
priority. A Gnosh action requires a prompt. Action IDs may contain
slash-separated segments, which the console shows as a tree. A mission accepts
up to 1000 actions; cycles and unknown prerequisites are rejected. Action
states are `pending`, `starting`, `running`, `waiting`, `succeeded`, `failed` and
`blocked`. Success carries `proof.text` and its SHA-256. A failed prerequisite
blocks its dependents.

## Driver contract and recovery

Swarm invokes a local adapter with `ensure` or `inspect`, one JSON object on
stdin: `run_key`, `mission_id`, `action_id`, `project_dir`, `control_dir`,
`prompt` and, once bound, `session_id`. The adapter answers with the run key,
`session_id`, and `running`, `waiting` for input, `succeeded` with `text`, or
`failed` with `error`. A waiting session keeps its worker and is still polled.
Swarm persists the run key before calling the adapter. The Gnosh adapter
records a launch intent first and uses the run key in the session name; after
a lost response it searches the project for that exact name and attaches only
a unique match. There is no retry, cancel or resume API yet, and one terminal
turn per session is expected.
