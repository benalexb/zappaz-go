package httpapi

import (
	"net/http"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/go-chi/chi/v5"
)

// MountAPIMessages registers the session message reads.
// Guards are the rate limit, then RequireSession, then RequireSessionAuth.
func MountAPIMessages(r chi.Router, accounts *auth.Auth, lim *limiter, store *chat.Store, secret string) {
	h := apiMessages{chat: store, secret: secret}
	guard := r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth)
	guard.Get("/api/v1/session/{sessionId}/messages", h.list)
	guard.Get("/api/v1/session/{sessionId}/messages/{messageId}", h.one)
}

type apiMessages struct {
	chat   *chat.Store
	secret string
}

func (h apiMessages) list(w http.ResponseWriter, r *http.Request) {
	query, err := chat.ParseAPIMessagesQuery(r.URL.Query())
	if err != nil {
		WriteError(w, r, err)
		return
	}
	body, err := h.chat.ListAPIMessages(r.Context(), chi.URLParam(r, "sessionId"), h.secret, query)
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

func (h apiMessages) one(w http.ResponseWriter, r *http.Request) {
	messageID := chi.URLParam(r, "messageId")
	// Params are validated before the query, matching GetMessageParamsSchema.parse then GetMessageQuerySchema.parse.
	if err := chat.ValidateAPIMessageID(messageID); err != nil {
		WriteError(w, r, err)
		return
	}
	filters, err := chat.ParseAPIMessageLookup(r.URL.Query())
	if err != nil {
		WriteError(w, r, err)
		return
	}
	body, err := h.chat.GetAPIMessage(r.Context(), chi.URLParam(r, "sessionId"), messageID, filters)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": body})
}
