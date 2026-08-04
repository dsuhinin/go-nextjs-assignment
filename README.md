# Kontrora — Senior Backend Assignment (Next.js + Go)

Kontrora is a PSA platform (projects, tasks, time tracking, clients). You'll add a Go microservice for milestone escrow — locking funds and releasing them per approved milestone — and wire it into the existing Next.js app.

We evaluate decision quality, not line count. Scoped for **2–3 hours**; submit what you have and note unfinished work. **Part 1 is the core evaluation.** Part 2 stubs are already in the repo — finish them after the service works.    

## Setup

**Requires:** Node.js 20.9+, Go 1.22+, a free [Supabase](https://supabase.com) project.
   
```bash     
npm install
cp .env.local.template .env.local
# Set NEXT_PUBLIC_SUPABASE_URL, NEXT_PUBLIC_SUPABASE_PUBLISHABLE_DEFAULT_KEY,
# SUPABASE_SERVICE_ROLE_KEY (Supabase → Settings → API)

# Supabase SQL Editor, in order:
#   a) supabase/schema.sql       (includes escrows)
#   b) supabase/seed-roles.sql   (fixed role UUIDs for demo users)
# Incremental only (older schema without escrows): supabase/escrows.sql

npm run seed:users          # all passwords: Test1234!
npm run dev                 # :3000 — sign in via role buttons on /login

cd escrow-service && go mod download && go run ./cmd/server   # :4001
```

## Part 1 — Go escrow service (`escrow-service/`)

REST microservice over Supabase/Postgres. Schema: `supabase/schema.sql` (or `supabase/escrows.sql`).

**Model — `Escrow`**

| Field | Type |
|---|---|
| `id` | `uuid` |
| `project_id` | `uuid` |
| `client_id` | `uuid` |
| `contractor_id` | `uuid` |
| `total_milestones` | `int` |
| `milestones_approved` | `int` |
| `milestones_claimed` | `int` |
| `amount_per_milestone` | `int64` (cents) |
| `status` | `pending` \| `active` \| `completed` \| `cancelled` |
| `created_at` | `timestamp` |

**Endpoints**

- `POST /escrow` — create
- `POST /escrow/:id/approve-milestone` — client approves next milestone
- `POST /escrow/:id/claim-milestone` — contractor claims next approved milestone
- `GET /escrow/:id` — state or `404`

**Constraints**

- Concurrent `approve` / `claim` must not corrupt counts. Defend your concurrency strategy and its failure modes.
  - `SELECT … FOR UPDATE` / `SKIP LOCKED` only holds for that transaction. Claiming work must be a **durable write** (or the lock held for the full critical section). A lock-only select outside a transaction does **not** make multi-instance draining safe.
- Fund-transfer side effects can fail independently of the DB commit — design for that and state your guarantees (e.g. outbox in the same transaction as the claim).
- Production-observable: requests traceable; errors diagnosable from logs alone.
- Graceful shutdown — no dropped in-flight requests.
- Service layer testable without a live database.
- Structured errors with appropriate HTTP status codes.

Persistence via Supabase REST, Postgres RPC, or direct SQL (e.g. pgx) is fine — defend the tradeoff.

## Part 2 — Next.js integration (stubs provided)

Complete existing stubs; do not rebuild the app.

- **`app/api/projects/[projectId]/escrow/route.js`** — `GET` / `POST` proxy to Go; keep the auth guard
- **`components/project-escrow.tsx`** — escrow state; create form; approve (client); claim (contractor); re-fetch after actions

## Evaluation

- Concurrency strategy: guarantees, breakage points, rationale
- Fund-transfer failure handling and the guarantees you claim
- Observability under production conditions
- Code structure and why
- Test quality and coverage
- Tradeoffs you can articulate

## Submission

Do not open a PR here. Share your fork URL.

Include `escrow-service/README.md` covering:

- Build / run
- Tradeoffs and what you'd change with more time
- How you'd design `cancel_escrow` — state transitions, ordering, and why
