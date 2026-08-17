package repository

import (
	"context"
	"io"

	"github.com/kontrora/escrow-service/internal/logging"
)

// closeBody closes a response body and logs if that fails, using the
// request-scoped logger from ctx. method names the caller so a failure can be
// traced back to the request that produced it.
func closeBody(ctx context.Context, method string, body io.Closer) {
	if err := body.Close(); err != nil {
		logging.FromContext(ctx).Warn("failed to close response body", "method", method, "error", err)
	}
}
