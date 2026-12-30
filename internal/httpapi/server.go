package httpapi

import (
	"context"
	"net/http"

	"github.com/benalexb/zappaz-go/internal/ai"
	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/mcpserver"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/benalexb/zappaz-go/internal/openapi"
	"github.com/benalexb/zappaz-go/internal/realtime"
	sess "github.com/benalexb/zappaz-go/internal/sessions"
	"github.com/benalexb/zappaz-go/internal/waapi"
	"github.com/benalexb/zappaz-go/internal/web"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Server is the HTTP application. Close stops sweeps and realtime sockets.
type Server struct {
	handler http.Handler
	routes  *chi.Mux
	stop    context.CancelFunc
	hub     *realtime.Hub
}

// Option wires the session service and the WhatsApp runtime.
type Option func(*serverOptions)

type serverOptions struct {
	sessions  *sess.Service
	chat      *chat.Store
	realtime  realtime.Engine
	connected func(string) bool
	pictures  chat.AvatarPictures
	groups    chat.GroupDirectory
	older     chat.OlderSource
	sender    chat.Composer
	messages  *waapi.Handler
	media     *media.Service
	webhooks  webhookService
	retry     WebhookRetrier
	actions   WhatsAppActions
	mcp       mcpserver.Backend
	ai        *ai.Service
	uploads   *media.Uploads
}

// auth.Auth is the MCP gate. The check stays here because auth cannot import mcpserver.
var _ mcpserver.Gate = (*auth.Auth)(nil)

// WithSessions registers the session routes and the user-removal cleanup.
func WithSessions(svc *sess.Service) Option {
	return func(o *serverOptions) { o.sessions = svc }
}

// WithChat registers the chat routes and sends the stored changes to the realtime sockets.
func WithChat(store *chat.Store) Option {
	return func(o *serverOptions) { o.chat = store }
}

// WithRealtime connects chat.session.state and presence to the engine.
func WithRealtime(engine realtime.Engine) Option {
	return func(o *serverOptions) { o.realtime = engine }
}

// WithPictures refreshes contact avatars through the open WhatsApp session.
func WithPictures(pictures chat.AvatarPictures) Option {
	return func(o *serverOptions) { o.pictures = pictures }
}

// WithGroups lists the members of a group through the open WhatsApp session.
func WithGroups(groups chat.GroupDirectory) Option {
	return func(o *serverOptions) { o.groups = groups }
}

// WithOlderMessages asks the phone for older messages through the open WhatsApp session.
func WithOlderMessages(source chat.OlderSource) Option {
	return func(o *serverOptions) { o.older = source }
}

// WithSender registers chat text, media, edit and delete.
func WithSender(sender chat.Composer) Option {
	return func(o *serverOptions) { o.sender = sender }
}

// WithMessages registers the integration send, edit and delete routes.
func WithMessages(h waapi.Handler) Option {
	return func(o *serverOptions) { o.messages = &h }
}

// WithWebhooks registers session and global webhook routes.
func WithWebhooks(svc webhookService, retry WebhookRetrier) Option {
	return func(o *serverOptions) {
		o.webhooks = svc
		o.retry = retry
	}
}

// WithActions registers profile, group and privacy routes.
func WithActions(svc WhatsAppActions) Option {
	return func(o *serverOptions) { o.actions = svc }
}

// WithMCP registers POST /mcp. Host and origin run before the rate limit and the preset guard.
func WithMCP(backend mcpserver.Backend) Option {
	return func(o *serverOptions) { o.mcp = backend }
}

// WithAI registers the connections to AI providers.
func WithAI(svc *ai.Service) Option {
	return func(o *serverOptions) { o.ai = svc }
}

// WithUploads registers the route of the links that the MCP tool create_media_upload gives.
func WithUploads(uploads *media.Uploads) Option {
	return func(o *serverOptions) { o.uploads = uploads }
}

// WithMedia registers chat content, API binary and base64, and the size-limit route.
func WithMedia(svc *media.Service) Option {
	return func(o *serverOptions) { o.media = svc }
}

// WithConnected reports whether a session socket is open.
func WithConnected(fn func(string) bool) Option {
	return func(o *serverOptions) { o.connected = fn }
}

// New builds the router. The caller closes it on shutdown.
func New(cfg *config.Config, pool *pgxpool.Pool, opts ...Option) *Server {
	var opt serverOptions
	for _, o := range opts {
		o(&opt)
	}
	ctx, cancel := context.WithCancel(context.Background())
	accounts := auth.New(pool, cfg, WriteError, ctx)
	var hubOpts []realtime.Option
	if opt.realtime != nil {
		hubOpts = append(hubOpts, realtime.WithEngine(opt.realtime))
	}
	if opt.chat != nil {
		hubOpts = append(hubOpts, realtime.WithLoader(chatLoader{store: opt.chat}))
	}
	hub := realtime.New(cfg, accounts, pool, hubOpts...)
	if opt.connected != nil {
		accounts.Connected = opt.connected
	}
	if opt.sessions != nil {
		accounts.UseRemover(opt.sessions)
	}
	lim := newLimiter(ctx)
	r := chi.NewRouter()
	r.Use(
		recoverer,
		clientIP(cfg),
		securityHeaders(cfg),
		privateResponse,
		requestLimits(cfg),
		accessLog,
		cors(cfg),
	)
	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})
	r.Get("/api/ws", hub.ServeHTTP)
	r.Handle("/api/auth/*", accounts)
	r.With(lim.middleware).Post("/api/oauth/token", accounts.OAuthToken)
	mountDiscovery(r, cfg.AppURL)
	api := r.With(decodeParams)
	if opt.sessions != nil {
		mountSessions(api, accounts, lim, opt.sessions)
	}
	if opt.actions != nil {
		MountWhatsAppActions(api, accounts, lim, opt.actions, cfg.MediaMaxBase64Chars, cfg.MediaMaxFileSizeBytes)
	}
	if opt.mcp != nil {
		mountMCP(r, cfg, accounts, lim, opt.mcp)
	}
	if opt.uploads != nil {
		mountUploads(r, lim, opt.uploads)
	}
	if opt.chat != nil {
		mountConversations(api, accounts, lim, opt.chat, opt.groups, opt.older, cfg.ClientSecret, cfg.MediaStorage)
		mountLabels(api, accounts, lim, opt.chat)
		mountQuick(api, accounts, lim, opt.chat)
		mountAvatar(api, accounts, lim, opt.chat, opt.pictures)
		MountLibrary(api, accounts, lim, opt.chat, cfg.ClientSecret)
		MountContacts(api, accounts, lim, opt.chat, cfg.ClientSecret)
		MountAPIMessages(api, accounts, lim, opt.chat, cfg.ClientSecret)
		if opt.sender != nil {
			MountChatSend(api, accounts, lim, opt.chat, opt.sender, cfg.ClientSecret, cfg.MediaMaxFileSizeBytes, cfg.MediaMaxFileSizeMB, cfg.MediaMultipartBodyBytes)
		}
	}
	if opt.messages != nil {
		waapi.Mount(api, waGuards(accounts, lim), *opt.messages)
	}
	if opt.webhooks != nil {
		MountSessionWebhooks(api, accounts, lim, opt.webhooks, opt.retry)
		MountGlobalWebhooks(api, accounts, opt.webhooks)
	}
	MountMediaLimits(api, accounts, lim, cfg.MediaMaxFileSizeBytes, cfg.MediaMaxFileSizeMB)
	if opt.media != nil {
		MountMediaContent(api, accounts, lim, opt.media)
		mountDownload(r, lim, opt.media)
		if opt.chat != nil {
			waapi.MountMedia(api, chatGuards(accounts, lim), waapi.MediaHandler{Messages: opt.chat, Media: opt.media})
		}
	}
	if opt.ai != nil {
		mountAI(api, accounts, lim, opt.ai, cfg.AppURL)
		if opt.chat != nil {
			mountTranslation(api, accounts, lim, opt.ai, opt.chat)
		}
	}
	mountDocs(r, accounts, cfg)
	r.NotFound(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if web.Serve(w, r) {
			return
		}
		WriteError(w, r, apperr.New(http.StatusNotFound, apperr.CodeRouteNotFound, "Route not found"))
	}))
	r.MethodNotAllowed(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, r, apperr.New(http.StatusNotFound, apperr.CodeRouteNotFound, "Route not found"))
	}))
	return &Server{handler: stripSlash(r), routes: r, stop: cancel, hub: hub}
}

