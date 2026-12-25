package openapi

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/config"
)

// openapi.json is written by hand. TestDocumentMatchesCapture holds its
// structure to the zappaz-lite capture (§21.2).
//
//go:embed openapi.json
var raw []byte

//go:embed scalar.html.tmpl
var scalarTemplate string

// Scalar 1.86.1 is the pinned docs bundle (§21.4).
// SRI is sha384 of that exact jsDelivr file.
const (
	ScalarVersion = "1.86.1"
	ScalarSRI     = "sha384-v1p/+OBXCeOjkLrNN8uhg7ZOlv9i0cnHZzvLyo2n6tk/P+xsqdL3Lqj89PT3V1Ly"
)

var scalarPage = template.Must(template.New("docs").Parse(scalarTemplate))

const luxonLayout = "2006-01-02T15:04:05.000-07:00"

// Handler serves the OpenAPI document and the Scalar page.
// Media placeholders are filled once, when the handler is built.
type Handler struct {
	media []byte
}

// NewHandler fills the media-size placeholders from cfg.
func NewHandler(cfg *config.Config) *Handler {
	mb := strconv.Itoa(cfg.MediaMaxFileSizeMB)
	multi := strconv.Itoa(cfg.MediaMaxFileSizeMB + 1)
	replacer := strings.NewReplacer(
		"__MEDIA_MAX_MB__", mb,
		"__MEDIA_MULTIPART_MB__", multi,
	)
	return &Handler{media: []byte(replacer.Replace(string(raw)))}
}

// Document fills every runtime placeholder for now.
// Dates use the server's local zone. Luxon prints a numeric offset, never Z.
func Document(now time.Time, cfg *config.Config) []byte {
	return NewHandler(cfg).document(now)
}

func (h *Handler) document(now time.Time) []byte {
	start, end := dateWindow(now)
	out := bytes.ReplaceAll(h.media, []byte("__DEFAULT_START_DATE__"), []byte(start))
	return bytes.ReplaceAll(out, []byte("__DEFAULT_END_DATE__"), []byte(end))
}

// dateWindow is local midnight 30 days before now through 23:59:59.999 today.
func dateWindow(now time.Time) (string, string) {
	local := now.In(time.Local)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)
	start := today.AddDate(0, 0, -30)
	end := time.Date(local.Year(), local.Month(), local.Day(), 23, 59, 59, int(999*time.Millisecond), time.Local)
	return start.Format(luxonLayout), end.Format(luxonLayout)
}

// OpenAPI writes GET /openapi.json.
func (h *Handler) OpenAPI(w http.ResponseWriter, _ *http.Request) {
	writeBody(w, "application/json", h.document(clock.Now()))
}

// Docs writes GET /docs. nonce is the request CSP nonce.
func (h *Handler) Docs(w http.ResponseWriter, nonce string) {
	body, err := Render(h.document(clock.Now()), nonce)
	if err != nil {
		slog.Error("docs page", "err", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	writeBody(w, "text/html; charset=UTF-8", body)
}

func writeBody(w http.ResponseWriter, contentType string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

type docsPage struct {
	Nonce         string
	ScalarVersion string
	SRI           string
	Config        template.JS
}

type scalarClient struct {
	TargetKey string `json:"targetKey"`
	ClientKey string `json:"clientKey"`
}

type scalarConfig struct {
	Integration        string          `json:"_integration"`
	Content            json.RawMessage `json:"content"`
	ShowDeveloperTools string          `json:"showDeveloperTools"`
	DefaultHTTPClient  scalarClient    `json:"defaultHttpClient"`
	WithDefaultFonts   bool            `json:"withDefaultFonts"`
	ProxyURL           string          `json:"proxyUrl"`
	Theme              string          `json:"theme"`
}

// Render builds the Scalar page. doc is the OpenAPI JSON.
// json.Marshal does not escape a RawMessage, so <, > and & are escaped first.
func Render(doc []byte, nonce string) ([]byte, error) {
	payload, err := json.Marshal(scalarConfig{
		Integration:        "hono",
		Content:            json.RawMessage(escapeHTML(doc)),
		ShowDeveloperTools: "never",
		DefaultHTTPClient:  scalarClient{TargetKey: "shell", ClientKey: "curl"},
		WithDefaultFonts:   false,
		ProxyURL:           "",
		Theme:              "default",
	})
	if err != nil {
		return nil, fmt.Errorf("docs config: %w", err)
	}
	var buf bytes.Buffer
	err = scalarPage.Execute(&buf, docsPage{
		Nonce:         nonce,
		ScalarVersion: ScalarVersion,
		SRI:           ScalarSRI,
		Config:        template.JS(payload), //nolint:gosec // G203: escapeHTML rewrote <, > and & before this JSON is inserted
	})
	if err != nil {
		return nil, fmt.Errorf("docs page: %w", err)
	}
	return buf.Bytes(), nil
}

func escapeHTML(b []byte) []byte {
	b = bytes.ReplaceAll(b, []byte("&"), []byte(`\u0026`))
	b = bytes.ReplaceAll(b, []byte("<"), []byte(`\u003c`))
	return bytes.ReplaceAll(b, []byte(">"), []byte(`\u003e`))
}
