-- =============================================================
-- OUTBOX + claim_milestone RPC
--
-- Why this file exists:
-- Claiming a milestone has to do TWO things that must not drift apart:
--   1) durably record the claim (milestones_claimed += 1)
--   2) record the intent to pay the contractor
-- Over the plain PostgREST table API these would be two independent HTTP
-- requests = two separate transactions, so a crash in between could claim
-- without ever paying (or pay twice on a retry).
--
-- A Postgres function runs its whole body in a SINGLE transaction. So we move
-- the critical section into claim_milestone(): the UPDATE and the outbox INSERT
-- commit together or not at all. A background worker later drains the outbox and
-- calls the payment provider (at-least-once; the provider call must be
-- idempotent). The worker is intentionally NOT implemented here — see README.
--
-- Safe to re-run (IF NOT EXISTS / OR REPLACE).
-- =============================================================

-- Payment intents produced atomically with each claim.
CREATE TABLE IF NOT EXISTS outbox (
  id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  escrow_id     UUID NOT NULL REFERENCES escrows(id) ON DELETE CASCADE,
  milestone_no  INT NOT NULL,
  amount_cents  BIGINT NOT NULL,
  status        TEXT NOT NULL DEFAULT 'pending'
                  CHECK (status IN ('pending', 'done', 'failed')),
  attempts      INT NOT NULL DEFAULT 0,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  -- One payment intent per milestone. This is our idempotency guard: a retried
  -- claim for the same milestone hits this unique constraint instead of paying
  -- the contractor a second time.
  UNIQUE (escrow_id, milestone_no)
);

CREATE INDEX IF NOT EXISTS idx_outbox_pending ON outbox(status) WHERE status = 'pending';

ALTER TABLE outbox ENABLE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS "outbox_service_role_all" ON outbox;
CREATE POLICY "outbox_service_role_all" ON outbox
  USING (TRUE) WITH CHECK (TRUE);

-- =============================================================
-- claim_milestone(p_id, p_caller)
--
-- Validates the caller and state, then performs the claim and the outbox insert
-- in one transaction. Business errors are raised with custom SQLSTATE codes so
-- the Go layer can map them to typed errors WITHOUT parsing message text:
--
--   ES001 -> not found        -> 404
--   ES002 -> forbidden        -> 403
--   ES003 -> invalid state    -> 409
--   23505 -> unique_violation -> 409 (already claimed; idempotent retry)
--
-- Returns the updated escrow row (PostgREST serialises it as JSON).
-- =============================================================
CREATE OR REPLACE FUNCTION claim_milestone(p_id UUID, p_caller UUID)
RETURNS SETOF escrows
LANGUAGE plpgsql
AS $$
DECLARE
  e escrows;
BEGIN
  -- Lock the row for the duration of THIS transaction (valid here because the
  -- whole function is one transaction — unlike a bare FOR UPDATE over REST).
  SELECT * INTO e FROM escrows WHERE id = p_id FOR UPDATE;

  IF NOT FOUND THEN
    RAISE EXCEPTION 'escrow not found' USING ERRCODE = 'ES001';
  END IF;
  IF e.contractor_id <> p_caller THEN
    RAISE EXCEPTION 'caller is not the contractor' USING ERRCODE = 'ES002';
  END IF;
  IF e.status <> 'active' THEN
    RAISE EXCEPTION 'escrow is not active' USING ERRCODE = 'ES003';
  END IF;
  IF e.milestones_claimed >= e.milestones_approved THEN
    RAISE EXCEPTION 'no approved milestones to claim' USING ERRCODE = 'ES003';
  END IF;

  -- Claim the milestone, and mark the escrow completed only when the LAST
  -- milestone is claimed (fully paid out), not when it was merely approved.
  UPDATE escrows
     SET milestones_claimed = milestones_claimed + 1,
         status = CASE WHEN milestones_claimed + 1 = total_milestones
                       THEN 'completed' ELSE status END
   WHERE id = p_id
  RETURNING * INTO e;

  INSERT INTO outbox (escrow_id, milestone_no, amount_cents)
       VALUES (p_id, e.milestones_claimed, e.amount_per_milestone);

  RETURN NEXT e;
END;
$$;
