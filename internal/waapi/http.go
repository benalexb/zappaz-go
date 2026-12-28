package waapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/limits"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/go-chi/chi/v5"
)

// Handler is the integration message API.
// Signatures loads the session default used when a text body omits signMessage or signatureName.
// Decode, PrepareUpload and Geocode override the production helpers in tests.
// PrepareUpload returns the session's uploader. The whatsmeow types stay in internal/wa.
// Store is the chat store. *chat.Store implements MessageStore.
type Handler struct {
	Sender        Sender
	Signatures    func(ctx context.Context, sessionID string) (chat.SignatureConfig, error)
	Limits        MediaLimits
	Decode        DecodeFunc
	PrepareUpload func(sessionID string) wa.MediaUploader
	Geocode       GeocodeFunc
	Store         MessageStore
}

// Mount registers the integration send, edit, delete and reaction routes.
// guard is the caller's waGuards stack. Mount does not authenticate.
//
// PATCH /api/v1/session/{sessionId}/message/{messageId} needs a 512 KiB body limit.
// Mount does not apply it. The caller does. A larger PATCH body is the caller's 413.
func Mount(r chi.Router, guard func(http.Handler) http.Handler, h Handler) {
	if guard != nil {
		r = r.With(guard)
	}
	r.Post("/api/v1/session/{sessionId}/message/text", h.sendText)
	r.Post("/api/v1/session/{sessionId}/message/image", h.sendImage)
	r.Post("/api/v1/session/{sessionId}/message/video", h.sendVideo)
	r.Post("/api/v1/session/{sessionId}/message/audio", h.sendAudio)
	r.Post("/api/v1/session/{sessionId}/message/document", h.sendDocument)
	r.Post("/api/v1/session/{sessionId}/message/contact", h.sendContact)
	r.Post("/api/v1/session/{sessionId}/message/location", h.sendLocation)
	r.Patch("/api/v1/session/{sessionId}/message/{messageId}", h.edit)
	r.Delete("/api/v1/session/{sessionId}/message/{messageId}", h.delete)
	r.Put("/api/v1/session/{sessionId}/message/{messageId}/reaction", h.react)
}

func (h Handler) sendText(w http.ResponseWriter, r *http.Request) {
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	sessionID := chi.URLParam(r, "sessionId")
	// A bad body is 400 before the session signature is loaded.
	if _, err := parseText(body); err != nil {
		writeError(w, r, err)
		return
	}
	sign, err := h.signature(r.Context(), sessionID)
	if err != nil {
		writeError(w, r, err)
		return
	}
	result, err := SendText(r.Context(), sessionID, body, h.Sender, sign, h.Limits)
	writeSend(w, r, result, err)
}

func (h Handler) sendImage(w http.ResponseWriter, r *http.Request) {
	h.sendMedia(w, r, "image")
}

func (h Handler) sendVideo(w http.ResponseWriter, r *http.Request) {
	h.sendMedia(w, r, "video")
}

func (h Handler) sendAudio(w http.ResponseWriter, r *http.Request) {
	h.sendMedia(w, r, "audio")
}

func (h Handler) sendDocument(w http.ResponseWriter, r *http.Request) {
	h.sendMedia(w, r, "document")
}

func (h Handler) sendContact(w http.ResponseWriter, r *http.Request) {
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	sessionID := chi.URLParam(r, "sessionId")
	result, err := SendContact(r.Context(), sessionID, body, h.Sender, chat.SignatureConfig{}, h.Limits)
	writeSend(w, r, result, err)
}

func (h Handler) sendLocation(w http.ResponseWriter, r *http.Request) {
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	sessionID := chi.URLParam(r, "sessionId")
	result, err := SendLocation(r.Context(), sessionID, body, h.Sender, chat.SignatureConfig{}, h.Limits, h.Geocode)
	writeSend(w, r, result, err)
}

func (h Handler) sendMedia(w http.ResponseWriter, r *http.Request, kind string) {
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	sessionID := chi.URLParam(r, "sessionId")
	up := h.uploader(sessionID)
	var result *wa.SendResult
	var err error
	switch kind {
	case "image":
		result, err = SendImage(r.Context(), sessionID, body, h.Sender, chat.SignatureConfig{}, h.Limits, h.Decode, up)
	case "video":
		result, err = SendVideo(r.Context(), sessionID, body, h.Sender, chat.SignatureConfig{}, h.Limits, h.Decode, up)
	case "audio":
		result, err = SendAudio(r.Context(), sessionID, body, h.Sender, chat.SignatureConfig{}, h.Limits, h.Decode, up)
	case "document":
		result, err = SendDocument(r.Context(), sessionID, body, h.Sender, chat.SignatureConfig{}, h.Limits, h.Decode, up)
	default:
		writeError(w, r, internalErr(fmt.Errorf("unknown media kind %q", kind)))
		return
	}
	writeSend(w, r, result, err)
}

