package httpapi

import (
	"fmt"
	"net/http"

	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/go-chi/chi/v5"
)

// DownloadPath is followed by the token of a link from media.Service.CreateDownload.
const DownloadPath = "/api/mcp/download/"

// mountDownload registers the links that MCP gives out. The token is the only credential. There is no HEAD: it would
// have to use up a download, or tell whether a token is right without counting.
func mountDownload(r chi.Router, lim *limiter, svc *media.Service) {
	r.With(lim.middleware).Get(DownloadPath+"{token}", func(w http.ResponseWriter, r *http.Request) {
		file, err := svc.RetrieveDownload(r.Context(), chi.URLParam(r, "token"))
		if err != nil {
			WriteError(w, r, err)
			return
		}
		serveFile(w, r, file)
	})
}

// serveFile answers with a retrieved file and releases it.
func serveFile(w http.ResponseWriter, r *http.Request, file *media.File) {
	defer file.Release()
	obj, err := file.Open(r.Context())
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
