package handler

import "net/http"

// Health handles GET /healthz — a liveness probe with no dependencies.
func (h *Handler) Health(w http.ResponseWriter, _ *http.Request) {
	jsonResponse(w, http.StatusOK, map[string]string{"status": "ok"})
}
