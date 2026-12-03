package httpapi

import (
	"net/http"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/go-chi/chi/v5"
)

func mountAvatar(r chi.Router, accounts *auth.Auth, lim *limiter, store *chat.Store, pictures chat.AvatarPictures) {
	h := avatarAPI{chat: store, pictures: pictures}
	r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth).Post("/api/v1/session/{sessionId}/contacts/{contactId}/avatar", h.refresh)
}

type avatarAPI struct {
	chat     *chat.Store
	pictures chat.AvatarPictures
}

func (h avatarAPI) refresh(w http.ResponseWriter, r *http.Request) {
	if err := chat.RequireUUID("contactId", chi.URLParam(r, "contactId")); err != nil {
		WriteError(w, r, err)
		return
	}
	dto, err := h.chat.RefreshAvatar(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "contactId"), h.pictures)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": dto})
}
