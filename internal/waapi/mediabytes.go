package waapi

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// sniffPrefix is the head window media.Sniff reads.
// That limit is unexported, so the same 3072 bytes are read here.
const sniffPrefix = 3072

// MediaHandler serves one message attachment as bytes or base64 JSON.
// Messages resolves the WhatsApp id. Media reads the object.
type MediaHandler struct {
	Messages *chat.Store
	Media    *media.Service
}

// MountMedia registers the binary and base64 routes.
// guard is the caller's stack. MountMedia does not authenticate.
// GetHead has to run before this router's own match, and Use on the caller's
// router is refused once that router already has routes, so these two routes
// live on a subrouter.
func MountMedia(r chi.Router, guard func(http.Handler) http.Handler, h MediaHandler) {
	r.Route("/api/v1/session/{sessionId}/message/{messageId}/media", func(r chi.Router) {
		if guard != nil {
			r.Use(guard)
		}
		r.Use(middleware.GetHead)
		r.Get("/binary", h.binary)
		r.Get("/base64", h.base64)
	})
}

type loadedMedia struct {
	sessionID string
	message   *chat.RawMessage
	ref       *chat.MediaRef
	file      *media.File
}

func (h MediaHandler) binary(w http.ResponseWriter, r *http.Request) {
	loaded, ok := h.loadMedia(w, r)
	if !ok {
		return
	}
	defer loaded.file.Release()
	obj, err := loaded.file.Open(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	defer closeMedia(obj, loaded.sessionID, loaded.message.ID)
	media.ServeMedia(w, r, obj, loaded.file.Size, textOrEmpty(loaded.ref.MimeType), textOrEmpty(loaded.ref.FileName))
}

func (h MediaHandler) base64(w http.ResponseWriter, r *http.Request) {
	loaded, ok := h.loadMedia(w, r)
	if !ok {
		return
	}
	defer loaded.file.Release()
	obj, err := loaded.file.Open(r.Context())
	if err != nil {
		writeError(w, r, err)
		return
	}
	defer closeMedia(obj, loaded.sessionID, loaded.message.ID)
	mimeType, err := base64MIME(obj, loaded.ref, loaded.sessionID, loaded.message.ID)
	if err != nil {
		writeError(w, r, err)
		return
	}
	// ReadAt leaves the offset alone. Seek is what puts a later Read back at byte 0.
	if _, err := obj.Seek(0, io.SeekStart); err != nil {
		writeError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if err := media.WriteBase64(w, obj, mimeType, loaded.ref.FileName); err != nil {
		slog.Error("encode media response", "sessionId", loaded.sessionID, "messageId", loaded.message.ID, "err", err)
	}
}

func (h MediaHandler) loadMedia(w http.ResponseWriter, r *http.Request) (loadedMedia, bool) {
	sessionID := chi.URLParam(r, "sessionId")
	message, err := h.Messages.FindRawMessage(r.Context(), sessionID, chi.URLParam(r, "messageId"), "")
	if err != nil {
		writeError(w, r, err)
		return loadedMedia{}, false
	}
	if message == nil {
		writeError(w, r, apperr.NotFound("Media unavailable or expired"))
		return loadedMedia{}, false
	}
	ref, err := h.Messages.MediaForMessage(r.Context(), sessionID, message.ID)
	if err != nil {
		writeError(w, r, err)
		return loadedMedia{}, false
	}
	if ref == nil {
		writeError(w, r, apperr.NotFound("Media unavailable or expired"))
		return loadedMedia{}, false
	}
	file, err := h.Media.Retrieve(r.Context(), sessionID, message.ConversationID, ref.ID, false)
	if err != nil {
		writeError(w, r, err)
		return loadedMedia{}, false
	}
	return loadedMedia{sessionID: sessionID, message: message, ref: ref, file: file}, true
}

// base64MIME is the row type, else the sniffed head, else the file-name extension.
// application/octet-stream from Sniff is unknown. A nil result is logged once.
func base64MIME(obj io.ReaderAt, ref *chat.MediaRef, sessionID, messageRowID string) (*string, error) {
	if ref.MimeType != nil && *ref.MimeType != "" {
		return ref.MimeType, nil
	}
	sniffed, err := sniffedType(obj)
	if err != nil {
		return nil, err
	}
	if sniffed != "" && sniffed != "application/octet-stream" {
		return &sniffed, nil
	}
	kind := media.TypeForExtension(textOrEmpty(ref.FileName))
	if kind != "" && kind != "bin" {
		return &kind, nil
	}
	slog.Debug("Media MIME type is unknown", "sessionId", sessionID, "messageId", messageRowID)
	return nil, nil
}

func sniffedType(obj io.ReaderAt) (string, error) {
	buf := make([]byte, sniffPrefix)
	n, err := obj.ReadAt(buf, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("sniff media: %w", err)
	}
	return media.Sniff(buf[:n]), nil
}

func textOrEmpty(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

func closeMedia(obj io.Closer, sessionID, messageRowID string) {
	if err := obj.Close(); err != nil {
		slog.Error("close media object", "sessionId", sessionID, "messageId", messageRowID, "err", err)
	}
}
