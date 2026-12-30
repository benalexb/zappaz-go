package httpapi

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/go-chi/chi/v5"
)

const (
	textBodyLimit = 32768
	editBodyLimit = 512 << 10
)

// MountChatSend registers chat text, media, edit and delete.
// Guards are the rate limit, then the session, then session auth. Enabled and connected are 409s from the service.
// secret is reserved for the parent wiring. server.go mounts this later.
func MountChatSend(r chi.Router, accounts *auth.Auth, lim *limiter, store *chat.Store, sender chat.Composer, secret string, maxFile int64, maxMB int, multipartMax int64) {
	h := chatSendAPI{store: store, sender: sender, maxFile: maxFile, maxMB: maxMB, multipartMax: multipartMax}
	guard := r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth)
	guard.Post("/api/v1/session/{sessionId}/conversations/{conversationId}/messages/text", h.text)
	guard.Post("/api/v1/session/{sessionId}/conversations/{conversationId}/messages/media", h.media)
	guard.Patch("/api/v1/session/{sessionId}/conversations/{conversationId}/messages/{messageRecordId}", h.edit)
	guard.Delete("/api/v1/session/{sessionId}/conversations/{conversationId}/messages/{messageRecordId}", h.remove)
}

type chatSendAPI struct {
	store        *chat.Store
	sender       chat.Composer
	maxFile      int64
	maxMB        int
	multipartMax int64
}

func (h chatSendAPI) text(w http.ResponseWriter, r *http.Request) {
	conversationID := chi.URLParam(r, "conversationId")
	if err := chat.RequireUUID("conversationId", conversationID); err != nil {
		WriteError(w, r, err)
		return
	}
	// The global limiter allows the media body. This route keeps the 32 KiB text cap.
	if !takeBody(w, r, textBodyLimit, "Request body is too large") {
		return
	}
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	in, err := chat.ParseSendText(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	dto, err := h.store.SendChatText(r.Context(), chi.URLParam(r, "sessionId"), conversationID, in, h.sender)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"status": "success", "data": dto})
}

func (h chatSendAPI) media(w http.ResponseWriter, r *http.Request) {
	conversationID := chi.URLParam(r, "conversationId")
	if err := chat.RequireUUID("conversationId", conversationID); err != nil {
		WriteError(w, r, err)
		return
	}
	if !takeBody(w, r, h.multipartMax, "Upload body is too large") {
		return
	}
	form, err := readMultipart(r, h.multipartMax)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	in, err := chat.ParseSendMedia(form.fields, form.mentions, form.fileName, form.file, form.hasFile)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	dto, err := h.store.SendChatMedia(r.Context(), chi.URLParam(r, "sessionId"), conversationID, in, h.sender, h.maxFile, h.maxMB)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"status": "success", "data": dto})
}

func (h chatSendAPI) edit(w http.ResponseWriter, r *http.Request) {
	conversationID := chi.URLParam(r, "conversationId")
	recordID := chi.URLParam(r, "messageRecordId")
	if err := messagePath(conversationID, recordID); err != nil {
		WriteError(w, r, err)
		return
	}
	// Same 413 text as the global limiter. The route cap is 512 KiB.
	if !takeBody(w, r, editBodyLimit, "Request body exceeds the configured request limit") {
		return
	}
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	edit, err := chat.ParseEditMessage(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	dto, err := h.store.EditMessage(r.Context(), chi.URLParam(r, "sessionId"), conversationID, recordID, edit, h.editor())
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": dto})
}

func (h chatSendAPI) remove(w http.ResponseWriter, r *http.Request) {
	conversationID := chi.URLParam(r, "conversationId")
	recordID := chi.URLParam(r, "messageRecordId")
	if err := messagePath(conversationID, recordID); err != nil {
		WriteError(w, r, err)
		return
	}
	dto, err := h.store.DeleteChatMessage(r.Context(), chi.URLParam(r, "sessionId"), conversationID, recordID, h.editor())
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": dto})
}

func (h chatSendAPI) editor() chat.MessageEditor {
	editor, ok := h.sender.(chat.MessageEditor)
	if !ok {
		return nil
	}
	return editor
}

func messagePath(conversationID, recordID string) error {
	var issues []apperr.Issue
	if err := chat.RequireUUID("conversationId", conversationID); err != nil {
		issues = append(issues, errorIssues(err)...)
	}
	if err := chat.RequireUUID("messageRecordId", recordID); err != nil {
		issues = append(issues, errorIssues(err)...)
	}
	if len(issues) == 0 {
		return nil
	}
	return &apperr.Error{Status: http.StatusBadRequest, Code: apperr.CodeValidationError, Message: "Invalid request data", Issues: issues}
}

func errorIssues(err error) []apperr.Issue {
	var app *apperr.Error
	if errors.As(err, &app) {
		return app.Issues
	}
	return nil
}

func takeBody(w http.ResponseWriter, r *http.Request, max int64, message string) bool {
	if r.ContentLength > max {
		WriteError(w, r, payloadTooLarge(message))
		return false
	}
	if r.Body == nil {
		r.Body = io.NopCloser(bytes.NewReader(nil))
	}
	original := r.Body
	limited := http.MaxBytesReader(w, original, max)
	data, readErr := io.ReadAll(limited)
	closeErr := limited.Close()
	var tooBig *http.MaxBytesError
	if errors.As(readErr, &tooBig) {
		WriteError(w, r, payloadTooLarge(message))
		return false
	}
	if readErr != nil {
		WriteError(w, r, bodyError(fmt.Errorf("read body: %w", readErr)))
		return false
	}
	if closeErr != nil {
		WriteError(w, r, fmt.Errorf("close body: %w", closeErr))
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(data))
	r.ContentLength = int64(len(data))
	return true
}

func payloadTooLarge(message string) error {
	return apperr.New(http.StatusRequestEntityTooLarge, apperr.CodePayloadTooLarge, message)
}

// multipartForm is a media upload. A form repeats mentions, and of any other field only the first value counts.
type multipartForm struct {
	fields   map[string]string
	mentions []string
	fileName string
	file     []byte
	hasFile  bool
}

func readMultipart(r *http.Request, max int64) (multipartForm, error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return multipartForm{}, apperr.BadRequest("Invalid multipart body")
	}
	form := multipartForm{fields: map[string]string{}}
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return multipartForm{}, apperr.BadRequest("Invalid multipart body")
		}
		buf, readErr := io.ReadAll(io.LimitReader(part, max+1))
		closeErr := part.Close()
		if readErr != nil {
			return multipartForm{}, fmt.Errorf("read upload part: %w", readErr)
		}
		if closeErr != nil {
			return multipartForm{}, fmt.Errorf("close upload part: %w", closeErr)
		}
		if int64(len(buf)) > max {
			return multipartForm{}, payloadTooLarge("Upload body is too large")
		}
		name := part.FormName()
		if name == "file" {
			if form.hasFile {
				continue
			}
			form.hasFile = true
			form.fileName = part.FileName()
			form.file = buf
			continue
		}
		if name == "" {
			continue
		}
		if name == "mentions" {
			form.mentions = append(form.mentions, string(buf))
			continue
		}
		if _, ok := form.fields[name]; ok {
			continue
		}
		if part.FileName() != "" {
			form.fields[name] = ""
			continue
		}
		form.fields[name] = string(buf)
	}
	return form, nil
}
