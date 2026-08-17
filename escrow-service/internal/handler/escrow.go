package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/gorilla/mux"
	"github.com/kontrora/escrow-service/internal/apperr"
	"github.com/kontrora/escrow-service/internal/config"
	"github.com/kontrora/escrow-service/internal/logging"
	"github.com/kontrora/escrow-service/internal/model"
	"github.com/kontrora/escrow-service/internal/service"
)

// Handler holds HTTP handler methods for the escrow service.
type Handler struct {
	svc *service.Service
	cfg config.Config
}

// New creates a Handler backed by svc and the service configuration.
func New(svc *service.Service, cfg config.Config) *Handler {
	return &Handler{svc: svc, cfg: cfg}
}

// writeError renders any error as a JSON body with the status carried by the
// *apperr.Error. Unknown errors become a 500. Server-side failures are always
// logged with the request-scoped logger and stack trace so they can be diagnosed
// from logs alone; the cause/stack are added to the response body only outside
// production.
func (h *Handler) writeError(w http.ResponseWriter, r *http.Request, err error) {
	var ae *apperr.Error
	if !errors.As(err, &ae) {
		ae = apperr.Internal(err)
	}

	if ae.Status >= http.StatusInternalServerError {
		logging.FromContext(r.Context()).Error("request failed",
			"code", ae.Code,
			"error", ae.Error(),
			"stack", ae.StackTrace(),
		)
	}

	body := map[string]any{"error": ae.Message}
	if !h.cfg.IsProductionENV() {
		if cause := ae.Unwrap(); cause != nil {
			body["cause"] = cause.Error()
		}
		if st := ae.StackTrace(); st != "" {
			body["stack"] = st
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(ae.Status)
	_ = json.NewEncoder(w).Encode(body)
}

// jsonResponse writes a JSON body with the given status code.
func jsonResponse(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// CreateEscrow handles POST /escrow.
func (h *Handler) CreateEscrow(w http.ResponseWriter, r *http.Request) {
	var req model.CreateEscrowRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, r, apperr.BadRequest("invalid JSON body"))
		return
	}

	escrow, err := h.svc.CreateEscrow(r.Context(), req)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	jsonResponse(w, http.StatusCreated, escrow)
}

// GetEscrow handles GET /escrow/{id}.
func (h *Handler) GetEscrow(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["id"]

	escrow, err := h.svc.GetEscrow(r.Context(), id)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	jsonResponse(w, http.StatusOK, escrow)
}

// ApproveMilestone handles POST /escrow/{id}/approve-milestone.
func (h *Handler) ApproveMilestone(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["id"]

	var req model.MilestoneActionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, r, apperr.BadRequest("invalid JSON body"))
		return
	}
	if req.CallerID == "" {
		h.writeError(w, r, apperr.BadRequest("caller_id is required"))
		return
	}

	escrow, err := h.svc.ApproveMilestone(r.Context(), id, req.CallerID)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	jsonResponse(w, http.StatusOK, escrow)
}

// ClaimMilestone handles POST /escrow/{id}/claim-milestone.
func (h *Handler) ClaimMilestone(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["id"]

	var req model.ClaimMilestoneRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, r, apperr.BadRequest("invalid JSON body"))
		return
	}
	if req.CallerID == "" {
		h.writeError(w, r, apperr.BadRequest("caller_id is required"))
		return
	}
	if req.MilestoneNo <= 0 {
		h.writeError(w, r, apperr.BadRequest("milestone_no must be > 0"))
		return
	}

	escrow, err := h.svc.ClaimMilestone(r.Context(), id, req.CallerID, req.MilestoneNo)
	if err != nil {
		h.writeError(w, r, err)
		return
	}

	jsonResponse(w, http.StatusOK, escrow)
}
