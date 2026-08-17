package service

import (
	"errors"

	"github.com/kontrora/escrow-service/internal/apperr"
	"github.com/kontrora/escrow-service/internal/repository"
)

// mapClaimError translates repository sentinels into structured app errors.
func mapClaimError(err error) error {
	switch {
	case errors.Is(err, repository.ErrNotFound):
		return apperr.NotFound("escrow not found")
	case errors.Is(err, repository.ErrForbidden):
		return apperr.Forbidden("caller is not the contractor")
	case errors.Is(err, repository.ErrNotActive):
		return apperr.BadRequest("escrow is not active")
	case errors.Is(err, repository.ErrInvalidState):
		return apperr.Conflict("no approved milestones available to claim")
	case errors.Is(err, repository.ErrConflict):
		return apperr.Conflict("milestone already claimed; retry")
	default:
		return apperr.Internal(err)
	}
}
