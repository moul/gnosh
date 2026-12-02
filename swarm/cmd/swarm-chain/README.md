# Two-worker coordination on Gno and a shared daemon

Run from `swarm/` on Linux. Both services use loopback and ephemeral test
keys. A separate artifact directory belongs to each operator. The lease
transition rules live in [`chain/rules`](../../chain/rules) and the realm
entry point in [`chain/realm.gno`](../../chain/realm.gno).

```sh
go test ./chain/... ./cmd/swarm-chain
go build -o bin/swarm-chain ./cmd/swarm-chain
bin/swarm-chain demo -rounds 1
# Copy the evidence directory and obtain its anchor hash from a trusted source.
bin/swarm-chain verify -dir "$evidence_dir" -anchor-sha "$trusted_anchor_sha"
```

The demo prints its evidence directory, trust-anchor digest and replay status.
Use `-rounds 5` for repeated paired observations. It uses Gno v1.5.0 and
resolves the stdlib directory from the module by default. Pass
`-gno-root` to select the same release from a local checkout. Each run
starts a disposable single-validator Gno development network and deploys a
minimal coordination realm by signed transaction.

## Scenario and provisional contract

The slice models two details of the Swarm design: leases based on block
heights and sequential attempt tokens. One mission action is enough to observe takeover and resolve a
disagreement. The shared Go transition source is also compiled as Gno.
The daemon is an HTTP reference simulator with one owner process, an
atomic fsynced local snapshot and a wall-clock lease. It is separate from
`swarmd`; wiring swarmd missions to chain leases is future work. The
published timing run used the built-in synthetic runner.

A reserves, prepares an artifact off chain and is killed before submission.
B observes the active lease, takes over after expiration, prepares its own
artifact and registers its SHA-256. A is restarted with the same identity,
rehashes its saved bytes and submits a late receipt. Both workers read
back the same two fingerprints and accepted epoch. The replay verifies
exact retries, conflicting retries and submissions by the wrong worker.

The input to an optional `-runner /path/to/executable` is one JSON object
with an action fingerprint, ephemeral worker address and attempt number.
Its stdout becomes the local artifact. Use a deterministic adapter and
keep the full artifact outside the chain. The chain carries an action
fingerprint, synthetic account addresses, an epoch and artifact
fingerprints. The authority organizes completion. External side effects
need their own idempotency and authorization.

## Measured on one Linux host, 2026-12-01

One paired run on loopback with two independent processes, Gno at a 200 ms
target block interval, and leases of 10 blocks or 2 seconds. Values are
wall time observed at the worker client and include IPC and service
confirmation. Startup, witness collection and offline verification are
outside these latency measurements.

| Operation | Shared daemon | Gno dev chain |
| --- | ---: | ---: |
| Reserve A | 9.228 ms | 142.561 ms |
| Reclaim B after expiration, request to confirmation | 0.374 ms | 191.667 ms |
| Register canonical fingerprint | 0.281 ms | 196.310 ms |
| Worker cut to B reclaim | 1.999 s | 2.241 s |
| Worker cut to canonical receipt | 1.999 s | 2.438 s |
| A reconnect to late receipt | 107.794 ms | 211.363 ms |

Gno reserved at height 15, denied early takeover at height 16, confirmed
takeover at height 26 and accepted the canonical receipt at height 27.
The verifier checked the transaction Merkle proof against its signed
block and the execution result against the next signed block. It also
checked the lease heights and rehashed both off-chain artifacts. The
root of trust is the validator key in the pinned anchor. The demo uses
one fixed development validator. This sample covers a worker outage on
one host. It cannot characterize production validator latency, quorum
failure, validator rotation, an inter-host partition or chain persistence.
With height-based leases, a chain halt pauses expiration until height
advances. The daemon clock can advance while its service is down. The
daemon restart test separately checks that the snapshot preserves a hold.

## First use with two operators

Use a joint release gate owned by two organizations. An internal release
worker reserves verification of a particular release-candidate digest.
An external operator takes over when the internal worker goes offline.
Before either organization publishes, each independently verifies which
attempt completed, who submitted it and whether the supplied report
matches the accepted digest. A late report remains identifiable. This
helps when both can agree on the chain's validators and rules and neither
wants the other to control the shared record alone. They still need a
private way to exchange the artifact and a policy for judging its contents.
When both already trust the same daemon operator, the measured daemon
carries the same workflow with lower coordination latency.
