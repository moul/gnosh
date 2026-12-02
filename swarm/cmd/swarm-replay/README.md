# Shared mission replay

Two diskless Linux VMs join the same synthetic Swarm mission. QEMU stops alpha after
it has computed half of the sum of 1 through 100. Bravo initially receives
`lease_active`, takes the next attempt after expiry, and submits a proof. Alpha
resumes with its old cursor and submits a separately inspectable late proof.

The bench optionally runs the native `swarmd` over its Unix socket. Both guests
read the same mission through a narrow relay. The relay creates an external
`input` action and commits the winning proof through the daemon's input API.
The bench's provisional `/replay/v1` endpoints coordinate worker membership,
lease arbitration, progress, result receipts and cursor reads. Those operations
are extensions owned by the bench. The native action advances from revision 1
`pending` to revision 2 `succeeded`. The two backends have independent revision
numbers.

## Replay

The VM run is optional lab glue for a Linux host. The runner needs Go,
rootless Podman, BusyBox, cpio, and the host Linux kernel and e1000 module.
It builds the bundled Containerfile on first run (override the image with
`QEMU_IMAGE`). The two guests run in one network-disabled container and reach
a loopback listener via QEMU.

```sh
# From swarm/
go build -o "$PWD/bin/swarmd" ./cmd/swarmd
SWARMD="$PWD/bin/swarmd" bash cmd/swarm-replay/run-vms.sh
```

Omit `SWARMD` for the self-contained fixture. To verify the recorded run, or
a new one without VMs, use `-check` (it defaults to `testdata/two-vms`):

```sh
(cd cmd/swarm-replay && go run . -check)
(cd cmd/swarm-replay && go run . -check -out /path/to/run)
```

## Verified console behavior

The published recording is in [testdata/two-vms](testdata/two-vms). Both workers
observed all ten revisions. The traces include the guest kernel boot IDs, the
cursor sent with each batch and the two native mission reads from each guest.
Alpha resumed from cursor 5 and read revisions 6 through 9 in one request. The
QEMU stop was confirmed through its process state before and after the
replacement completed. Both workers also redelivered their proofs and received
their original receipt revisions.

| Revision | Console behavior |
| --- | --- |
| 1 to 3 | Show the mission and both workers with distinct machine identities. |
| 4 to 5 | Show attempt 1 held by alpha and progress through 50, with total 1275. |
| 6 to 8 | Explain that alpha's lease expired and show bravo as the holder of attempt 2. |
| 9 | Show the action as succeeded, with proof `bravo-2` and reason `current_unexpired_grant`. |
| 10 | Keep `bravo-2` as canonical and show `alpha-1` in the attempt history, with reason `grant_superseded`. |

Both proofs show 5050. The accepted grant and receipt revision explain the
decision. The canonical decision remains at 9 as the feed advances to 10.
[console.json](testdata/two-vms/console.json) is the checked projection.

## What mem shares

On [gnosh 3cd8e1e](https://github.com/gnosh-ai/gnosh/tree/3cd8e1e8081ad3342a2b3943d9cbe82040aeccb6),
the upstream tests showed two processes sharing the project data and
closing seven todos once each, a second session waiting on a working holder, and
a resumed session seeing an updated fact from another session. The isolated
`TestPeersKilledHolder` passed. Its first run timed out before the child reported
its first hold. These tests use the same local project journal and kernel locks.

```sh
# In the pinned upstream checkout.
GNOSH_PEERS_SWARM=2 GNOSH_PEERS_SWARM_TREE=2x2 GNOSH_PEER_WORK=100ms \
  go test ./internal/gnovm -run '^TestPeersSwarmControl$' -v -count=1
go test ./internal/gnovm -run '^TestPeersKilledHolder$' -v -count=1
go test ./internal/memjoin -run 'TestTurnLockAndThePlanAnotherSessionHolds|TestNextOfAnotherSessionWaitsForTheOneAtWork|TestDigestAgainWhenMemChangedElsewhere' -v -count=1
```

One Gnosh project can supply the mission's todo tree and session-scoped holds
to the mission explorer. Independent guests here use a shared service for
membership, deadlines, attempt identity, replay and accepted or late receipts.
The [Swarm spec](../../../spec/gnosh/swarm.md) describes the chain realm and
the paused bridge to local mem. The headless client in
[`cmd/gnoshctl`](../gnoshctl) was verified on the same upstream revision: it
can reconnect, find a live Gnosh session by ID, and observe a held mem frame.

The VM run uses simulated workers, a synthetic calculation and two guest kernels
on one physical host. It exercises neither model inference nor durable restart
of the provisional coordinator. Its journal records evidence, while native
Swarm owns the accepted input proof. The two writes do not form one crash-atomic
transaction. The isolated API uses synthetic guest names and boot IDs for the
test, with no production authentication or renewal protocol.
