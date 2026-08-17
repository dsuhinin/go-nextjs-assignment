const { NextResponse } = require('next/server');
const { createApiSupabaseClient } = require('@/lib/supabase-server');
const { requireAuthAndPermission, handleGuardError } = require('@/lib/server-guards');
const { Permission } = require('@/lib/permissions');
const { logger } = require('@/lib/debug-logger');
const { isValidUUID } = require('@/lib/validation-helpers');

const ESCROW_SERVICE_URL = process.env.GO_ESCROW_SERVICE_URL || 'http://localhost:4001';

/**
 * POST /api/projects/[projectId]/escrow/approve
 *
 * Proxies to the Go escrow service POST /escrow/:id/approve-milestone endpoint.
 * The Go service enforces that the caller is the client.
 *
 * Body: { callerId: string }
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

    const { callerId } = body;
    if (!callerId) {
      return NextResponse.json({ error: 'callerId is required' }, { status: 400 });
    }

    const { data: escrow, error: lookupError } = await supabase
      .from('escrows')
      .select('id')
      .eq('project_id', projectId)
      .maybeSingle();

    if (lookupError) {
      logger.error('Error resolving escrow for project', { projectId }, lookupError);
      return NextResponse.json({ error: 'Failed to resolve escrow' }, { status: 500 });
    }
    if (!escrow) {
      return NextResponse.json({ error: 'Escrow not found' }, { status: 404 });
    }

    const res = await fetch(`${ESCROW_SERVICE_URL}/escrow/${escrow.id}/approve-milestone`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ caller_id: callerId }),
    });

    const data = await res.json();
    if (!res.ok) {
      return NextResponse.json(data, { status: res.status });
    }
    return NextResponse.json(data);
  } catch (error) {
    logger.error('Error in POST /api/projects/[projectId]/escrow/approve', {}, error);
    return handleGuardError(error);
  }
}

exports.POST = POST;
