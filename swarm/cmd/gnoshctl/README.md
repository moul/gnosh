# Gnosh headless control

Baseline: `gnosh-ai/gnosh` main at `3cd8e1e8081ad3342a2b3943d9cbe82040aeccb6`.
The fork branch is at the same commit. The required Gnosh-side diff is empty.

## Run the demo

On Linux with Go (the pinned Gnosh uses Go 1.27), Bash, jq, ripgrep, and coreutils:

```sh
# From the repository root (the Gnosh module):
go build -o swarm/bin/gnosh . && go build -o swarm/bin/scriptmodel ./tools/dev/scriptmodel
cd swarm && go build -o bin/gnoshctl ./cmd/gnoshctl
bash cmd/gnoshctl/demo.sh bin/gnoshctl bin/gnosh bin/scriptmodel
```

The demo uses an isolated project and home with two scripted loopback providers.
It sends two JSONL user messages and checks their correlated results. It drops a
log subscriber, looks up the full session ID by project and name, then starts
a new subscriber. It approves a single synthetic Write by its ticket, verifies
the file and rejects ticket reuse, then stops the session at a second pending
Write and resumes by ID.

## Interfaces used

- `gnoshctl stream` sends JSONL through a foreground print session. `start` and
  `resume` use the detached CLI with stream JSON output. `find` looks up the
  full ID with `gnosh agents --json --all`. `events` selects that session's JSON
  envelopes from `gnosh logs --follow`. Logs can be replayed after reconnect
  and a resumed run starts a fresh log. Use `gnosh session show ID --json` for
  persisted conversation history.
- `pending ID` returns the MCP permission previews. `answer ID TICKET allow|deny`
  submits one explicit choice via the local channel. Its receipt confirms
  submission. The demo checks the effect separately. Gnosh keeps its own rules
  about which tool questions are eligible for this channel.
- `mem show NAME` renders the nested plan and current holder. The SessionStart
  hook's `GNOSH_MEM_STATUS` gives the path of the atomically replaced summary.
  Pair `generation` and `seq` to identify its journal position. The demo checks
  the corresponding entry in `journal.jsonl` while the run waits for permission.

Set `GNOSHCTL_BIN` to select the binary. Run the client from the same project
with the same Gnosh state and local operator account. `GNOSHCTL_DIR` optionally
sets the owner-only directory for the Unix sockets. Use a short path if the
system's Unix socket path limit is reached.
