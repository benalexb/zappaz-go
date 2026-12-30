package httpapi

import (
	"net/http"

	"github.com/benalexb/zappaz-go/internal/ai"
	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/go-chi/chi/v5"
)

// mountAI registers the routes outside /api/v1, because they are for the web interface and take no API key.
func mountAI(r chi.Router, accounts *auth.Auth, lim *limiter, svc *ai.Service, appURL string) {
	h := aiAPI{ai: svc, appURL: appURL}
	guard := r.With(lim.middleware, accounts.Authenticate, accounts.RequireRole("USER", "ADMIN"), accounts.RequireLogin)
	guard.Get("/api/ai/connections", h.list)
	guard.Post("/api/ai/connections", h.create)
	guard.Patch("/api/ai/connections/{connectionId}", h.update)
	guard.Delete("/api/ai/connections/{connectionId}", h.remove)
	guard.Post("/api/ai/connections/{connectionId}/test", h.test)
	guard.Post("/api/ai/openrouter/start", h.startSignIn)
	guard.Post("/api/ai/openrouter/finish", h.finishSignIn)
}

// mountTranslation registers what a user does with their AI provider in one chat.
func mountTranslation(r chi.Router, accounts *auth.Auth, lim *limiter, svc *ai.Service, store *chat.Store) {
	h := translationAPI{ai: svc, chat: store}
	guard := r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth, accounts.RequireLogin)
	guard.Get("/api/ai/session/{sessionId}/conversations/{conversationId}/settings", h.settings)
	guard.Patch("/api/ai/session/{sessionId}/conversations/{conversationId}/settings", h.changeSettings)
	guard.Post("/api/ai/session/{sessionId}/conversations/{conversationId}/translations", h.translate)
	guard.Post("/api/ai/session/{sessionId}/conversations/{conversationId}/draft", h.translateDraft)
	guard.Post("/api/ai/session/{sessionId}/conversations/{conversationId}/suggested-language", h.suggestLanguage)
	guard.Post("/api/ai/session/{sessionId}/conversations/{conversationId}/originals", h.originals)
	guard.Put("/api/ai/session/{sessionId}/conversations/{conversationId}/originals/{messageId}", h.keepOriginal)
	guard.Post("/api/ai/session/{sessionId}/conversations/{conversationId}/transcripts", h.transcripts)
	guard.Post("/api/ai/session/{sessionId}/conversations/{conversationId}/transcripts/{messageId}", h.transcribe)
}

type aiAPI struct {
	ai     *ai.Service
	appURL string
}

type translationAPI struct {
	ai   *ai.Service
	chat *chat.Store
}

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

// startSignIn has the page of the web interface that calls finishSignIn as the way back.
func (h aiAPI) startSignIn(w http.ResponseWriter, r *http.Request) {
	address, err := h.ai.StartSignIn(r.Context(), auth.PrincipalFrom(r.Context()).User.ID, h.appURL+"/account/openrouter")
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": map[string]string{"url": address}})
}

func (h aiAPI) finishSignIn(w http.ResponseWriter, r *http.Request) {
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	input, err := ai.ParseSignIn(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	saved, err := h.ai.FinishSignIn(r.Context(), auth.PrincipalFrom(r.Context()).User.ID, input)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"status": "success", "data": saved})
}

func (h translationAPI) settings(w http.ResponseWriter, r *http.Request) {
	conversationID, ok := h.conversation(w, r)
	if !ok {
		return
	}
	data, err := h.ai.SettingsOf(r.Context(), auth.PrincipalFrom(r.Context()).User.ID, conversationID)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": data})
}

func (h translationAPI) changeSettings(w http.ResponseWriter, r *http.Request) {
	conversationID, ok := h.conversation(w, r)
	if !ok {
		return
	}
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	input, err := ai.ParseSettings(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	data, err := h.ai.ChangeSettings(r.Context(), auth.PrincipalFrom(r.Context()).User.ID, chi.URLParam(r, "sessionId"), conversationID, input)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": data})
}

func (h translationAPI) translate(w http.ResponseWriter, r *http.Request) {
	conversationID, ok := h.conversation(w, r)
	if !ok {
		return
	}
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	input, err := ai.ParseTranslate(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	data, err := h.ai.Translate(r.Context(), auth.PrincipalFrom(r.Context()).User.ID, chi.URLParam(r, "sessionId"), conversationID, input)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": data})
}

func (h translationAPI) translateDraft(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.conversation(w, r); !ok {
		return
	}
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	input, err := ai.ParseDraft(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	text, err := h.ai.TranslateDraft(r.Context(), auth.PrincipalFrom(r.Context()).User.ID, input)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": map[string]*string{"text": text}})
}

func (h translationAPI) suggestLanguage(w http.ResponseWriter, r *http.Request) {
	conversationID, ok := h.conversation(w, r)
	if !ok {
		return
	}
	language, err := h.ai.SuggestLanguage(r.Context(), auth.PrincipalFrom(r.Context()).User.ID, chi.URLParam(r, "sessionId"), conversationID)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": map[string]*string{"language": language}})
}

func (h translationAPI) originals(w http.ResponseWriter, r *http.Request) {
	conversationID, ok := h.conversation(w, r)
	if !ok {
		return
	}
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	ids, err := ai.ParseStored(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	data, err := h.ai.Originals(r.Context(), auth.PrincipalFrom(r.Context()).User.ID, chi.URLParam(r, "sessionId"), conversationID, ids)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": data})
}

func (h translationAPI) keepOriginal(w http.ResponseWriter, r *http.Request) {
	conversationID, ok := h.conversation(w, r)
	if !ok {
		return
	}
	messageID := chi.URLParam(r, "messageId")
	if err := chat.RequireUUID("messageId", messageID); err != nil {
		WriteError(w, r, err)
		return
	}
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	text, err := ai.ParseOriginal(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	data, err := h.ai.KeepOriginal(r.Context(), auth.PrincipalFrom(r.Context()).User.ID, chi.URLParam(r, "sessionId"), conversationID, messageID, text)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": data})
}

func (h translationAPI) transcripts(w http.ResponseWriter, r *http.Request) {
	conversationID, ok := h.conversation(w, r)
	if !ok {
		return
	}
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	ids, err := ai.ParseStored(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	data, err := h.ai.Transcripts(r.Context(), auth.PrincipalFrom(r.Context()).User.ID, chi.URLParam(r, "sessionId"), conversationID, ids)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": data})
}

func (h translationAPI) transcribe(w http.ResponseWriter, r *http.Request) {
	conversationID, ok := h.conversation(w, r)
	if !ok {
		return
	}
	messageID := chi.URLParam(r, "messageId")
	if err := chat.RequireUUID("messageId", messageID); err != nil {
		WriteError(w, r, err)
		return
	}
	data, err := h.ai.Transcribe(r.Context(), auth.PrincipalFrom(r.Context()).User.ID, chi.URLParam(r, "sessionId"), conversationID, messageID)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "success", "data": data})
}

func (h translationAPI) conversation(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := chi.URLParam(r, "conversationId")
	if err := h.chat.RequireListed(r.Context(), chi.URLParam(r, "sessionId"), id); err != nil {
		WriteError(w, r, err)
		return "", false
	}
	return id, true
}

func connectionID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := chi.URLParam(r, "connectionId")
	if err := chat.RequireUUID("connectionId", id); err != nil {
		WriteError(w, r, err)
		return "", false
	}
	return id, true
}
