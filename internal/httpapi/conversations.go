package httpapi

import (
	"net/http"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/go-chi/chi/v5"
)

func mountConversations(r chi.Router, accounts *auth.Auth, lim *limiter, store *chat.Store, secret string) {
	h := conversationAPI{chat: store, secret: secret}
	r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth).Get("/api/v1/session/{sessionId}/conversations", h.list)
	r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth).Get("/api/v1/session/{sessionId}/conversations/{conversationId}", h.one)
	r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth).Get("/api/v1/session/{sessionId}/conversations/{conversationId}/messages", h.messages)
	r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth).Get("/api/v1/session/{sessionId}/conversations/{conversationId}/messages/{messageRecordId}", h.message)
	r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth).Get("/api/v1/session/{sessionId}/conversations/{conversationId}/media", h.media)
}

type conversationAPI struct {
	chat   *chat.Store
	secret string
}

func (h conversationAPI) list(w http.ResponseWriter, r *http.Request) {
	query, err := chat.ParseConversationQuery(r.URL.Query())
	if err != nil {
		WriteError(w, r, err)
		return
	}
	body, err := h.chat.ListConversations(r.Context(), chi.URLParam(r, "sessionId"), h.secret, query)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	if body.Data == nil {
		body.Data = []chat.ConversationDTO{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "success",
		"data":   body.Data,
		"page":   map[string]any{"hasMore": body.HasMore, "nextCursor": body.NextCursor},
	})
}

func (h conversationAPI) one(w http.ResponseWriter, r *http.Request) {
	body, err := h.chat.GetConversation(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "conversationId"))
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": body})
}

func (h conversationAPI) message(w http.ResponseWriter, r *http.Request) {
	body, err := h.chat.GetMessage(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "conversationId"), chi.URLParam(r, "messageRecordId"))
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": body})
}

func (h conversationAPI) media(w http.ResponseWriter, r *http.Request) {
	if err := chat.RequireUUID("conversationId", chi.URLParam(r, "conversationId")); err != nil {
		WriteError(w, r, err)
		return
	}
	query, err := chat.ParseMediaQuery(r.URL.Query())
	if err != nil {
		WriteError(w, r, err)
		return
	}
	body, err := h.chat.ListMedia(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "conversationId"), h.secret, query)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	if body.Data == nil {
		body.Data = []chat.MediaItemDTO{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "success",
		"data":   body.Data,
		"count":  body.Count,
		"page":   map[string]any{"hasMore": body.HasMore, "nextCursor": body.NextCursor},
	})
}

func (h conversationAPI) messages(w http.ResponseWriter, r *http.Request) {
	query, err := chat.ParseMessageQuery(r.URL.Query())
	if err != nil {
		WriteError(w, r, err)
		return
	}
	body, err := h.chat.ListMessages(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "conversationId"), h.secret, query)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	if body.Data == nil {
		body.Data = []chat.MessageDTO{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "success",
		"data":       body.Data,
		"page":       map[string]any{"hasMore": body.HasMore, "nextCursor": body.NextCursor},
		"boundaries": map[string]any{"first": body.First, "last": body.Last},
	})
}
