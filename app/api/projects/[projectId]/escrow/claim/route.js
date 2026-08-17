const { NextResponse } = require('next/server');
const { createApiSupabaseClient } = require('@/lib/supabase-server');
const { requireAuthAndPermission, handleGuardError } = require('@/lib/server-guards');
const { Permission } = require('@/lib/permissions');
const { logger } = require('@/lib/debug-logger');
const { isValidUUID } = require('@/lib/validation-helpers');

const ESCROW_SERVICE_URL = process.env.GO_ESCROW_SERVICE_URL || 'http://localhost:4001';

/**
 * POST /api/projects/[projectId]/escrow/claim
 *
 * Proxies to the Go escrow service POST /escrow/:id/claim-milestone endpoint.
 * The Go service enforces that the caller is the contractor and that
 * milestone_no === milestones_claimed + 1.
 *
 * The frontend only sends { callerId }; we derive the next milestone_no from
 * the current escrow state (milestones_claimed + 1) so the client never has to
 * track it. An explicit milestoneNo in the body overrides the derived value.
 *
 * Body: { callerId: string, milestoneNo?: number }
 */
async function POST(request, { params }) {
  try {
    const { projectId } = await params;

    if (!isValidUUID(projectId)) {
      return NextResponse.json({ error: 'Invalid project ID' }, { status: 400 });
    }

    await requireAuthAndPermission(Permission.MANAGE_PROJECTS, { projectId }, request);

    const supabase = createApiSupabaseClient(request);
    if (!supabase) {
      return NextResponse.json({ error: 'Database connection not available' }, { status: 500 });
    }

    let body;
    try {
      body = await request.json();
    } catch {
      return NextResponse.json({ error: 'Invalid request body' }, { status: 400 });
    }

    const { callerId, milestoneNo } = body;
    if (!callerId) {
      return NextResponse.json({ error: 'callerId is required' }, { status: 400 });
    }

    const { data: escrowRow, error: lookupError } = await supabase
      .from('escrows')
      .select('id')
      .eq('project_id', projectId)
      .maybeSingle();

    if (lookupError) {
      logger.error('Error resolving escrow for project', { projectId }, lookupError);
      return NextResponse.json({ error: 'Failed to resolve escrow' }, { status: 500 });
    }
    if (!escrowRow) {
      return NextResponse.json({ error: 'Escrow not found' }, { status: 404 });
    }

    // Derive the next milestone number from live escrow state unless one is
    // explicitly provided by the caller.
    let nextMilestoneNo = milestoneNo;
    if (nextMilestoneNo == null) {
      const stateRes = await fetch(`${ESCROW_SERVICE_URL}/escrow/${escrowRow.id}`);
      const stateData = await stateRes.json();
      if (!stateRes.ok) {
        return NextResponse.json(stateData, { status: stateRes.status });
      }
      nextMilestoneNo = stateData.milestones_claimed + 1;
    }

    const res = await fetch(`${ESCROW_SERVICE_URL}/escrow/${escrowRow.id}/claim-milestone`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ caller_id: callerId, milestone_no: Number(nextMilestoneNo) }),
    });

    const data = await res.json();
    if (!res.ok) {
      return NextResponse.json(data, { status: res.status });
    }
    return NextResponse.json(data);
  } catch (error) {
    logger.error('Error in POST /api/projects/[projectId]/escrow/claim', {}, error);
    return handleGuardError(error);
  }
}

exports.POST = POST;
