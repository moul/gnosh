# swarm-gnosh

`swarm-gnosh` adapts gnoshctl's background sessions to Swarm: Swarm runs it as
`swarm-gnosh ensure` or `swarm-gnosh inspect` with a JSON job on stdin, and it
answers with one JSON report on stdout. `ensure` prepares the mission checkout
and starts (or, when a launch was already recorded, finds) a session named
`swarm-<key>`; `inspect` matches that session by name and working directory and
reports `working` as running, `blocked` as waiting for input, and `failed`/`stopped` as failed
(`stopped` as cancelled, exit code 1), `done` as the terminal turn read from
`gnoshctl events <session id>`.

## Environment variables

| Variable | What it does | Default |
| --- | --- | --- |
| `SWARM_GNOSH_STALL_TIMEOUT` | Stop a working or waiting session and fail the attempt after this long without a change in session state, status text, or log size. Accepts a positive Go duration such as `10m`. | `5m` |
| `SWARM_GNOSHCTL` | `gnoshctl` binary used for `start`, `find` and `events`, run in the mission project directory | `gnoshctl` |
| `GNOSHCTL_BIN` | `gnosh` binary, for `agents --json --all --cwd <project>` in the symlink-resolved project directory and for `--version` in the driver's own directory | `gnosh` |
| `SWARM_GNOSH_VERSION` | engine version stamped on terminal attempts | first line of `gnosh --version`, trimmed to 80 bytes; `gnosh` when that call fails |
| `SWARM_GNOSH_CHECKOUT` | repository cloned into the mission directory | empty — no checkout, the directory stays as it is |
| `SWARM_GNOSH_CHECKOUT_REF` | branch to clone, as `--branch <ref> --single-branch` | empty — neither flag is passed, so git clones what it clones by default |
| `SWARM_GNOSH_GIT_NAME` | `user.name` set in the checkout | `Gnosh Swarm` |
| `SWARM_GNOSH_GIT_EMAIL` | `user.email` set in the checkout | `swarm@invalid` |

## Mission checkout

With `SWARM_GNOSH_CHECKOUT` empty there is no checkout at all. Otherwise it
runs on `ensure` only, and only when the mission directory holds no `.git`: a
directory that already has a checkout is left alone, and one that has files but
no `.git` is an error. The clone is made as `<dir>.checkout` with
`git clone -q --no-tags --depth=50`, then it has its `origin` remote removed,
records its starting commit as `refs/swarm/base`, checks out branch
`mission/<mission>`, and sets `user.name`, `user.email` and
`commit.gpgsign=false`; only then is it renamed over the mission directory, so a
crash never leaves a half clone. The clone has no remote at all: work stays as
local commits until somebody outside the session collects them.

The session is given no git command. After a successful turn the driver commits
everything the session changed as one commit, `swarm: <mission>/<action>`
(`git add -A -- .` with `core.hooksPath=/dev/null` and `--no-verify`) — a no-op
without a checkout or without changes — and appends a summary to the report:
`Checkout: N commit(s) on <branch>, head <sha>`, the `refs/swarm/base..HEAD`
log with its `diff --stat`, and any uncommitted change. git is run with
`GIT_TERMINAL_PROMPT=0` and every other `GIT_*` variable removed.

## Permissions

A background session has nobody to answer a question, so its profile uses
`dontAsk`: anything not allowed is refused, never queued. Allow `Read(./**)`
and `Edit(./**)` to keep it inside the mission checkout; deny both on
`./.git/**` and `./**/.git/**`, where git config and hooks would turn an edit
into code execution. No shell and no git command either: `commit -F` and
`add --pathspec-from-file` read outside the checkout, so the driver commits.

```json
{"permissions": {"defaultMode": "dontAsk",
  "allow": ["Read(./**)", "Edit(./**)"],
  "deny": ["Bash", "Read(./.git/**)", "Read(./**/.git/**)",
           "Edit(./.git/**)", "Edit(./**/.git/**)"]}}
```

## Tokens

Usage comes from the one `result` event of `gnoshctl events <session id>`; a
missing, duplicated, foreign or unparsable event, or one without `is_error`, is
an error. Counted tokens are `input_tokens + output_tokens +
cache_creation_input_tokens`; `cache_read_input_tokens` is left out because a
tool-using session re-serves its whole prefix every turn. Cost is
`total_cost_usd` rounded to millionths of USD; a negative cache read, token or
cost figure means no usage is recorded at all. A successful report's text ends
with the cache reads stated beside the total: `Tokens: N fresh (input I, output
O, cache writes C), R cache reads not counted.`
