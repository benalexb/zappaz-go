package httpapi

import (
	"net/http"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/go-chi/chi/v5"
)

func mountQuick(r chi.Router, accounts *auth.Auth, lim *limiter, store *chat.Store) {
	h := quickAPI{chat: store}
	guard := r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth)
	guard.Get("/api/v1/session/{sessionId}/quick-messages", h.list)
	guard.Post("/api/v1/session/{sessionId}/quick-messages", h.create)
	guard.Patch("/api/v1/session/{sessionId}/quick-messages/{quickMessageId}", h.update)
	guard.Delete("/api/v1/session/{sessionId}/quick-messages/{quickMessageId}", h.remove)
}

type quickAPI struct{ chat *chat.Store }

func (h quickAPI) list(w http.ResponseWriter, r *http.Request) {
	data, err := h.chat.ListQuickMessages(r.Context(), chi.URLParam(r, "sessionId"))
	if err != nil {
		WriteError(w, r, err)
		return
	}
	if data == nil {
		data = []chat.QuickMessageDTO{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": data})
}

func (h quickAPI) create(w http.ResponseWriter, r *http.Request) {
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	input, err := chat.ParseQuickMessage(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	saved, err := h.chat.SaveQuickMessage(r.Context(), chi.URLParam(r, "sessionId"), input, "")
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"status": "success", "data": saved})
}

func (h quickAPI) update(w http.ResponseWriter, r *http.Request) {
	if err := chat.RequireUUID("quickMessageId", chi.URLParam(r, "quickMessageId")); err != nil {
		WriteError(w, r, err)
		return
	}
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	input, err := chat.ParseQuickMessage(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	saved, err := h.chat.SaveQuickMessage(r.Context(), chi.URLParam(r, "sessionId"), input, chi.URLParam(r, "quickMessageId"))
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": saved})
}

func (h quickAPI) remove(w http.ResponseWriter, r *http.Request) {
	if err := chat.RequireUUID("quickMessageId", chi.URLParam(r, "quickMessageId")); err != nil {
		WriteError(w, r, err)
		return
	}
	id := chi.URLParam(r, "quickMessageId")
	if err := h.chat.DeleteQuickMessage(r.Context(), chi.URLParam(r, "sessionId"), id); err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": map[string]string{"quickMessageId": id}})
}
