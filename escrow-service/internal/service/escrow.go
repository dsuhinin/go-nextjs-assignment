package service

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/kontrora/escrow-service/internal/apperr"
	"github.com/kontrora/escrow-service/internal/model"
	"github.com/kontrora/escrow-service/internal/repository"
)

// RepositoryProvider abstracts persistence so the service can be tested with a mock.
//
//go:generate mockgen -source=escrow.go -destination=mocks/repository_mock.go -package=mocks
type RepositoryProvider interface {
	Create(ctx context.Context, e *model.Escrow) (*model.Escrow, error)
	GetByID(ctx context.Context, id string) (*model.Escrow, error)
	UpdateConditional(ctx context.Context, e *model.Escrow, filters ...string) (*model.Escrow, error)
	ClaimMilestone(ctx context.Context, id, callerID string, milestoneNo int) (*model.Escrow, error)
}

// Service contains the business logic for escrow operations.
type Service struct {
	repo RepositoryProvider
}

// New creates a Service backed by repo.
func New(repo RepositoryProvider) *Service {
	return &Service{repo: repo}
}

// CreateEscrow validates the request and creates a new active escrow.
func (s *Service) CreateEscrow(ctx context.Context, req model.CreateEscrowRequest) (*model.Escrow, error) {
	if req.ProjectID == "" || req.ClientID == "" || req.ContractorID == "" {
		return nil, apperr.BadRequest("project_id, client_id, and contractor_id are required")
	}
	if req.TotalMilestones <= 0 {
		return nil, apperr.BadRequest("total_milestones must be > 0")
	}
	if req.AmountPerMilestone <= 0 {
		return nil, apperr.BadRequest("amount_per_milestone must be > 0")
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

	created, err := s.repo.Create(ctx, escrow)
	if err != nil {
		return nil, apperr.Internal(err)
	}
	return created, nil
}

// GetEscrow returns the escrow with the given ID, or a not-found error.
func (s *Service) GetEscrow(ctx context.Context, id string) (*model.Escrow, error) {
	e, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, apperr.Internal(err)
	}
	if e == nil {
		return nil, apperr.NotFound("escrow not found")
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
		return nil, apperr.Internal(err)
	}
	if e == nil {
		return nil, apperr.NotFound("escrow not found")
	}
	if e.ClientID != callerID {
		return nil, apperr.Forbidden("caller is not the client")
	}
	if e.Status != model.StatusActive {
		return nil, apperr.BadRequest("escrow is %s, not active", e.Status)
	}
	if e.MilestonesApproved >= e.TotalMilestones {
		return nil, apperr.Conflict("all milestones are already approved")
	}

	prevApproved := e.MilestonesApproved
	e.MilestonesApproved++

	// The escrow is completed only when the last milestone is CLAIMED (paid),
	// not merely approved — so approve never sets StatusCompleted. The CAS also
	// pins status=active so a concurrent cancel cannot be overwritten.
	updated, err := s.repo.UpdateConditional(ctx, e,
		"milestones_approved=eq."+strconv.Itoa(prevApproved),
		"status=eq.active",
	)
	if err != nil {
		if errors.Is(err, repository.ErrConflict) {
			return nil, apperr.Conflict("approval lost a race; retry")
		}
		return nil, apperr.Internal(err)
	}
	return updated, nil
}

// ClaimMilestone claims a specific milestone for the contractor.
//
// A claim moves money, so it goes through the claim_milestone function, which
// records the claim and the payment intent in one transaction. Passing the
// milestone number makes it idempotent: a retry targets the same number and is
// recognised as already claimed. Validation and locking happen inside the
// function; here we just translate its errors.
func (s *Service) ClaimMilestone(ctx context.Context, id, callerID string, milestoneNo int) (*model.Escrow, error) {
	updated, err := s.repo.ClaimMilestone(ctx, id, callerID, milestoneNo)
	if err != nil {
		return nil, mapClaimError(err)
	}
	return updated, nil
}
