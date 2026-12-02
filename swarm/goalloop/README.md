# Swarm goal loop

The loop proposes one action per evaluated turn. A prompt carries either a
human message ID and its original text or the goal ID and the generator
version. Both forms snapshot the mission frame, strategy, last observation,
trigger, fixture revision and expected result.

The replay uses sixteen verification frames from the Gnosh upgrade topology
in the roadmap prototype. A plain reader passes eight fixtures. The v1 reader
passes twelve, then passes the same twelve on a repeat. The v2 reader gains
two v2 entries and loses four v1 entries. The goal parks at ten and returns
to planning on a fresh compatibility-build signal for the same mission.
Wrong-scope and stale signals leave it parked. Wake delivery itself costs no
work. The input fixture set is fixed throughout the replay.

## Verify

Run from `swarm/`.

```sh
go test -race ./goalloop/...
go run ./cmd/goalloop-replay
go run ./cmd/goalloop-replay -json > replay.json
sh goalloop/verify-roadmap.sh
```

The last command uses jq and the in-tree [roadmap](../roadmap) model, running
its actual decoder and projections. It checks the three decisions, resource
receipts, idempotent projection and graph observation-to-evidence links.
`REPLAY.txt` records the readable output.

## Graph and daemon contract

`swarm.goal-loop.v1alpha1` is the provisional companion record. The graph
owns the roadmap, goal and mission IDs. For the release fixture these are
`roadmap-release`, `goal-upgrade` and `mission-engineering`. The bound frame
is `engineering` in the mission's Gnosh project. The loop retains prompt text,
origin, measurement and revision details. The graph adapter may ingest the
completed action, observation and proof from each turn using `roadmap.jq`.
The original colon-separated demo IDs fail this binding check against the
roadmap fixture. The roadmap's strict wire shape takes action and evidence
references and a timestamped observation summary. The full companion record
retains the additional causal links and referenced fixture proof. Each proof
digest covers the compact Go JSON encoding of its ordered check array.
Separate graph evidence IDs let a repeat attach the same digest to two
different observations.

Mem is authoritative for todo lifecycle, holds and results. The simulator
has no live todo or mem cursor. Its roadmap actions omit the todo binding
and project with execution state `unknown`. A live adapter can supply the
opaque mem cursor in `Observation.MemCursor`. The loop's monotonic input
cursor is a separate position in the mission's observation and signal stream.
Revision and wake links record causality and live outside the blocking DAG.

Use `Propose` to obtain a stable action ID before execution. The caller
serializes operations for one goal, persists a pending proposal before
dispatch, reconciles the action ID with the executor on retries, then passes
the matching receipt to `Record`. Identical receipt redelivery returns the
recorded turn. After an accepted wake, the next proposal records that signal
and its cursor. `Step` combines these calls for the simulator.

This prototype keeps scheduler state in memory and injects its executor.
Daemon persistence, live Gnosh metric collection and the encoding of an
evaluation receipt from a terminal Gnosh run belong to the integration layer.
The demo reports logical worker runs, fixture checks and model calls.
