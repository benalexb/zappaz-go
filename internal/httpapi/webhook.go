package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/outbound"
	"github.com/benalexb/zappaz-go/internal/webhooks"
	"github.com/go-chi/chi/v5"
)

// These mirror the store DTOs so this package compiles before internal/webhooks exports them.
// Field names match webhooks.Page, WebhookDTO, GlobalDTO, CreateInput, UpdateInput, and LogQuery.

type webhookPage[T any] struct {
	Data     []T    `json:"data"`
	Page     string `json:"page"`
	PageSize string `json:"pageSize"`
	Total    int    `json:"total"`
}

type webhookDTO struct {
	ID          string            `json:"id"`
	URL         string            `json:"url"`
	Enabled     bool              `json:"enabled"`
	CreatedAt   string            `json:"createdAt"`
	Events      map[string]bool   `json:"events"`
	SessionID   string            `json:"waSessionId"`
	Headers     map[string]string `json:"headers"`
	DisplayName *string           `json:"displayName"`
	Secret      *string           `json:"secret"`
}

type globalWebhookDTO struct {
	ID        string            `json:"id"`
	URL       string            `json:"url"`
	Enabled   bool              `json:"enabled"`
	Events    map[string]bool   `json:"events"`
	CreatedAt string            `json:"createdAt"`
	Headers   map[string]string `json:"headers"`
	Secret    *string           `json:"secret"`
}

type webhookCreate struct {
	URL         string
	DisplayName *string
	Events      map[string]bool
	Enabled     bool
	Secret      *string
	Headers     map[string]string
}

type webhookUpdate struct {
	URL         *string
	DisplayName *string
	Events      map[string]bool
	Enabled     *bool
	Secret      *string
	SecretSet   bool
	Headers     map[string]string
	HeadersSet  bool
}

type webhookLogQuery struct {
	Event    *string
	Status   *string
	Page     string
	PageSize string
	Start    string
	End      string
}

type webhookService interface {
	List(ctx context.Context, sessionID, page, pageSize string) (webhookPage[webhookDTO], error)
	Get(ctx context.Context, sessionID, webhookID string) (webhookDTO, error)
	Create(ctx context.Context, sessionID string, in webhookCreate) (webhookDTO, error)
	Update(ctx context.Context, sessionID, webhookID string, in webhookUpdate) (webhookDTO, error)
	Delete(ctx context.Context, sessionID, webhookID string) error
	Logs(ctx context.Context, sessionID, webhookID string, q webhookLogQuery) (webhookPage[webhooks.LogDTO], error)
	Log(ctx context.Context, sessionID, webhookID, logID string) (webhooks.LogDTO, error)
	ListGlobal(ctx context.Context) ([]globalWebhookDTO, error)
	CreateGlobal(ctx context.Context, in webhookCreate) (globalWebhookDTO, error)
	UpdateGlobal(ctx context.Context, webhookID string, in webhookUpdate) (globalWebhookDTO, error)
	DeleteGlobal(ctx context.Context, webhookID string) error
}

// WebhookRetrier replays one stored delivery outside the queue.
type WebhookRetrier interface {
	Retry(ctx context.Context, sessionID, webhookID, logID string) (webhooks.LogDTO, error)
}

// MountSessionWebhooks registers the session webhook routes.
// Guards are rate, session, session auth, then enabled session.
func MountSessionWebhooks(r chi.Router, accounts *auth.Auth, lim *limiter, svc webhookService, retry WebhookRetrier) {
	h := webhookAPI{svc: svc, retrier: retry}
	guard := r.With(lim.middleware, accounts.RequireSession, accounts.RequireSessionAuth, accounts.RequireEnabledSession)
	guard.Get("/api/v1/session/{sessionId}/webhook", h.list)
	guard.Post("/api/v1/session/{sessionId}/webhook", h.create)
	guard.Get("/api/v1/session/{sessionId}/webhook/{webhookId}", h.get)
	guard.Put("/api/v1/session/{sessionId}/webhook/{webhookId}", h.update)
	guard.Delete("/api/v1/session/{sessionId}/webhook/{webhookId}", h.remove)
	guard.Get("/api/v1/session/{sessionId}/webhook/{webhookId}/logs", h.logs)
	guard.Get("/api/v1/session/{sessionId}/webhook/{webhookId}/logs/{logId}", h.log)
	guard.Post("/api/v1/session/{sessionId}/webhook/{webhookId}/logs/{logId}/retry", h.retry)
}

// MountGlobalWebhooks registers the admin webhook routes.
// Guards are authentication, then the admin role.
func MountGlobalWebhooks(r chi.Router, accounts *auth.Auth, svc webhookService) {
	h := webhookAPI{svc: svc}
	admin := r.With(accounts.Authenticate, accounts.RequireRole("ADMIN"))
	admin.Get("/admin/webhook", h.listGlobal)
	admin.Post("/admin/webhook", h.createGlobal)
	admin.Put("/admin/webhook/{webhookId}", h.updateGlobal)
	admin.Delete("/admin/webhook/{webhookId}", h.removeGlobal)
}

