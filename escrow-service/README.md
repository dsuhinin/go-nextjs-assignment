# escrow-service

Go microservice for milestone escrow: it locks the idea of "funds per milestone"
and releases them as milestones are approved (by the client) and claimed (by the
contractor).

## Build / run

```bash
cd escrow-service
go mod download
go run ./cmd/server        # listens on :4001 (PORT overrides)
```

Environment (read from repo-root `.env.local`):

- `NEXT_PUBLIC_SUPABASE_URL` (required)
- `SUPABASE_SERVICE_ROLE_KEY` (required)
- `PORT` — listen port (default `4001`)
- `APP_ENV` — `production` hides error internals from responses; anything else
  (e.g. `development`) exposes cause + stack (default `production`)
- `LOG_LEVEL` — `debug` | `info` | `warn` | `error` (default `info`)
- `LOG_FORMAT` — `json` | `text` (default `json`)

Config is loaded once into a struct (`internal/config`, via `caarlos0/env`) and
passed to the components that need it.

Apply the SQL in the Supabase SQL editor before running:

1. `supabase/schema.sql` (or `supabase/escrows.sql`) — the `escrows` table
2. `supabase/outbox.sql` — the `outbox` table and the `claim_milestone` function

Tests (no live DB needed — the service layer is mocked):

```bash
go generate ./...          # regenerate the repository mock
go test ./...
```

## Design decisions

### Concurrency: approve vs claim are handled differently

**Approve** has no side effect, so it uses **optimistic concurrency**. The service
reads the escrow, then issues a conditional `PATCH` that only matches if
`milestones_approved` is still the value it read. Two concurrent approvals cannot
both win — the loser matches zero rows and gets a `409 Conflict` to retry. There
is no lock held between the read and the write; the guard lives in the write's
`WHERE`.

Why not `SELECT … FOR UPDATE`? Over the Supabase REST API every request is its own
short transaction, so a row lock is released the instant that request ends. A lock
taken in one HTTP call gives you nothing in the next one. The conditional write is
the durable equivalent.

### Claim: atomic claim + payment intent via a Postgres function

A **claim** moves money, so "record the claim" and "trigger the payout" must not
drift apart. If we did them as two REST calls (two transactions), a crash in
between could claim without ever paying, or pay twice on a retry.

REST cannot span two writes in one transaction — but a **Postgres function runs
its whole body in a single transaction**. So the claim's critical section lives in
`claim_milestone()` (see `supabase/outbox.sql`), called via
`POST /rpc/claim_milestone`:

```
UPDATE escrows SET milestones_claimed = :milestone_no   -- durable claim
INSERT INTO outbox (...)                                -- payment intent
```

Both commit together or not at all. Inside the function `SELECT … FOR UPDATE` is
valid, because there it really is one transaction.

**Guarantee:** the claim and the payment intent are recorded atomically. There is
no lost-payment window. A background worker (not implemented here — see below)
drains the outbox and calls the payment provider, so delivery is **at-least-once**;
the provider call must therefore be **idempotent**.

### Idempotency

**Claim is idempotent** — the client passes the **milestone number** it is claiming
(`milestone_no`), not "claim the next one". This is what makes a retry safe:

- the only claimable number is `milestones_claimed + 1`, and it must be approved;
- if the number is `≤ milestones_claimed` it was already claimed, so the function
  returns `409` (`ES005`) and changes nothing;
- so a retry after a lost response re-sends the **same** number and is recognised as
  already claimed — it cannot claim a second, different milestone.

Because the number comes from the client (not a server-side counter), the retry
lands on the same row; `UNIQUE (escrow_id, milestone_no)` on `outbox` is the final
backstop against two payment intents for one number (`23505` → `409`). Contrast this
with a "claim the next one" design, where a retry would increment the counter again
and pay for a *different* milestone — that is exactly what passing the number avoids.

**Approve is NOT idempotent** — this is a known, accepted gap. A retry after a lost
response would increment `milestones_approved` a second time. I left it out because:

