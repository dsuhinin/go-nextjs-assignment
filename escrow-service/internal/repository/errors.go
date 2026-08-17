package repository

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// Errors surfaced by the repository. The service maps these to its own
// sentinels; keeping a separate set here avoids leaking HTTP/SQL details upward.
var (
	// ErrConflict means a conditional update matched zero rows (lost the race),
	// or a claim hit the outbox uniqueness guard (already claimed).
	ErrConflict = errors.New("concurrent modification conflict")
	// ErrNotFound means the escrow row does not exist.
	ErrNotFound = errors.New("escrow not found")
	// ErrForbidden means the caller is not allowed to perform the action.
	ErrForbidden = errors.New("caller is not authorised")
	// ErrInvalidState means the action is not valid for the current counts.
	ErrInvalidState = errors.New("invalid state transition")
	// ErrNotActive means the escrow status is not "active".
	ErrNotActive = errors.New("escrow is not active")
)

// mapRPCError translates a PostgREST error body into a repository sentinel using
// the SQLSTATE code raised by claim_milestone (see supabase/outbox.sql).
func mapRPCError(resp *http.Response) error {
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("claim milestone: reading error body (status %d): %w", resp.StatusCode, err)
	}

	var body struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return fmt.Errorf("claim milestone: unexpected status %d: %s", resp.StatusCode, string(raw))
	}

	switch body.Code {
	case "ES001":
		return ErrNotFound
	case "ES002":
		return ErrForbidden
	case "ES003":
		return ErrInvalidState
	case "ES004":
		return ErrNotActive
	case "ES005": // milestone already claimed (idempotent retry)
		return ErrConflict
	case "23505": // unique_violation on outbox — same milestone number
		return ErrConflict
	default:
		return fmt.Errorf("claim milestone: unexpected status %d: %s", resp.StatusCode, string(raw))
	}
}
