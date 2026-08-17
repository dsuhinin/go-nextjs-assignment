package service

import (
	"errors"
	"fmt"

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

// mapClaimError translates repository sentinels into service sentinels.
func mapClaimError(err error) error {
	switch {
	case errors.Is(err, repository.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, repository.ErrForbidden):
		return ErrForbidden
	case errors.Is(err, repository.ErrInvalidState):
		return fmt.Errorf("%w: no approved milestones available to claim", ErrInvalidState)
	case errors.Is(err, repository.ErrConflict):
		return fmt.Errorf("%w: milestone already claimed; retry", ErrConflict)
	default:
		return err
	}
}
