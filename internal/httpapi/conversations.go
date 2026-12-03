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
