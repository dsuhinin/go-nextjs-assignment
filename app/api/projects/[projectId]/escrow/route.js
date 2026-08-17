const { NextResponse } = require('next/server');
const { createApiSupabaseClient } = require('@/lib/supabase-server');
const { requireAuthAndPermission, handleGuardError } = require('@/lib/server-guards');
const { Permission } = require('@/lib/permissions');
const { logger } = require('@/lib/debug-logger');
const { isValidUUID } = require('@/lib/validation-helpers');

const ESCROW_SERVICE_URL = process.env.GO_ESCROW_SERVICE_URL || 'http://localhost:4001';

/**
 * Resolve the escrow ID for a project.
 *
 * The Go escrow service is keyed by escrow_id, but the route arrives with a
 * projectId. The escrows table (written by the Go service) stores project_id,
 * so we look the row up in Supabase to bridge the two ids without touching the
 * Go service or the DB schema.
 *
 * @returns {Promise<string|null>} the escrow id, or null if none exists.
 */
async function resolveEscrowId(supabase, projectId) {
  const { data, error } = await supabase
    .from('escrows')
    .select('id')
    .eq('project_id', projectId)
    .maybeSingle();

  if (error) {
    logger.error('Error resolving escrow for project', { projectId }, error);
    throw error;
  }

  return data ? data.id : null;
}

/**
 * GET /api/projects/[projectId]/escrow
 *
 * Proxies to the Go escrow service GET /escrow/:id endpoint.
 * Returns the escrow state as JSON, or 404 if the escrow does not exist.
 */
async function GET(request, { params }) {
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

    const escrowId = await resolveEscrowId(supabase, projectId);
    if (!escrowId) {
      return NextResponse.json({ error: 'Escrow not found' }, { status: 404 });
    }

    const res = await fetch(`${ESCROW_SERVICE_URL}/escrow/${escrowId}`);
    const data = await res.json();
    if (!res.ok) {
      return NextResponse.json(data, { status: res.status });
    }
    return NextResponse.json(data);
  } catch (error) {
    logger.error('Error in GET /api/projects/[projectId]/escrow', {}, error);
    return handleGuardError(error);
  }
}

/**
 * POST /api/projects/[projectId]/escrow
 *
 * Creates a new escrow for the project via the Go escrow service.
 *
 * Body: { totalMilestones: number, amountPerMilestone: number, contractorId: string }
 */
async function POST(request, { params }) {
  try {
    const { projectId } = await params;

    if (!isValidUUID(projectId)) {
      return NextResponse.json({ error: 'Invalid project ID' }, { status: 400 });
    }

    const user = await requireAuthAndPermission(Permission.MANAGE_PROJECTS, { projectId }, request);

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

    const { totalMilestones, amountPerMilestone, contractorId } = body;
    if (!totalMilestones || !amountPerMilestone || !contractorId) {
      return NextResponse.json(
        { error: 'totalMilestones, amountPerMilestone, and contractorId are required' },
        { status: 400 },
      );
    }

    // The authenticated user (the project manager creating the escrow) is the client.
    const clientId = user.id;

    const res = await fetch(`${ESCROW_SERVICE_URL}/escrow`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        project_id: projectId,
        client_id: clientId,
        contractor_id: contractorId,
        total_milestones: Number(totalMilestones),
        amount_per_milestone: Number(amountPerMilestone),
      }),
    });

    const data = await res.json();
    if (!res.ok) {
      return NextResponse.json(data, { status: res.status });
    }
    return NextResponse.json(data, { status: 201 });
  } catch (error) {
    logger.error('Error in POST /api/projects/[projectId]/escrow', {}, error);
    return handleGuardError(error);
  }
}

exports.GET = GET;
exports.POST = POST;