- approve has **no money side effect** — the risk is bounded, not a double payout;
- it is capped: approve stops at `total_milestones` and each write is guarded by a
  compare-and-swap on the previous count plus `status = active`;
- doing it *properly* needs a client-supplied idempotency key and a dedup table —
  more machinery than an idempotent-safe, non-financial operation warrants here.

With more time I'd add an `Idempotency-Key` header, persist processed keys, and
short-circuit repeats — the same mechanism would then cover approve and any future
non-transactional write.

### Structured errors across the layers

Errors are a single structured object (`internal/apperr`) carrying an HTTP status,
a message, an optional wrapped cause, and the stack where it was created. The
handler renders it as JSON `{"error": ...}`; **outside production** it also adds
`cause` and `stack` for debugging. Server-side (5xx) errors are always logged with
the stack, so they are diagnosable from logs alone even in production.

The flow across the boundary:

`claim_milestone()` raises business errors with **custom SQLSTATE codes** (stable,
unlike message text):

| SQLSTATE | Meaning              | HTTP |
|----------|----------------------|------|
| `ES001`  | not found            | 404  |
| `ES002`  | forbidden            | 403  |
| `ES003`  | not claimable next   | 409  |
| `ES004`  | escrow not active    | 400  |
| `ES005`  | already claimed      | 409  |
| `23505`  | dup number (backstop)| 409  |

The repository reads the `code` from the PostgREST error body and maps it to a
typed sentinel (`internal/repository/errors.go`, HTTP-agnostic); the service maps
those sentinels to `*apperr.Error` with the right status. Each layer only knows
about the one below it.

### Testability

The service depends on a `RepositoryProvider` interface, not the concrete
repository, so it is unit-tested with a generated mock (`go.uber.org/mock`) — no
live database. Business logic (validation, error mapping) is covered by table-driven
`_Ok` / `_Error` tests.

Current coverage of the service layer is **~98%** of statements
(`go test ./internal/service/ -cover`).

### Observability & lifecycle

- **Structured logging** (`log/slog`, `internal/logging`) — JSON by default, `text`
  for local dev, level via `LOG_LEVEL`. Every line carries `service`.
- **Request tracing** — the `RequestID` middleware reads `X-Request-Id` (or mints a
  UUID), echoes it back, and stores a logger tagged with `request_id` in the request
  context. Every downstream log (access line, 5xx error, body-close warning) shares
  that id, so one request is greppable end-to-end.
- **Access log** — one line per request with method, path, status, `duration_ms`.
- **Panic recovery** — a panic becomes a logged `500`, not a crashed process.
- **Graceful shutdown** — `SIGINT`/`SIGTERM` triggers `srv.Shutdown` with a
  configurable deadline, so in-flight requests drain instead of being dropped. The
  `http.Server` read/header/write/idle timeouts are configurable too (see config).
- **Health check** — `GET /healthz` returns `{"status":"ok"}` with no dependencies.

Logs are emitted via `logging.FromContext(ctx)`, never `slog.Info` directly, so the
`request_id` is always present inside a request.

## The outbox worker (intentionally not implemented)

The atomic write is the hard guarantee and it is done. The consumer side is
standard and is left as a documented design to keep the focus tight:

- poll `outbox WHERE status = 'pending'` using `FOR UPDATE SKIP LOCKED` so multiple
  worker instances never grab the same row;
- call the payment provider idempotently (key on `outbox.id`);
- on success set `status = 'done'`; on failure bump `attempts` and retry with
  backoff, moving to `status = 'failed'` after a cap for manual reconciliation.

## Tradeoffs / what I'd change with more time

- **No dedicated validation layer.** Request validation currently lives inside the
  service methods, which mixes input-shape checks with business logic and clutters
  the service. I'd extract a validation layer (or use a validator on the request
  DTOs) so the service receives already-valid input and focuses on domain rules.
- **Raw PostgREST filter strings leak column names into the service.** The optimistic
  update passes fragments like `"milestones_approved=eq."+prev` and `"status=eq.active"`
  from the service into the repository. This couples the service to PostgREST's query
  syntax and to exact column names — a schema rename silently breaks it, with no
  compile-time check. I'd move these behind a typed repository API (e.g.
  `UpdateApproved(id, expectedApproved int)`) or derive column names from the model
  (struct tags / generated constants) so they stay in sync and the query dialect
  stays inside the repository.