func mountDocs(r chi.Router, accounts *auth.Auth, cfg *config.Config) {
	h := openapi.NewHandler(cfg)
	authed := r.With(accounts.Authenticate, accounts.RequireRole("USER", "ADMIN"))
	authed.Get("/openapi.json", h.OpenAPI)
	authed.Get("/docs", func(w http.ResponseWriter, r *http.Request) {
		h.Docs(w, DocsNonce(r.Context()))
	})
}

func mountMCP(r chi.Router, cfg *config.Config, accounts *auth.Auth, lim *limiter, backend mcpserver.Backend) {
	handler := mcpserver.Handler(cfg.MediaRequestBodyBytes, backend)
	handler = mcpserver.RequireMcpAccess(cfg, accounts)(handler)
	handler = lim.middleware(handler)
	handler = mcpserver.CheckOrigin(cfg)(handler)
	handler = mcpserver.CheckHost(cfg)(handler)
	r.Handle("/mcp", handler)
}

func waGuards(accounts *auth.Auth, lim *limiter) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return lim.middleware(accounts.RequireSession(accounts.RequireSessionAuth(accounts.RequireEnabledSession(accounts.RequireConnectedSession(next)))))
	}
}

// chatGuards is rate, session, then session auth.
// Media reads stay available when the socket is down and the bytes are already stored.
func chatGuards(accounts *auth.Auth, lim *limiter) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return lim.middleware(accounts.RequireSession(accounts.RequireSessionAuth(next)))
	}
}

// ServeHTTP dispatches one request.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

// Close stops background sweeps.
func (s *Server) Close() {
	if s.hub != nil {
		s.hub.Close()
	}
	if s.stop != nil {
		s.stop()
	}
}
