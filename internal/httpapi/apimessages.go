package httpapi

import (
	"net/http"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/go-chi/chi/v5"
)

// MountAPIMessages registers the session message reads, private and group.
// Guards are the rate limit, then RequireSession, then RequireSessionAuth.
// The other group routes are in MountWhatsAppActions and need an open socket.
// The group history reads only the database, so it is here.
func MountAPIMessages(r chi.Router, accounts *auth.Auth, lim *limiter, store *chat.Store, secret string) {
	h := apiMessages{chat: store, secret: secret}
	guard := r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth)
	guard.Get("/api/v1/session/{sessionId}/messages", h.list)
	guard.Get("/api/v1/session/{sessionId}/messages/{messageId}", h.one)
	guard.Get("/api/v1/session/{sessionId}/group/{jid}/messages", h.group)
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
	writeJSON(w, http.StatusOK, body.Envelope())
}

func (h apiMessages) group(w http.ResponseWriter, r *http.Request) {
	jid := chi.URLParam(r, "jid")
	if err := chat.RequireGroupJID(jid); err != nil {
		WriteError(w, r, err)
		return
	}
	query, err := chat.ParseMessageQuery(r.URL.Query())
	if err != nil {
		WriteError(w, r, err)
		return
	}
	body, err := h.chat.ListGroupMessages(r.Context(), chi.URLParam(r, "sessionId"), jid, h.secret, query)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, body.Envelope())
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
