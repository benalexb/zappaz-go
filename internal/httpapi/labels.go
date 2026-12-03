package httpapi

import (
	"net/http"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/go-chi/chi/v5"
)

func mountLabels(r chi.Router, accounts *auth.Auth, lim *limiter, store *chat.Store) {
	h := labelAPI{chat: store}
	guard := r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth)
	guard.Get("/api/v1/session/{sessionId}/conversation-labels", h.list)
	guard.Post("/api/v1/session/{sessionId}/conversation-labels", h.create)
	guard.Patch("/api/v1/session/{sessionId}/conversation-labels/{labelId}", h.update)
	guard.Delete("/api/v1/session/{sessionId}/conversation-labels/{labelId}", h.remove)
	guard.Put("/api/v1/session/{sessionId}/conversations/{conversationId}/labels", h.set)
}

type labelAPI struct{ chat *chat.Store }

func (h labelAPI) list(w http.ResponseWriter, r *http.Request) {
	data, err := h.chat.ListLabels(r.Context(), chi.URLParam(r, "sessionId"))
	if err != nil {
		WriteError(w, r, err)
		return
	}
	if data == nil {
		data = []chat.LabelDTO{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": data})
}

func (h labelAPI) create(w http.ResponseWriter, r *http.Request) {
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	input, err := chat.ParseLabel(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	saved, err := h.chat.SaveLabel(r.Context(), chi.URLParam(r, "sessionId"), input, "")
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"status": "success", "data": saved})
}

func (h labelAPI) update(w http.ResponseWriter, r *http.Request) {
	if err := chat.RequireUUID("labelId", chi.URLParam(r, "labelId")); err != nil {
		WriteError(w, r, err)
		return
	}
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	input, err := chat.ParseLabel(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	saved, err := h.chat.SaveLabel(r.Context(), chi.URLParam(r, "sessionId"), input, chi.URLParam(r, "labelId"))
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": saved})
}

func (h labelAPI) remove(w http.ResponseWriter, r *http.Request) {
	if err := chat.RequireUUID("labelId", chi.URLParam(r, "labelId")); err != nil {
		WriteError(w, r, err)
		return
	}
	labelID := chi.URLParam(r, "labelId")
	if err := h.chat.DeleteLabel(r.Context(), chi.URLParam(r, "sessionId"), labelID); err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": map[string]string{"labelId": labelID}})
}

func (h labelAPI) set(w http.ResponseWriter, r *http.Request) {
	if err := chat.RequireUUID("conversationId", chi.URLParam(r, "conversationId")); err != nil {
		WriteError(w, r, err)
		return
	}
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	ids, err := chat.ParseLabelIDs(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	dto, err := h.chat.SetConversationLabels(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "conversationId"), ids)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": dto})
}
