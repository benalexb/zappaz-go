package httpapi

import (
	"net/http"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/go-chi/chi/v5"
)

// MountLibrary registers GET /api/v1/session/{sessionId}/library.
func MountLibrary(r chi.Router, accounts *auth.Auth, lim *limiter, store *chat.Store, secret string) {
	h := libraryAPI{chat: store, secret: secret}
	r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth).Get("/api/v1/session/{sessionId}/library", h.list)
}

type libraryAPI struct {
	chat   *chat.Store
	secret string
}

func (h libraryAPI) list(w http.ResponseWriter, r *http.Request) {
	query, err := chat.ParseLibraryQuery(r.URL.Query())
	if err != nil {
		WriteError(w, r, err)
		return
	}
	body, err := h.chat.ListLibrary(r.Context(), chi.URLParam(r, "sessionId"), h.secret, query)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	if body.Data == nil {
		body.Data = []chat.LibraryEntryDTO{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "success",
		"data":   body.Data,
		"count":  body.Count,
		"page":   map[string]any{"hasMore": body.HasMore, "nextCursor": body.NextCursor},
	})
}
