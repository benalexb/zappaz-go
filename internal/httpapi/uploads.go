package httpapi

import (
	"errors"
	"io"
	"net/http"
	"syscall"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/go-chi/chi/v5"
)

// UploadPath comes before the token in the link that create_media_upload gives. It is under /api/, which every proxy
// that serves the app passes on.
const UploadPath = "/api/mcp/upload/"

// mountUploads takes the file of a link. The token in the path is the credential, so there is no other check.
func mountUploads(r chi.Router, lim *limiter, uploads *media.Uploads) {
	r.With(lim.middleware).Put(UploadPath+"{token}", func(w http.ResponseWriter, r *http.Request) {
		mimeType, size, err := uploads.Receive(chi.URLParam(r, "token"), r.ContentLength, r.Body)
		if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) {
			err = apperr.BadRequest("The upload ended before the whole file arrived. Send it again")
		}
		if err != nil {
			WriteError(w, r, bodyError(err))
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": map[string]any{"mimeType": mimeType, "size": size}})
	})
}
