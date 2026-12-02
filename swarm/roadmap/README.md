# Swarm roadmap v1alpha1

The Go package and [JSON Schema](schema.json) define the provisional contract for the daemon, console and tools.

| Authority | Data |
| --- | --- |
| Roadmap | Stable goal, mission and action IDs, success criteria, project and todo bindings, hard prerequisites, hypotheses, observations, evidence references and accepted relaunch intents. |
| Gnosh mem | Todo tree, durable root and action states, holds, waits, results, and project-local journal cursor. The adapter supplies a read-only projection of these facts. |
| Derived views | Per-goal progress, hypothesis invalidation, mission blockers and candidate relaunches. Recompute from the roadmap and mem read. A count of completed actions does not establish that a goal criterion holds. |

A mission binds one project and a root todo. Actions can share several goals and bind distinct descendant todo paths. A blocker points from prerequisite to dependent. Only blocking edges must form a DAG. Only a fresh `done` root satisfies a prerequisite.

The daemon supplies one coherent read per project. Cursors are opaque and local to that project. An adapter can encode Gnosh's generation and journal sequence together and must mark a read `stale: true` when known behind the required cursor or from a superseded generation. Omit an unavailable project. Stale and missing reads yield `unknown` for the project’s todos and fail closed for admission. The model cannot detect lag from opaque cursors alone. Recheck prerequisites and target freshness immediately before dispatch. Reads across projects are independent.

An observation can invalidate one or more hypotheses and link to evidence. The evidence URI identifies an artifact and its digest identifies its exact bytes. Invalidation yields at most one relaunch intent per roadmap, observation and target mission. An intent becomes ready when the target root is done and its prerequisites are satisfied. `AcceptRelaunch` records the decision idempotently. The daemon owns atomic receipt and enqueue persistence, keyed dispatch and live mem writes. Tools submit observations and evidence under stable IDs. The daemon should treat identical redelivery as a replay and conflicting content under the same ID as a conflict. The console renders `Project` output and joins by ID. Go validation also checks graph topology and cross-references.

## Release example

The example adapts the prototype relationship between `launch/announce` and `engineering/nested/verify` to separate projects. `action-verify-fixture` appears under both product goals. The technical view shows engineering as a prerequisite to launch. Operations shows `obs-v1-loss` and its linked artifact. The observation invalidates `hyp-v1-readable` and requests another engineering run. When Gnosh reopens engineering's root, launch becomes blocked again.

[Roadmap](examples/release/roadmap.json) · [Simulated mem read](examples/release/mem.json) · [Three serialized views](examples/release/views.json) · [Evidence](examples/release/upgrade-check.txt)

From this directory, run `go test -race ./...` and `go run ./examples/release`. The fixture uses simulated reads. A live adapter needs a coherent read for the requested todos. The compact Gnosh status summary can supply a cursor but does not guarantee coverage of every bound todo.