type webhookAPI struct {
	svc     webhookService
	retrier WebhookRetrier
}

func (h webhookAPI) list(w http.ResponseWriter, r *http.Request) {
	page, pageSize, issues := queryPage(r.URL.Query())
	if len(issues) > 0 {
		WriteError(w, r, invalidRequest(issues))
		return
	}
	body, err := h.svc.List(r.Context(), chi.URLParam(r, "sessionId"), page, pageSize)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writePage(w, body.Data, body.Page, body.PageSize, body.Total)
}

func (h webhookAPI) create(w http.ResponseWriter, r *http.Request) {
	payload, ok := readJSON(w, r)
	if !ok {
		return
	}
	in, err := parseWebhookCreate(payload, false)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	dto, err := h.svc.Create(r.Context(), chi.URLParam(r, "sessionId"), in)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeData(w, http.StatusCreated, dto)
}

func (h webhookAPI) get(w http.ResponseWriter, r *http.Request) {
	dto, err := h.svc.Get(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "webhookId"))
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, dto)
}

func (h webhookAPI) update(w http.ResponseWriter, r *http.Request) {
	payload, ok := readJSON(w, r)
	if !ok {
		return
	}
	in, err := parseWebhookUpdate(payload, false)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	dto, err := h.svc.Update(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "webhookId"), in)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, dto)
}

func (h webhookAPI) remove(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.Delete(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "webhookId")); err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "success", "message": "Webhook deleted"})
}

func (h webhookAPI) logs(w http.ResponseWriter, r *http.Request) {
	query, issues := logQuery(r.URL.Query())
	if len(issues) > 0 {
		WriteError(w, r, invalidRequest(issues))
		return
	}
	body, err := h.svc.Logs(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "webhookId"), query)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writePage(w, body.Data, body.Page, body.PageSize, body.Total)
}

func (h webhookAPI) log(w http.ResponseWriter, r *http.Request) {
	dto, err := h.svc.Log(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "webhookId"), chi.URLParam(r, "logId"))
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (h webhookAPI) retry(w http.ResponseWriter, r *http.Request) {
	dto, err := h.retrier.Retry(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "webhookId"), chi.URLParam(r, "logId"))
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, dto)
}

func (h webhookAPI) listGlobal(w http.ResponseWriter, r *http.Request) {
	data, err := h.svc.ListGlobal(r.Context())
	if err != nil {
		WriteError(w, r, err)
		return
	}
	if data == nil {
		data = []globalWebhookDTO{}
	}
	writeJSON(w, http.StatusOK, data)
}

func (h webhookAPI) createGlobal(w http.ResponseWriter, r *http.Request) {
	payload, ok := readJSON(w, r)
	if !ok {
		return
	}
	in, err := parseWebhookCreate(payload, true)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	dto, err := h.svc.CreateGlobal(r.Context(), in)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeData(w, http.StatusCreated, dto)
}

func (h webhookAPI) updateGlobal(w http.ResponseWriter, r *http.Request) {
	payload, ok := readJSON(w, r)
	if !ok {
		return
	}
	in, err := parseWebhookUpdate(payload, true)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	dto, err := h.svc.UpdateGlobal(r.Context(), chi.URLParam(r, "webhookId"), in)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, dto)
}

func (h webhookAPI) removeGlobal(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.DeleteGlobal(r.Context(), chi.URLParam(r, "webhookId")); err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "success", "message": "Global webhook deleted"})
}

func writeData(w http.ResponseWriter, status int, data any) {
	writeJSON(w, status, map[string]any{"status": "success", "data": data})
}

func writePage[T any](w http.ResponseWriter, data []T, page, pageSize string, total int) {
	if data == nil {
		data = []T{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "success",
		"data":     data,
		"page":     page,
		"pageSize": pageSize,
		"total":    total,
	})
}

func queryPage(q url.Values) (string, string, []apperr.Issue) {
	var issues []apperr.Issue
	pageRaw, pagePresent := queryValue(q, "page")
	page, _, err := webhooks.ParsePage(pageRaw, pagePresent)
	if err != nil {
		issues = append(issues, fieldIssue("page", err))
	}
	sizeRaw, sizePresent := queryValue(q, "pageSize")
	size, _, err := webhooks.ParsePageSize(sizeRaw, sizePresent)
	if err != nil {
		issues = append(issues, fieldIssue("pageSize", err))
	}
	return page, size, issues
}

