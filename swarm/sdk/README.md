# Swarm agent SDK

This module uses the goal, action, observation and evidence types from the
roadmap model. The daemon accepts optional `goals` when creating a mission.
Each goal has an `id`, `title`, `criterion`, `metric` and integer `target`.
The planning ledger has a revision independent of the scheduler's execution
revision. Planning records and delivery receipts persist in the mission file.
Existing missions can continue to run and may omit goals.

The SDK exposes `ReadObjective`, `ProposeAction`, `RecordObservation`,
`AttachEvidence` and `RequestEvaluation`. Build `swarmctl` from `swarm/`
with `go build ./cmd/swarmctl`. A read over the local Unix socket looks like:

```sh
./swarmctl -socket /path/to/state/swarm.sock -mission reference \
  -actor observer read-objective '{"objective_id":"release-readiness"}'
```

Pass a single JSON object as the final argument or on stdin. The `mcp` command
serves the same operations on stdio. Configure a separate MCP process per role,
with the actor and mission selected in the launcher:

```json
{"mcpServers":{"swarm":{"command":"/absolute/path/swarmctl","args":["-socket","/path/to/state/swarm.sock","-mission","reference","-actor","observer","mcp"]}}}
```

Gnosh exposes these tools under `mcp__swarm__`. Use an explicit allowlist for
the role. Socket filesystem permissions control access. The actor is supplied
by the launcher and has no separate authentication. The verifier supplies the
artifact URI, digest and independent measurement. The daemon compares structured
measurements and persists a follow-up action for gaps or disagreements. Follow-up
actions are planning proposals. The scheduling and Gnosh mem state can be
inspected separately.

Every write requires a stable `request_id`. Retry the same actor, operation,
input and optional `if_revision` after a lost response. The original receipt
survives a restart. Reusing the key for a different payload yields HTTP 409.
A fresh command with an outdated planning revision yields HTTP 412. A writer
can omit the revision for an unconditional append.

## Verify

From `swarm/`, with Go 1.25 or later and the pinned Gnosh executable:

```sh
out=$(mktemp -d)
go build -o "$out/" ./cmd/swarmd ./cmd/swarmsim
cd sdk
GNOSH_BIN=/absolute/path/gnosh-upstream \
GNOSHCTL=/absolute/path/gnoshctl \
SWARMD_BIN="$out/swarmd" SWARM_DRIVER="$out/swarmsim" \
go test -race -v -count=1 ./...
```

The two role sessions use the Gnosh binary at `3cd8e1e8` and an isolated,
scripted local model. `GNOSHCTL` selects the separate headless client and is
optional. The reference fixture contains 50 todo rows, with 49 complete.
The observer submits the sampled count. The verifier re-counts the artifact,
attaches its SHA-256 and asks Swarm to revise the plan. The test checks the
follow-up action. The socket replay test restarts the daemon before resending.
Without the socket binaries, the tests can use the same routes in memory.
