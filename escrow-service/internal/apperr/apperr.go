// Package apperr defines a structured application error carrying an HTTP status,
// a stable machine code, a human message, an optional wrapped cause, and the
// stack where it was created. Handlers extract all of that from one object
// instead of re-deriving the status from sentinels.
package apperr

import (
	"fmt"
	"net/http"
	"runtime"
	"strings"
)

// Error is the structured error passed up through the layers.
type Error struct {
	Status  int    // HTTP status code
	Code    string // stable machine-readable code, e.g. "not_found"
	Message string // human-readable message (safe to return to clients)
	cause   error  // underlying error, kept for logs (never sent to clients)
	stack   []uintptr
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("%s: %v", e.Message, e.cause)
	}
	return e.Message
}

// Unwrap exposes the wrapped cause to errors.Is/As.
func (e *Error) Unwrap() error { return e.cause }

// Is matches by Code so an error built by a constructor still compares equal to
// a base error with the same code via errors.Is.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Code == e.Code
}

// StackTrace renders the captured stack as "func\n\tfile:line" lines.
func (e *Error) StackTrace() string {
	if len(e.stack) == 0 {
		return ""
	}
	var b strings.Builder
	frames := runtime.CallersFrames(e.stack)
	for {
		f, more := frames.Next()
		fmt.Fprintf(&b, "%s\n\t%s:%d\n", f.Function, f.File, f.Line)
		if !more {
			break
		}
	}
	return b.String()
}

// callers captures the stack starting at the code that called a constructor.
func callers() []uintptr {
	pcs := make([]uintptr, 32)
	n := runtime.Callers(4, pcs) // skip: Callers, callers, newf, constructor
	return pcs[:n]
}

func newf(status int, code, format string, args ...any) *Error {
	return &Error{
		Status:  status,
		Code:    code,
		Message: fmt.Sprintf(format, args...),
		stack:   callers(),
	}
}

// NotFound builds a 404.
func NotFound(format string, args ...any) *Error {
	return newf(http.StatusNotFound, "not_found", format, args...)
}

// Forbidden builds a 403.
func Forbidden(format string, args ...any) *Error {
	return newf(http.StatusForbidden, "forbidden", format, args...)
}

// BadRequest builds a 400.
func BadRequest(format string, args ...any) *Error {
	return newf(http.StatusBadRequest, "bad_request", format, args...)
}

// Conflict builds a 409.
func Conflict(format string, args ...any) *Error {
	return newf(http.StatusConflict, "conflict", format, args...)
}

// Internal wraps an unexpected error as a 500. The client sees a generic message;
// the cause is preserved for logs.
func Internal(cause error) *Error {
	e := newf(http.StatusInternalServerError, "internal", "internal server error")
	e.cause = cause
	return e
}
