package httpapi

import (
	"net/http"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/go-chi/chi/v5"
)

// MountContacts registers list, save, update and unsave behind the session guards.
func MountContacts(r chi.Router, accounts *auth.Auth, lim *limiter, store *chat.Store, secret string) {
	h := contactAPI{chat: store, secret: secret}
	guard := r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth)
	guard.Get("/api/v1/session/{sessionId}/contacts", h.list)
	guard.Post("/api/v1/session/{sessionId}/contacts", h.save)
	guard.Put("/api/v1/session/{sessionId}/contacts/{contactId}", h.saveExisting)
	guard.Patch("/api/v1/session/{sessionId}/contacts/{contactId}", h.update)
	guard.Delete("/api/v1/session/{sessionId}/contacts/{contactId}", h.remove)
}

type contactAPI struct {
	chat   *chat.Store
	secret string
}

func (h contactAPI) list(w http.ResponseWriter, r *http.Request) {
	query, err := chat.ParseContactQuery(r.URL.Query())
	if err != nil {
		WriteError(w, r, err)
		return
	}
	body, err := h.chat.ListContacts(r.Context(), chi.URLParam(r, "sessionId"), h.secret, query)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	if body.Data == nil {
		body.Data = []chat.ContactDTO{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "success",
		"data":   body.Data,
		"page":   map[string]any{"hasMore": body.HasMore, "nextCursor": body.NextCursor},
	})
}

func (h contactAPI) save(w http.ResponseWriter, r *http.Request) {
	raw, ok := readJSON(w, r)
	if !ok {
		return
	}
	input, err := chat.ParseSaveContact(raw)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	data, err := h.chat.SaveContact(r.Context(), chi.URLParam(r, "sessionId"), input)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"status": "success", "data": data})
}

func (h contactAPI) update(w http.ResponseWriter, r *http.Request) {
	contactID, ok := contactPathID(w, r)
	if !ok {
		return
	}
	input, ok := readUpdate(w, r)
	if !ok {
		return
	}
	data, err := h.chat.UpdateContact(r.Context(), chi.URLParam(r, "sessionId"), contactID, input)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": data})
}

func (h contactAPI) saveExisting(w http.ResponseWriter, r *http.Request) {
	contactID, ok := contactPathID(w, r)
	if !ok {
		return
	}
	input, ok := readUpdate(w, r)
	if !ok {
		return
	}
	data, err := h.chat.SaveExistingContact(r.Context(), chi.URLParam(r, "sessionId"), contactID, input)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": data})
}

func (h contactAPI) remove(w http.ResponseWriter, r *http.Request) {
	contactID, ok := contactPathID(w, r)
	if !ok {
		return
	}
	data, err := h.chat.DeleteContact(r.Context(), chi.URLParam(r, "sessionId"), contactID)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": data})
}

func contactPathID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := chi.URLParam(r, "contactId")
	if err := chat.RequireUUID("contactId", id); err != nil {
		WriteError(w, r, err)
		return "", false
	}
	return id, true
}

func readUpdate(w http.ResponseWriter, r *http.Request) (chat.UpdateContactInput, bool) {
	raw, ok := readJSON(w, r)
	if !ok {
		return chat.UpdateContactInput{}, false
	}
	input, err := chat.ParseUpdateContact(raw)
	if err != nil {
		WriteError(w, r, err)
		return chat.UpdateContactInput{}, false
	}
	return input, true
}
