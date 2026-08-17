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
-- claim_milestone(p_id, p_caller, p_milestone_no)
--
-- The contractor claims a SPECIFIC milestone number. Passing the target number
-- (instead of "claim the next one") is what makes the call idempotent: a retry
-- after a lost response re-sends the same number, so it is recognised as already
-- claimed instead of claiming another milestone. The valid claim is always
-- milestones_claimed + 1, and it must be approved.
--
-- Validates the caller and state, then performs the claim and the outbox insert
-- in one transaction. Business errors are raised with custom SQLSTATE codes so
-- the Go layer can map them to typed errors WITHOUT parsing message text:
--
--   ES001 -> not found          -> 404
--   ES002 -> forbidden          -> 403
--   ES003 -> not claimable next -> 409 (wrong number or not approved yet)
--   ES004 -> escrow not active  -> 400
--   ES005 -> already claimed     -> 409 (idempotent retry)
--   23505 -> unique_violation   -> 409 (outbox backstop for the same number)
--
-- Returns the updated escrow row (PostgREST serialises it as JSON).
-- =============================================================
CREATE OR REPLACE FUNCTION claim_milestone(p_id UUID, p_caller UUID, p_milestone_no INT)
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
    RAISE EXCEPTION 'escrow is not active' USING ERRCODE = 'ES004';
  END IF;

  -- Idempotency: this milestone (or an earlier one) was already claimed. A
  -- retry of a committed claim lands here and changes nothing.
  IF p_milestone_no <= e.milestones_claimed THEN
    RAISE EXCEPTION 'milestone already claimed' USING ERRCODE = 'ES005';
  END IF;

  -- The only claimable milestone is the next one, and it must be approved.
  IF p_milestone_no <> e.milestones_claimed + 1 OR p_milestone_no > e.milestones_approved THEN
    RAISE EXCEPTION 'milestone is not available to claim' USING ERRCODE = 'ES003';
  END IF;

  -- Claim it, and mark the escrow completed only when the LAST milestone is
  -- claimed (fully paid out), not when it was merely approved.
  UPDATE escrows
     SET milestones_claimed = p_milestone_no,
         status = CASE WHEN p_milestone_no = total_milestones
                       THEN 'completed' ELSE status END
   WHERE id = p_id
  RETURNING * INTO e;

  -- Written atomically with the claim. UNIQUE(escrow_id, milestone_no) is a
  -- final backstop against two intents for the same number.
  INSERT INTO outbox (escrow_id, milestone_no, amount_cents)
       VALUES (p_id, p_milestone_no, e.amount_per_milestone);

  RETURN NEXT e;
END;
$$;
