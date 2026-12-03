package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/limits"
	"github.com/benalexb/zappaz-go/internal/sessions"
	"github.com/go-chi/chi/v5"
)

func mountSessions(r chi.Router, accounts *auth.Auth, lim *limiter, svc *sessions.Service) {
	h := sessionAPI{auth: accounts, svc: svc}
	admin := accounts.RequireRole("ADMIN")
	both := accounts.RequireRole("ADMIN", "USER")
	r.With(accounts.Authenticate, admin).Get("/admin/session", h.list)
	r.With(accounts.Authenticate, admin).Post("/admin/session", h.create)
	r.With(accounts.Authenticate, admin).Get("/admin/session/{sessionId}", h.get)
	r.With(lim.middleware, accounts.Authenticate, admin, accounts.RequireSession).Put("/admin/session/{sessionId}", h.update)
	r.With(lim.middleware, accounts.Authenticate, admin, accounts.RequireSession).Delete("/admin/session/{sessionId}/remove", h.remove)
	r.With(accounts.Authenticate, admin).Put("/admin/session/{sessionId}/archive", h.archive)
	r.With(accounts.Authenticate, admin).Put("/admin/session/{sessionId}/un-archive", h.unarchive)
	r.With(accounts.Authenticate, admin).Get("/admin/session/{sessionId}/send-message-history", h.history)
	r.With(accounts.Authenticate, both).Get("/api/v1/session", h.list)
	r.With(accounts.Authenticate, both).Post("/api/v1/session", h.create)
	r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth).Get("/api/v1/session/{sessionId}", h.get)
	r.With(lim.middleware, accounts.Authenticate, both, accounts.RequireSession, accounts.RequireSessionAuth).Put("/api/v1/session/{sessionId}", h.update)
	r.With(lim.middleware, accounts.Authenticate, both, accounts.RequireSession, accounts.RequireSessionAuth).Delete("/api/v1/session/{sessionId}/remove", h.remove)
	r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth, accounts.RequireEnabledSession).Post("/api/v1/session/{sessionId}/connect", h.connect)
	r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth, accounts.RequireEnabledSession).Put("/api/v1/session/{sessionId}/logout", h.logout)
	r.With(lim.middleware, accounts.Authenticate, both, accounts.RequireSession, accounts.RequireSessionAuth).Get("/api/v1/session/{sessionId}/send-message-history", h.history)
}

type sessionAPI struct {
	auth *auth.Auth
	svc  *sessions.Service
}

func (h sessionAPI) list(w http.ResponseWriter, r *http.Request) {
	caller, ok := h.caller(w, r)
	if !ok {
		return
	}
	query, err := sessions.ParseList(r.URL.Query(), r.URL.Query().Has)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	body, err := h.svc.List(r.Context(), caller, query)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, body)
}

func (h sessionAPI) get(w http.ResponseWriter, r *http.Request) {
	body, err := h.svc.Get(r.Context(), chi.URLParam(r, "sessionId"))
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, body)
}

func (h sessionAPI) create(w http.ResponseWriter, r *http.Request) {
	caller, ok := h.caller(w, r)
	if !ok {
		return
	}
	payload, ok := readJSON(w, r)
	if !ok {
		return
	}
	body, err := h.svc.Create(r.Context(), caller, payload)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, body)
}

func (h sessionAPI) update(w http.ResponseWriter, r *http.Request) {
	caller, ok := h.caller(w, r)
	if !ok {
		return
	}
	payload, ok := readJSON(w, r)
	if !ok {
		return
	}
	body, err := h.svc.Update(r.Context(), caller, chi.URLParam(r, "sessionId"), payload)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, body)
}

func (h sessionAPI) connect(w http.ResponseWriter, r *http.Request) {
	body, err := h.svc.Connect(r.Context(), chi.URLParam(r, "sessionId"))
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, body)
}

func (h sessionAPI) logout(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "sessionId")
	if err := h.svc.Logout(r.Context(), id); err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "success", "message": "Session logged out: " + id})
}

func (h sessionAPI) archive(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "sessionId")
	if err := h.svc.Archive(r.Context(), id); err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "success", "message": "Session archived: " + id})
}

func (h sessionAPI) unarchive(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "sessionId")
	if err := h.svc.Unarchive(r.Context(), id); err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "success", "message": "Session un-archived: " + id})
}

func (h sessionAPI) remove(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "sessionId")
	if err := h.svc.Remove(r.Context(), id); err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "success", "message": "Session removed: " + id})
}

func (h sessionAPI) history(w http.ResponseWriter, r *http.Request) {
	body, err := h.svc.History(r.Context(), chi.URLParam(r, "sessionId"), r.URL.Query(), r.URL.Query().Has)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, body)
}

func (h sessionAPI) caller(w http.ResponseWriter, r *http.Request) (sessions.Caller, bool) {
	p := auth.PrincipalFrom(r.Context())
	if p == nil || h.svc == nil {
		WriteError(w, r, apperr.Unauthorized("Invalid user"))
		return sessions.Caller{}, false
	}
	caller := sessions.Caller{UserID: p.User.ID, Role: p.User.Role}
	if p.Scope != nil && p.Scope.Kind == "session" {
		caller.ScopeSession = p.Scope.SessionID
	}
	return caller, true
}

func readJSON(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	dec := json.NewDecoder(r.Body)
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		if errors.Is(err, io.EOF) {
			WriteError(w, r, apperr.BadRequest("Invalid JSON"))
			return nil, false
		}
		if errors.Is(err, limits.ErrBodyTooLarge) || errors.Is(err, limits.ErrBodyTimeout) || errors.Is(err, limits.ErrCapacity) {
			WriteError(w, r, bodyError(err))
			return nil, false
		}
		WriteError(w, r, apperr.BadRequest("Invalid JSON"))
		return nil, false
	}
	obj, ok := v.(map[string]any)
	if !ok {
		WriteError(w, r, apperr.BadRequest("Invalid JSON"))
		return nil, false
	}
	return obj, true
}
