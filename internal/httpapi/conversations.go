package httpapi

import (
	"net/http"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/go-chi/chi/v5"
)

func mountConversations(r chi.Router, accounts *auth.Auth, lim *limiter, store *chat.Store, groups chat.GroupDirectory, older chat.OlderSource, secret string, storage config.MediaStorage) {
	h := conversationAPI{chat: store, groups: groups, older: older, secret: secret, media: storage}
	r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth).Get("/api/v1/session/{sessionId}/conversations", h.list)
	r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth).Post("/api/v1/session/{sessionId}/conversations", h.create)
	r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth).Get("/api/v1/session/{sessionId}/conversations/{conversationId}", h.one)
	r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth).Delete("/api/v1/session/{sessionId}/conversations/{conversationId}", h.remove)
	r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth).Post("/api/v1/session/{sessionId}/conversations/{conversationId}/read", h.read)
	r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth).Patch("/api/v1/session/{sessionId}/conversations/{conversationId}/read-state", h.readState)
	r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth).Get("/api/v1/session/{sessionId}/conversations/{conversationId}/messages", h.messages)
	r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth).Post("/api/v1/session/{sessionId}/conversations/{conversationId}/messages/older", h.olderMessages)
	r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth).Get("/api/v1/session/{sessionId}/conversations/{conversationId}/messages/{messageRecordId}", h.message)
	r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth).Get("/api/v1/session/{sessionId}/conversations/{conversationId}/media", h.mediaList)
	r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth).Get("/api/v1/session/{sessionId}/conversations/{conversationId}/members", h.members)
}

type conversationAPI struct {
	chat   *chat.Store
	groups chat.GroupDirectory
	older  chat.OlderSource
	secret string
	media  config.MediaStorage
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

func (h conversationAPI) members(w http.ResponseWriter, r *http.Request) {
	members, err := h.chat.ListMembers(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "conversationId"), h.groups)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": members})
}

func (h conversationAPI) create(w http.ResponseWriter, r *http.Request) {
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	input, err := chat.ParseCreateConversation(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	dto, created, err := h.chat.CreateConversation(r.Context(), chi.URLParam(r, "sessionId"), input)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]any{"status": "success", "data": dto})
}

func (h conversationAPI) remove(w http.ResponseWriter, r *http.Request) {
	if err := chat.RequireUUID("conversationId", chi.URLParam(r, "conversationId")); err != nil {
		WriteError(w, r, err)
		return
	}
	body, err := h.chat.DeleteConversation(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "conversationId"), h.media)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": map[string]string{
		"conversationId": body.ConversationID, "mediaCleanup": body.MediaCleanup,
	}})
}

func (h conversationAPI) read(w http.ResponseWriter, r *http.Request) {
	if err := chat.RequireUUID("conversationId", chi.URLParam(r, "conversationId")); err != nil {
		WriteError(w, r, err)
		return
	}
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	messageID, err := chat.ParseReadMessage(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	sessionID := chi.URLParam(r, "sessionId")
	conversationID := chi.URLParam(r, "conversationId")
	if err := h.chat.ReadConversation(r.Context(), sessionID, conversationID, messageID); err != nil {
		WriteError(w, r, err)
		return
	}
	dto, err := h.chat.GetConversation(r.Context(), sessionID, conversationID)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": dto})
}

func (h conversationAPI) readState(w http.ResponseWriter, r *http.Request) {
	if err := chat.RequireUUID("conversationId", chi.URLParam(r, "conversationId")); err != nil {
		WriteError(w, r, err)
		return
	}
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	read, err := chat.ParseReadState(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	sessionID := chi.URLParam(r, "sessionId")
	conversationID := chi.URLParam(r, "conversationId")
	if err := h.chat.SetReadState(r.Context(), sessionID, conversationID, read); err != nil {
		WriteError(w, r, err)
		return
	}
	dto, err := h.chat.GetConversation(r.Context(), sessionID, conversationID)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": dto})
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

func (h conversationAPI) mediaList(w http.ResponseWriter, r *http.Request) {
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
	writeJSON(w, http.StatusOK, body.Envelope())
}

func (h conversationAPI) olderMessages(w http.ResponseWriter, r *http.Request) {
	body, err := h.chat.FetchOlderMessages(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "conversationId"), h.older)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": body})
}
