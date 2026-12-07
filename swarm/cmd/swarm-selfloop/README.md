# swarm-selfloop

The swarm's self-improvement loop. It works on one project store (default
`dogfood`) and one integration worktree of the gnosh repository, and talks to
any OpenAI-compatible chat endpoint.

Each round:

1. **Round.** A `loop.round` event, carrying the proposer's tokens.
2. **Proposer.** One chat call reads the charter, the last 3 owner prompts,
   the signals (rejected missions with their reasons, the last gate result,
   the red checks of the store's doctor run in-process, and the last 8
   failed or blocked scheduler attempts with their reasons), the open
   missions and the integrated ones with their diffstats (which it must not
   repeat), and answers with at most `-per-round` missions
   `{id, title, cause, why, file, goal}`. Each becomes a `loop.proposed` event
   whose `caused_by` is the signal it cites and whose `why` is its reason. A
   proposal the store refuses as a duplicate (HTTP 409 on the daemon) is
   logged and skipped.
3. **Run.** One chat call turns the mission into one search and replace edit
   of a file under `swarm/` in the worktree. The search text must match
   exactly once, else the mission is rejected. `loop.run` records its tokens.
4. **Gate.** `go vet ./...` and `go test -count=1 ./...` in `<worktree>/swarm`.
   `loop.gate` records whether it passed.
5. **Review.** One chat call reads the diff and answers accept or reject, with
   a reason. `loop.review` records its tokens.
6. **Integration.** An accepted edit whose gate passed is committed on branch
   `integration` as `selfloop: <title>`, and `loop.integrated` records the
   commit and its diffstat. Anything else is reverted in the worktree only,
   and `loop.rejected` records the reason.

With `-chromium`, the console is exported from the worktree and screenshot
before and after each round that integrated something (`loop.screenshots`).
Capture is best effort: a failure is logged and the round goes on.

The tool opens the store directly and takes its lock, so stop the daemon or
console serving that state directory first, or run on a copy. Afterwards,
`swarm-console -data <dir>` shows the run in the Evolution view.

## Usage

```
swarm-selfloop -data <state dir> -repo <gnosh checkout> -worktree <integration worktree> \
  -llm <base URL ending in /v1> -rounds 3 -per-round 2 \
  -prompt "Make the empty states of the console explain what to do next."
```

| Flag | Default | Meaning |
| --- | --- | --- |
| `-data` | | state directory holding the project store |
| `-project` | `dogfood` | project id, created if absent |
| `-engine-id` | the store's, else `sim-v1` | engine id the store was created with |
| `-repo` | | the gnosh repository to improve |
| `-worktree` | | integration worktree, added with `git worktree add -B integration` from the repo HEAD if absent; must be clean |
| `-llm` | `SWARM_LLM_BASE` | OpenAI-compatible base URL; there is no built-in default |
| `-model` | `qwen3.8-flash-next` | model id |
| `-rounds` | 1 | rounds to run |
| `-per-round` | 2 | most missions per round |
| `-chromium` | empty | headless chromium for screenshots; empty disables them |
| `-prompt` | empty | recorded as an owner prompt (author `selfloop`) before round 1 |

`SWARM_LLM_KEY`, if set, is sent as a bearer token. When the project has no
charter, a short default one about the console and the swarm's reliability is
recorded first.