func (h Handler) edit(w http.ResponseWriter, r *http.Request) {
	const maxEditBody = 512 << 10
	if r.ContentLength > maxEditBody {
		writeError(w, r, apperr.New(http.StatusRequestEntityTooLarge, apperr.CodePayloadTooLarge, "Request body exceeds the configured request limit"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxEditBody)
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	dto, err := EditMessage(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "messageId"), body, h.Sender, h.Store)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": dto})
}

func (h Handler) delete(w http.ResponseWriter, r *http.Request) {
	result, err := DeleteMessage(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "messageId"), h.Sender, h.Store)
	if err != nil {
		writeError(w, r, err)
		return
	}
	deleted, err := deletedJSON(result.Deleted)
	if err != nil {
		writeError(w, r, asRequestError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "deleted": deleted})
}

func (h Handler) react(w http.ResponseWriter, r *http.Request) {
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	dto, err := ReactToMessage(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "messageId"), body, h.Sender, h.Store)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": dto})
}

func (h Handler) signature(ctx context.Context, sessionID string) (chat.SignatureConfig, error) {
	if h.Signatures == nil {
		return chat.SignatureConfig{}, internalErr(errors.New("signature lookup is not configured"))
	}
	cfg, err := h.Signatures(ctx, sessionID)
	if err != nil {
		return chat.SignatureConfig{}, asRequestError(err)
	}
	return cfg, nil
}

func (h Handler) uploader(sessionID string) wa.MediaUploader {
	if h.PrepareUpload == nil {
		return nil
	}
	return h.PrepareUpload(sessionID)
}

func writeSend(w http.ResponseWriter, r *http.Request, result *wa.SendResult, err error) {
	if err != nil {
		writeError(w, r, err)
		return
	}
	if result == nil {
		writeError(w, r, internalErr(errors.New("send result is missing")))
		return
	}
	message, err := wa.SendResponseJSON(result.Env)
	if err != nil {
		writeError(w, r, asRequestError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "message": message})
}

func readJSON(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	dec := json.NewDecoder(r.Body)
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		if errors.Is(err, io.EOF) {
			writeError(w, r, apperr.BadRequest("Invalid JSON"))
			return nil, false
		}
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) || errors.Is(err, limits.ErrBodyTooLarge) || errors.Is(err, limits.ErrBodyTimeout) || errors.Is(err, limits.ErrCapacity) {
			writeError(w, r, bodyLimitError(err))
			return nil, false
		}
		writeError(w, r, apperr.BadRequest("Invalid JSON"))
		return nil, false
	}
	obj, ok := v.(map[string]any)
	if !ok {
		writeError(w, r, apperr.BadRequest("Invalid JSON"))
		return nil, false
	}
	return obj, true
}

func bodyLimitError(err error) error {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return apperr.New(http.StatusRequestEntityTooLarge, apperr.CodePayloadTooLarge, "Request body exceeds the configured request limit")
	}
	switch {
	case errors.Is(err, limits.ErrBodyTooLarge):
		return apperr.New(http.StatusRequestEntityTooLarge, apperr.CodePayloadTooLarge, "Request body exceeds the configured request limit")
	case errors.Is(err, limits.ErrBodyTimeout):
		return apperr.New(http.StatusRequestTimeout, apperr.CodeRequestTimeout, "Request body read timed out")
	case errors.Is(err, limits.ErrCapacity):
		return apperr.RateLimited("Resource capacity exceeded; retry later")
	default:
		return err
	}
}

type errorBody struct {
	OK    bool `json:"ok"`
	Error struct {
		Code    string         `json:"code"`
		Message string         `json:"message"`
		Issues  []apperr.Issue `json:"issues,omitempty"`
	} `json:"error"`
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	status, body := classify(err)
	logFailure(r, status, err)
	writeJSON(w, status, body)
}

func classify(err error) (int, errorBody) {
	var app *apperr.Error
	if errors.As(err, &app) {
		body := errorBody{OK: false}
		body.Error.Code = string(app.Code)
		body.Error.Message = app.Message
		body.Error.Issues = app.Issues
		return app.Status, body
	}
	body := errorBody{OK: false}
	body.Error.Code = string(apperr.CodeInternalServerError)
	body.Error.Message = "Internal server error"
	return http.StatusInternalServerError, body
}

func logFailure(r *http.Request, status int, err error) {
	method, path := "", ""
	if r != nil {
		method = r.Method
		path = r.URL.Path
	}
	args := []any{"method", method, "path", path, "status", status, "err", err}
	var app *apperr.Error
	if status >= 500 && errors.As(err, &app) && app.Cause != nil {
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