func queryValue(q url.Values, key string) (string, bool) {
	if !q.Has(key) {
		return "", false
	}
	return q.Get(key), true
}

func logQuery(q url.Values) (webhookLogQuery, []apperr.Issue) {
	page, pageSize, issues := queryPage(q)
	if len(issues) > 0 {
		return webhookLogQuery{}, issues
	}
	start, end := defaultLogDates()
	if q.Has("startDate") {
		start = q.Get("startDate")
	}
	if q.Has("endDate") {
		end = q.Get("endDate")
	}
	query := webhookLogQuery{Page: page, PageSize: pageSize, Start: start, End: end}
	if q.Has("event") {
		value := q.Get("event")
		query.Event = &value
	}
	if q.Has("status") {
		value := q.Get("status")
		query.Status = &value
	}
	return query, nil
}

// Luxon computed the window in the process local zone. Docker runs UTC, so time.Local matches that.
func defaultLogDates() (string, string) {
	now := clock.Now().In(time.Local)
	shifted := now.AddDate(0, 0, -30)
	start := time.Date(shifted.Year(), shifted.Month(), shifted.Day(), 0, 0, 0, 0, time.Local)
	end := time.Date(now.Year(), now.Month(), now.Day(), 23, 59, 59, int(time.Millisecond*999), time.Local)
	const layout = "2006-01-02T15:04:05.000Z07:00"
	return start.Format(layout), end.Format(layout)
}

func parseWebhookCreate(body map[string]any, global bool) (webhookCreate, error) {
	var issues []apperr.Issue
	var in webhookCreate
	rawURL, urlIssues := takeURL(body, true)
	issues = append(issues, urlIssues...)
	if rawURL != nil {
		in.URL = *rawURL
	}
	if !global {
		name, nameIssues := takeDisplayName(body)
		issues = append(issues, nameIssues...)
		in.DisplayName = name
	}
	events, _, eventIssues := takeEvents(body, true)
	issues = append(issues, eventIssues...)
	in.Events = events
	enabled, enabledIssues := takeEnabled(body)
	issues = append(issues, enabledIssues...)
	if enabled != nil {
		in.Enabled = *enabled
	}
	secret, _, secretIssues := takeSecret(body)
	issues = append(issues, secretIssues...)
	in.Secret = secret
	headers, _, headerIssues := takeHeaders(body, true)
	issues = append(issues, headerIssues...)
	if len(headerIssues) == 0 {
		if headers == nil {
			headers = map[string]string{}
		}
		in.Headers = headers
	}
	if err := invalidRequest(issues); err != nil {
		return webhookCreate{}, err
	}
	return in, nil
}

func parseWebhookUpdate(body map[string]any, global bool) (webhookUpdate, error) {
	var issues []apperr.Issue
	var in webhookUpdate
	rawURL, urlIssues := takeURL(body, false)
	issues = append(issues, urlIssues...)
	in.URL = rawURL
	if !global {
		// An empty display name is still passed so the store can ignore it.
		name, nameIssues := takeDisplayName(body)
		issues = append(issues, nameIssues...)
		in.DisplayName = name
	}
	events, eventsSet, eventIssues := takeEvents(body, false)
	issues = append(issues, eventIssues...)
	if eventsSet {
		in.Events = events
	}
	enabled, enabledIssues := takeEnabled(body)
	issues = append(issues, enabledIssues...)
	in.Enabled = enabled
	// SecretSet distinguishes an omitted secret from JSON null, which removes it.
	secret, secretSet, secretIssues := takeSecret(body)
	issues = append(issues, secretIssues...)
	in.Secret = secret
	in.SecretSet = secretSet && len(secretIssues) == 0
	headers, headersSet, headerIssues := takeHeaders(body, false)
	issues = append(issues, headerIssues...)
	in.Headers = headers
	in.HeadersSet = headersSet && len(headerIssues) == 0
	if err := invalidRequest(issues); err != nil {
		return webhookUpdate{}, err
	}
	return in, nil
}

func takeURL(body map[string]any, required bool) (*string, []apperr.Issue) {
	raw, ok := body["url"]
	if !ok && !required {
		return nil, nil
	}
	if !ok {
		return nil, []apperr.Issue{typeIssue("url", "string", "undefined")}
	}
	if raw == nil {
		return nil, []apperr.Issue{typeIssue("url", "string", "null")}
	}
	value, ok := raw.(string)
	if !ok {
		return nil, []apperr.Issue{typeIssue("url", "string", received(raw))}
	}
	if err := outbound.OutboundURL(value); err != nil {
		return nil, []apperr.Issue{fieldIssue("url", err)}
	}
	return &value, nil
}