- **Logic split across Go and SQL.** Claim validation now lives in the function,
  approve in Go. It works but duplicates some rules; with more time I'd pick one
  home (likely move both to SQL functions for consistency, or go pgx end-to-end).
- **No real fund-locking step.** Create sets `active` immediately; there is no
  balance/ledger, so the escrow models milestone *counts* rather than actually held
  funds. A fuller model would add a funding step before the escrow becomes active.
- **Approve is not idempotent** (see Idempotency above) — accepted gap.
- **`/healthz` is liveness-only.** It returns `200` without checking dependencies.
  Nice to have: a readiness check that verifies the Supabase/Postgres connection
  (and any downstream) so orchestrators don't route traffic to an instance that
  can't reach its database — ideally split into `/livez` (process up) and
  `/readyz` (dependencies healthy).
- **Config validation.** `config.Load` only checks that required vars are present;
  it doesn't validate values (e.g. `LOG_LEVEL`/`LOG_FORMAT` against an allowed set,
  positive timeouts, a well-formed `SUPABASE_URL`). Nice to have: validate on load
  and fail fast with a clear message instead of silently falling back.
- **Implement and load-test the outbox worker.**

## Part 2 — Next.js integration (not completed)

I deliberately spent my time on the backend (the Go escrow service — Part 1, the
core evaluation), so I did **not** implement the Next.js stubs. They remain as
shipped:

- `app/api/projects/[projectId]/escrow/route.js` — still returns `501 Not
  Implemented`; the auth guard (`requireAuthAndPermission`) is already wired.
- `components/project-escrow.tsx` — still a `TODO` (types are defined).

What is left to do, and the key things to get right:

- **Proxy (`route.js`)** — keep the existing auth guard, then forward to the Go
  service: `GET /escrow/{id}`, `POST /escrow`, and the approve/claim endpoints.
  It also needs to resolve the escrow id for a project (store it on create, or
  look it up), since the Go service is keyed by escrow id, not project id.
- **Component (`project-escrow.tsx`)** — fetch state, create form, approve button
  (client), claim button (contractor), re-fetch after each action, plus loading
  and error states.

**Important API caveat for whoever finishes this:** the Go request bodies are

- create `POST /escrow`: `{project_id, client_id, contractor_id, total_milestones, amount_per_milestone}`
- approve `POST /escrow/:id/approve-milestone`: `{caller_id}`  (must be the client)
- claim  `POST /escrow/:id/claim-milestone`: `{caller_id, milestone_no}`  (must be the contractor)

The claim endpoint now requires **`milestone_no`** (for idempotency — see above).
The UI must send the next milestone number, i.e. `milestones_claimed + 1`. A claim
without it, or with the wrong number, is rejected.

## How I'd design `cancel_escrow`

`cancel_escrow` would also be a Postgres function, for the same atomicity reason.

**State transitions.** Allow cancel only from `pending` or `active` → `cancelled`.
Reject from `completed` or `cancelled` (`ES003` invalid state). This is checked
under `SELECT … FOR UPDATE` so it can't race with an in-flight approve/claim.

**Ordering, in one transaction:**

1. lock the escrow row (`FOR UPDATE`);
2. validate the caller (client) and current status;
3. set `status = 'cancelled'`;
4. write a **refund intent** to the outbox for the unclaimed remainder
   (`amount_per_milestone * (approved - claimed)` plus any locked-but-unapproved
   funds, depending on the funding model) — the mirror image of a claim's payout;
5. commit.

**Why this order.** Locking first serialises cancel against concurrent
approve/claim, so counts can't move under us. Writing the refund intent in the same
transaction as the status change gives the same guarantee claims have: the escrow is
never marked cancelled without a durable, at-least-once refund task. Already-claimed
milestones are left untouched — that money was legitimately released. The outbox
worker then processes refunds idempotently, exactly as it does payouts.
