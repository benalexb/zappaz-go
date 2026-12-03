package httpapi

import (
	"context"
	"net/http"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/realtime"
	"github.com/benalexb/zappaz-go/internal/web"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Server is the HTTP application. Close stops sweeps and realtime sockets.
type Server struct {
	handler http.Handler
	stop    context.CancelFunc
	hub     *realtime.Hub
}

// New builds the router. The caller closes it on shutdown.
func New(cfg *config.Config, pool *pgxpool.Pool) *Server {
	ctx, cancel := context.WithCancel(context.Background())
	sessions := auth.New(pool, cfg, WriteError, ctx)
	hub := realtime.New(cfg, sessions, pool)
	_ = newLimiter(ctx)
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
	r.Handle("/api/auth/*", sessions)
	r.NotFound(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if web.Serve(w, r) {
			return
		}
		WriteError(w, r, apperr.New(http.StatusNotFound, apperr.CodeRouteNotFound, "Route not found"))
	}))
	r.MethodNotAllowed(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, r, apperr.New(http.StatusNotFound, apperr.CodeRouteNotFound, "Route not found"))
	}))
	return &Server{handler: stripSlash(r), stop: cancel, hub: hub}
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
