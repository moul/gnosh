# remote

Runs a project's sessions on worker processes elsewhere: a worker polls the hub,
runs each ensure or inspect it is handed with a driver on its own machine, and
posts the report back. Nothing is pushed to a worker; it only ever dials out.

**Routes.** `Hub.Handler` serves two, both POST and both behind `auth`:

- `POST /poll`: the worker asks for work. The hub holds the request open for
  `Hub.Wait` (8s unless set) and answers with the next `Request` queued for
  that worker, or `204 No Content` when nothing arrived.
- `POST /reply`: the worker posts the `Reply` carrying that `Request`'s ID.

**Auth.** `Client.post` sends `Authorization: Bearer <token>` and
`X-Swarm-Worker: <name>`. `auth` hashes the token with SHA-256 and compares it
with `subtle.ConstantTimeCompare` against the digest stored for that name; an
unknown name spends the same comparison so it is not faster. Failing it is `401`.
Token files (`LoadTokens`) carry `name sha256:<hex>` digests, not tokens.

**One attempt, one worker.** `Call` routes by `job.Worker`, which the scheduler
named with `Idle`: the first worker by name that is live and holds no active
attempt. The request goes on that worker's queue only, and nothing re-pins an
attempt elsewhere, because the worker that ran it holds the session.

**When a worker is gone.** A worker is live while one of its polls is open or it
polled within `Hub.Stale` (45s unless set). An unknown name, or a worker that is
not live, is an error the scheduler retries on its next poll, never a reason to
move the session. A reply for a request whose caller gave up gets `410 Gone`:
ensure is idempotent, so the next poll asks again. The worker keeps polling,
backing off on errors up to 30s.
