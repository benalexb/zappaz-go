package httpapi

import (
	"net/http"

	"github.com/benalexb/zappaz-go/internal/ai"
	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/go-chi/chi/v5"
)

// mountAI registers the routes outside /api/v1, because they are for the web interface and take no API key.
func mountAI(r chi.Router, accounts *auth.Auth, lim *limiter, svc *ai.Service) {
	h := aiAPI{ai: svc}
	guard := r.With(lim.middleware, accounts.Authenticate, accounts.RequireRole("USER", "ADMIN"), accounts.RequireLogin)
	guard.Get("/api/ai/connections", h.list)
	guard.Post("/api/ai/connections", h.create)
	guard.Patch("/api/ai/connections/{connectionId}", h.update)
	guard.Delete("/api/ai/connections/{connectionId}", h.remove)
	guard.Post("/api/ai/connections/{connectionId}/test", h.test)
}

type aiAPI struct{ ai *ai.Service }

func (h aiAPI) list(w http.ResponseWriter, r *http.Request) {
	data, err := h.ai.List(r.Context(), auth.PrincipalFrom(r.Context()).User.ID)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": data})
}

func (h aiAPI) create(w http.ResponseWriter, r *http.Request) {
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	input, err := ai.ParseNew(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	saved, err := h.ai.Create(r.Context(), auth.PrincipalFrom(r.Context()).User.ID, input)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"status": "success", "data": saved})
}

func (h aiAPI) update(w http.ResponseWriter, r *http.Request) {
	id, ok := connectionID(w, r)
	if !ok {
		return
	}
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	input, err := ai.ParseChanges(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	saved, err := h.ai.Update(r.Context(), auth.PrincipalFrom(r.Context()).User.ID, id, input)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": saved})
}

func (h aiAPI) remove(w http.ResponseWriter, r *http.Request) {
	id, ok := connectionID(w, r)
	if !ok {
		return
	}
	if err := h.ai.Delete(r.Context(), auth.PrincipalFrom(r.Context()).User.ID, id); err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": map[string]string{"connectionId": id}})
}

func (h aiAPI) test(w http.ResponseWriter, r *http.Request) {
	id, ok := connectionID(w, r)
	if !ok {
		return
	}
	if err := h.ai.Test(r.Context(), auth.PrincipalFrom(r.Context()).User.ID, id); err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": map[string]string{"connectionId": id}})
}

func connectionID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := chi.URLParam(r, "connectionId")
	if err := chat.RequireUUID("connectionId", id); err != nil {
		WriteError(w, r, err)
		return "", false
	}
	return id, true
}
