package apperr

import (
	"errors"
	"net/http"
	"testing"
)

func TestConstructorsUseTypeScriptDefaults(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		err    *Error
		status int
		code   Code
		msg    string
	}{
		{"bad request", BadRequest(""), http.StatusBadRequest, CodeBadRequest, "Invalid request"},
		{"bad request custom", BadRequest("Session not found"), http.StatusBadRequest, CodeBadRequest, "Session not found"},
		{"validation", Validation(""), http.StatusBadRequest, CodeValidationError, "Invalid data"},
		{"unauthorized", Unauthorized(""), http.StatusUnauthorized, CodeUnauthorized, "Unauthorized"},
		{"forbidden", Forbidden(""), http.StatusForbidden, CodeForbidden, "Forbidden"},
		{"not found", NotFound(""), http.StatusNotFound, CodeNotFound, "Resource not found"},
		{"conflict", Conflict(""), http.StatusConflict, CodeConflict, "Conflict"},
		{"rate limited", RateLimited(""), http.StatusTooManyRequests, CodeRateLimited, "Too many requests"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.err.Status != tc.status || tc.err.Code != tc.code || tc.err.Error() != tc.msg {
				t.Fatalf("got status %d code %s msg %q", tc.err.Status, tc.err.Code, tc.err.Error())
			}
		})
	}
}

func TestRangeNotSatisfiableHeader(t *testing.T) {
	t.Parallel()
	err := RangeNotSatisfiable(4096)
	if err.Status != http.StatusRequestedRangeNotSatisfiable || err.Code != CodeRangeNotSatisfiable {
		t.Fatalf("%d %s", err.Status, err.Code)
	}
	if got := err.Headers.Get("Content-Range"); got != "bytes */4096" {
		t.Fatalf("Content-Range %q", got)
	}
	if err.Error() != "Invalid byte range" {
		t.Fatal(err.Error())
	}
}

func TestUnwrap(t *testing.T) {
	t.Parallel()
	cause := errors.New("disk")
	err := NotFound("Media not found")
	err.Cause = cause
	if !errors.Is(err, cause) {
		t.Fatal("cause not wrapped")
	}
}
