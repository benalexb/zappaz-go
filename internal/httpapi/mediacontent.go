package httpapi

import (
	"fmt"
	"net/http"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// MountMediaContent registers the private chat media content route.
// Guards are the rate limit, then the session, then session auth.
// A disabled or disconnected session is a 409 from Retrieve, and only when the bytes are not already stored.
// chi will not answer HEAD for a GET route, so this route lives on a router whose GetHead runs before matching.
func MountMediaContent(r chi.Router, accounts *auth.Auth, lim *limiter, media *media.Service) {
	h := mediaContentAPI{media: media}
	const path = "/api/v1/session/{sessionId}/conversations/{conversationId}/media/{mediaId}/content"
	r.Route(path, func(sub chi.Router) {
		sub.Use(middleware.GetHead)
		guard := sub.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth)
		guard.Get("/", h.content)
		guard.Head("/", h.content)
	})
}

type mediaContentAPI struct {
	media *media.Service
}

func (h mediaContentAPI) content(w http.ResponseWriter, r *http.Request) {
	file, err := h.media.Retrieve(
		r.Context(),
		chi.URLParam(r, "sessionId"),
		chi.URLParam(r, "conversationId"),
		chi.URLParam(r, "mediaId"),
		true,
	)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	defer file.Release()
	obj, err := file.Open()
	if err != nil {
		WriteError(w, r, fmt.Errorf("open media content: %w", err))
		return
	}
	defer func() { _ = obj.Close() }()
	mimeType := ""
	if file.MimeType != nil {
		mimeType = *file.MimeType
	}
	fileName := ""
	if file.FileName != nil {
		fileName = *file.FileName
	}
	media.ServeMedia(w, r, obj, file.Size, mimeType, fileName)
}
