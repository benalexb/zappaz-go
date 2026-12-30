package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/jackc/pgx/v5"
)

type errorBody struct {
	OK    bool `json:"ok"`
	Error struct {
		Code    string         `json:"code"`
		Message string         `json:"message"`
		Issues  []apperr.Issue `json:"issues,omitempty"`
	} `json:"error"`
}

// WriteError is the only place application errors become JSON.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	status, body, headers := classify(err)
	for key, values := range headers {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	if status == http.StatusRequestedRangeNotSatisfiable {
		w.Header().Set("Cache-Control", "private, no-store")
	}
	logFailure(r, status, err)
	writeJSON(w, status, body)
}

func classify(err error) (int, errorBody, http.Header) {
	err = db.MapError(err)
	var appErr *apperr.Error
	if errors.As(err, &appErr) {
		body := errorBody{OK: false}
		body.Error.Code = string(appErr.Code)
		body.Error.Message = appErr.Message
		body.Error.Issues = appErr.Issues
		return appErr.Status, body, appErr.Headers
	}
	if errors.Is(err, pgx.ErrNoRows) {
		body := errorBody{OK: false}
		body.Error.Code = string(apperr.CodeNotFound)
		body.Error.Message = "Resource not found"
		return http.StatusNotFound, body, nil
	}
	body := errorBody{OK: false}
	body.Error.Code = string(apperr.CodeInternalServerError)
	body.Error.Message = "Internal server error"
	return http.StatusInternalServerError, body, nil
}

func logFailure(r *http.Request, status int, err error) {
	method, path := "", ""
	if r != nil {
		method = r.Method
		path = r.URL.Path
	}
	args := []any{"err", err, "method", method, "path", path, "status", status}
	var app *apperr.Error
	if errors.As(err, &app) && app.Cause != nil && (status >= 500 || strings.HasPrefix(string(app.Code), "AI_")) {
		// The causes in internal/ai have no text of a provider or of a user. Others with a 4xx can have some.
		args = append(args, "cause", app.Cause)
	}
	if status >= 500 {
		slog.Error("HTTP request failed", args...)
		return
	}
	slog.Warn("HTTP request failed", args...)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}