func takeDisplayName(body map[string]any) (*string, []apperr.Issue) {
	raw, ok := body["displayName"]
	if !ok {
		return nil, nil
	}
	if raw == nil {
		return nil, []apperr.Issue{typeIssue("displayName", "string", "null")}
	}
	value, ok := raw.(string)
	if !ok {
		return nil, []apperr.Issue{typeIssue("displayName", "string", received(raw))}
	}
	return &value, nil
}

func takeEnabled(body map[string]any) (*bool, []apperr.Issue) {
	raw, ok := body["enabled"]
	if !ok {
		return nil, nil
	}
	if raw == nil {
		return nil, []apperr.Issue{typeIssue("enabled", "boolean", "null")}
	}
	value, ok := raw.(bool)
	if !ok {
		return nil, []apperr.Issue{typeIssue("enabled", "boolean", received(raw))}
	}
	return &value, nil
}

func takeSecret(body map[string]any) (*string, bool, []apperr.Issue) {
	raw, ok := body["secret"]
	if !ok {
		return nil, false, nil
	}
	if raw == nil {
		if err := webhooks.ValidateSecret(nil); err != nil {
			return nil, true, []apperr.Issue{fieldIssue("secret", err)}
		}
		return nil, true, nil
	}
	value, ok := raw.(string)
	if !ok {
		return nil, true, []apperr.Issue{typeIssue("secret", "string", received(raw))}
	}
	if err := webhooks.ValidateSecret(&value); err != nil {
		return nil, true, []apperr.Issue{fieldIssue("secret", err)}
	}
	return &value, true, nil
}

func takeHeaders(body map[string]any, defaultEmpty bool) (map[string]string, bool, []apperr.Issue) {
	raw, ok := body["headers"]
	if !ok && defaultEmpty {
		empty := map[string]string{}
		if err := webhooks.ValidateHeaders(empty); err != nil {
			return nil, true, []apperr.Issue{fieldIssue("headers", err)}
		}
		return empty, true, nil
	}
	if !ok {
		return nil, false, nil
	}
	if raw == nil && defaultEmpty {
		return nil, true, []apperr.Issue{typeIssue("headers", "object", "null")}
	}
	if raw == nil {
		if err := webhooks.ValidateHeaders(nil); err != nil {
			return nil, true, []apperr.Issue{fieldIssue("headers", err)}
		}
		return nil, true, nil
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, true, []apperr.Issue{typeIssue("headers", "object", received(raw))}
	}
	keys := make([]string, 0, len(obj))
	for key := range obj {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	headers := make(map[string]string, len(obj))
	var issues []apperr.Issue
	for _, key := range keys {
		value, isString := obj[key].(string)
		if !isString {
			issues = append(issues, typeIssue("headers."+key, "string", received(obj[key])))
			continue
		}
		headers[key] = value
	}
	if len(issues) > 0 {
		return nil, true, issues
	}
	if err := webhooks.ValidateHeaders(headers); err != nil {
		return nil, true, []apperr.Issue{fieldIssue("headers", err)}
	}
	return headers, true, nil
}

func takeEvents(body map[string]any, required bool) (map[string]bool, bool, []apperr.Issue) {
	raw, ok := body["events"]
	if !ok && !required {
		return nil, false, nil
	}
	if !ok {
		return nil, false, []apperr.Issue{typeIssue("events", "object", "undefined")}
	}
	if raw == nil {
		return nil, false, []apperr.Issue{typeIssue("events", "object", "null")}
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, false, []apperr.Issue{typeIssue("events", "object", received(raw))}
	}
	encoded, err := json.Marshal(obj)
	if err != nil {
		return nil, false, []apperr.Issue{fieldIssue("events", err)}
	}
	events, err := webhooks.NormalizeEvents(encoded)
	if err != nil {
		return nil, false, []apperr.Issue{fieldIssue("events", err)}
	}
	return events, true, nil
}

func invalidRequest(issues []apperr.Issue) error {
	if len(issues) == 0 {
		return nil
	}
	return &apperr.Error{
		Status:  http.StatusBadRequest,
		Code:    apperr.CodeValidationError,
		Message: "Invalid request data",
		Issues:  issues,
	}
}

func fieldIssue(path string, err error) apperr.Issue {
	code := "custom"
	var schema *outbound.SchemaError
	if errors.As(err, &schema) && schema.Code != "" {
		code = schema.Code
	}
	return apperr.Issue{Path: path, Code: code, Message: err.Error()}
}

func typeIssue(path, expect, got string) apperr.Issue {
	return apperr.Issue{
		Path:    path,
		Code:    "invalid_type",
		Message: "Invalid input: expected " + expect + ", received " + got,
	}
}

func received(raw any) string {
	switch raw.(type) {
	case string:
		return "string"
	case bool:
		return "boolean"
	case json.Number, float64, int, int64:
		return "number"
	case map[string]any:
		return "object"
	case []any:
		return "array"
	default:
		return "object"
	}
}
