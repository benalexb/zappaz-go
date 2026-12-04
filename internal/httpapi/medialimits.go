package httpapi

import (
	"net/http"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/go-chi/chi/v5"
)

type mediaLimitsResponse struct {
	Status string          `json:"status"`
	Data   mediaLimitsData `json:"data"`
}

type mediaLimitsData struct {
	MaxFileSizeBytes int64 `json:"maxFileSizeBytes"`
	MaxFileSizeMb    int   `json:"maxFileSizeMb"`
}

// MountMediaLimits registers GET /api/v1/media/limits.
// The sizes are arguments because this route does not load configuration.
func MountMediaLimits(r chi.Router, accounts *auth.Auth, lim *limiter, maxBytes int64, maxMB int) {
	// Rate runs first so anonymous traffic still counts, then auth, then user or admin.
	both := accounts.RequireRole("USER", "ADMIN")
	r.With(lim.middleware, accounts.Authenticate, both).Get("/api/v1/media/limits", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, mediaLimitsResponse{
			Status: "success",
			Data: mediaLimitsData{
				MaxFileSizeBytes: maxBytes,
				MaxFileSizeMb:    maxMB,
			},
		})
	})
}
