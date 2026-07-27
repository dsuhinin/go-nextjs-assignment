package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/kontrora/escrow-service/internal/model"
	"github.com/kontrora/escrow-service/internal/repository"
)

// Sentinel errors — map to HTTP status codes in the handler layer.
var (
	ErrNotFound     = errors.New("escrow not found")
	ErrForbidden    = errors.New("caller is not authorised for this action")
	ErrInvalidInput = errors.New("invalid input")
	ErrInvalidState = errors.New("invalid state transition")
	ErrConflict     = errors.New("concurrent modification conflict")
)

// Service contains the business logic for escrow operations.
type Service struct {
	repo *repository.Repository
}

// New creates a Service backed by repo.
func New(repo *repository.Repository) *Service {
	return &Service{repo: repo}
}

// CreateEscrow validates the request and creates a new active escrow.
func (s *Service) CreateEscrow(ctx context.Context, req model.CreateEscrowRequest) (*model.Escrow, error) {
	if req.ProjectID == "" || req.ClientID == "" || req.ContractorID == "" {
		return nil, fmt.Errorf("%w: project_id, client_id, and contractor_id are required", ErrInvalidInput)
	}
	if req.TotalMilestones <= 0 {
		return nil, fmt.Errorf("%w: total_milestones must be > 0", ErrInvalidInput)
	}
	if req.AmountPerMilestone <= 0 {
		return nil, fmt.Errorf("%w: amount_per_milestone must be > 0", ErrInvalidInput)
	}

	escrow := &model.Escrow{
		ID:                 uuid.New().String(),
		ProjectID:          req.ProjectID,
		ClientID:           req.ClientID,
		ContractorID:       req.ContractorID,
		TotalMilestones:    req.TotalMilestones,
		MilestonesApproved: 0,
		MilestonesClaimed:  0,
		AmountPerMilestone: req.AmountPerMilestone,
		Status:             model.StatusActive,
		CreatedAt:          time.Now().UTC(),
	}

	return s.repo.Create(ctx, escrow)
}

// GetEscrow returns the escrow with the given ID, or ErrNotFound.
func (s *Service) GetEscrow(ctx context.Context, id string) (*model.Escrow, error) {
	e, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if e == nil {
		return nil, ErrNotFound
	}
	return e, nil
}

// ApproveMilestone increments milestones_approved by 1.
//
// Concurrency: we do not "lock then act" with a standalone SELECT … FOR UPDATE —
// those locks are released when that statement's transaction ends. Claiming the
// increment is a conditional WRITE: PATCH only succeeds if milestones_approved
// is still the value we read. Two concurrent approvers cannot both win.
//
// Stronger alternatives (prefer when using pgx / SQL): a single
// UPDATE … WHERE milestones_approved < total_milestones … RETURNING, or
// SELECT … FOR UPDATE held inside the same transaction as the update.
func (s *Service) ApproveMilestone(ctx context.Context, id, callerID string) (*model.Escrow, error) {
	e, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if e == nil {
		return nil, ErrNotFound
	}
	if e.ClientID != callerID {
		return nil, ErrForbidden
	}
	if e.MilestonesApproved >= e.TotalMilestones {
		return nil, fmt.Errorf("%w: all milestones are already approved", ErrInvalidState)
	}

	prevApproved := e.MilestonesApproved
	e.MilestonesApproved++
	if e.MilestonesApproved == e.TotalMilestones {
		e.Status = model.StatusCompleted
	}

	updated, err := s.repo.UpdateConditional(ctx, e,
		"milestones_approved=eq."+strconv.Itoa(prevApproved),
	)
	if err != nil {
		if errors.Is(err, repository.ErrConflict) {
			return nil, fmt.Errorf("%w: approval lost a race; retry", ErrConflict)
		}
		return nil, err
	}
	return updated, nil
}

// ClaimMilestone increments milestones_claimed by 1.
//
// The ledger update (milestones_claimed += 1) must be a durable claim BEFORE any
// fund-transfer side effect. A SELECT … FOR UPDATE SKIP LOCKED outside a
// transaction does not count as claiming — the lock is gone before the provider
// is called, so two workers can still process the same row.
//
// Writing state first means a crash after the write but before the transfer
// needs retry/reconciliation, not a double-payment window.
func (s *Service) ClaimMilestone(ctx context.Context, id, callerID string) (*model.Escrow, error) {
	e, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if e == nil {
		return nil, ErrNotFound
	}
	if e.ContractorID != callerID {
		return nil, ErrForbidden
	}
	if e.MilestonesClaimed >= e.MilestonesApproved {
		return nil, fmt.Errorf("%w: no approved milestones available to claim", ErrInvalidState)
	}
	if e.MilestonesClaimed >= e.TotalMilestones {
		return nil, fmt.Errorf("%w: all milestones have already been claimed", ErrInvalidState)
	}

	prevClaimed := e.MilestonesClaimed
	e.MilestonesClaimed++

	updated, err := s.repo.UpdateConditional(ctx, e,
		"milestones_claimed=eq."+strconv.Itoa(prevClaimed),
		"milestones_approved=eq."+strconv.Itoa(e.MilestonesApproved),
	)
	if err != nil {
		if errors.Is(err, repository.ErrConflict) {
			return nil, fmt.Errorf("%w: claim lost a race; retry", ErrConflict)
		}
		return nil, err
	}

	// TODO: trigger fund transfer (or enqueue an outbox row in the SAME
	// transaction / as part of the claim write). Do not rely on row locks
	// that were taken outside that write.

	return updated, nil
}
