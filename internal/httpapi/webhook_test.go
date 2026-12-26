package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/webhooks"
	"github.com/go-chi/chi/v5"
)

func TestWebhookRoutesMounted(t *testing.T) {
	pool := testdb.New(t)
	fake := &webhookFake{}
	srv := New(sessionTestConfig(), pool, WithWebhooks(fake, fake))
	t.Cleanup(srv.Close)
	anon := sessionCall(t, srv, http.MethodGet, "/admin/webhook", "", nil, "")
	if anon.Code == http.StatusNotFound {
		t.Fatalf("admin webhook route is not mounted: %d %s", anon.Code, anon.Body)
	}
	if anon.Code != http.StatusUnauthorized {
		t.Fatalf("anon %d %s", anon.Code, anon.Body)
	}
}

func TestWebhookRoutes(t *testing.T) {
	pool := testdb.New(t)
	cfg := sessionTestConfig()
	ctx, cancel := context.WithCancel(context.Background())
	accounts := auth.New(pool, cfg, WriteError, ctx)
	fake := &webhookFake{}
	r := chi.NewRouter()
	r.Handle("/api/auth/*", accounts)
	MountSessionWebhooks(r, accounts, newLimiter(ctx), fake, fake)
	MountGlobalWebhooks(r, accounts, fake)
	srv := &Server{handler: stripSlash(r), stop: cancel}
	t.Cleanup(srv.Close)

	insertAccount(t, pool, "webhook-user@example.com", "password1", "USER")
	insertAccount(t, pool, "webhook-admin@example.com", "password1", "ADMIN")
	user := sessionSignIn(t, srv, "webhook-user@example.com")
	admin := sessionSignIn(t, srv, "webhook-admin@example.com")
	userID := accountID(t, pool, "webhook-user@example.com")
	enabled := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: userID})
	disabled := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: userID})
	if _, err := pool.Exec(context.Background(), `UPDATE wa_sessions SET enabled = false WHERE id = $1`, disabled.ID); err != nil {
		t.Fatal(err)
	}

	anon := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+enabled.ID+"/webhook", "", nil, "")
	if anon.Code != http.StatusUnauthorized {
		t.Fatalf("anon %d %s", anon.Code, anon.Body)
	}
	off := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+disabled.ID+"/webhook", "", user, "")
	if off.Code != http.StatusBadRequest || !strings.Contains(off.Body.String(), "Session not enabled") {
		t.Fatalf("disabled %d %s", off.Code, off.Body)
	}
	if fake.listPage != "" || fake.created {
		t.Fatal("rejected request reached the service")
	}

	listed := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+enabled.ID+"/webhook", "", user, "")
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"status":"success"`) || !strings.Contains(listed.Body.String(), `"data":[]`) || !strings.Contains(listed.Body.String(), `"page":"1"`) || !strings.Contains(listed.Body.String(), `"pageSize":"100"`) || !strings.Contains(listed.Body.String(), `"total":0`) {
		t.Fatalf("list %d %s", listed.Code, listed.Body)
	}
	if fake.listSession != enabled.ID || fake.listPage != "1" || fake.listSize != "100" {
		t.Fatalf("list query %+v", fake)
	}
	paged := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+enabled.ID+"/webhook?page=2&pageSize=10", "", user, "")
	if paged.Code != http.StatusOK || fake.listPage != "2" || fake.listSize != "10" {
		t.Fatalf("page %d %s fake %s %s", paged.Code, paged.Body, fake.listPage, fake.listSize)
	}
	// The service takes larger pages for MCP, so the route has to apply the limit itself.
	far := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+enabled.ID+"/webhook?page=10001", "", user, "")
	if far.Code != http.StatusBadRequest || fake.listPage != "2" {
		t.Fatalf("page over the limit %d %s fake %s", far.Code, far.Body, fake.listPage)
	}

	body := `{"url":"https://example.com/hook","displayName":"Entregas","events":{"call":true,"nope":true},"enabled":true,"secret":"s3cret","headers":{"X-Trace":"1"}}`
	created := sessionCall(t, srv, http.MethodPost, "/api/v1/session/"+enabled.ID+"/webhook", body, user, "")
	if created.Code != http.StatusCreated || !strings.Contains(created.Body.String(), `"status":"success"`) {
		t.Fatalf("create %d %s", created.Code, created.Body)
	}
	if !fake.created || fake.createSession != enabled.ID || fake.create.URL != "https://example.com/hook" || !fake.create.Enabled {
		t.Fatalf("create input %+v", fake.create)
	}
	if fake.create.Secret == nil || *fake.create.Secret != "s3cret" {
		t.Fatalf("secret %#v", fake.create.Secret)
	}
	if fake.create.DisplayName == nil || *fake.create.DisplayName != "Entregas" {
		t.Fatalf("name %#v", fake.create.DisplayName)
	}
	if _, stripped := fake.create.Events["nope"]; stripped || !fake.create.Events["call"] || fake.create.Events["messages.send"] || len(fake.create.Events) != 26 {
		t.Fatalf("events %#v", fake.create.Events)
	}
	if fake.create.Headers["X-Trace"] != "1" || len(fake.create.Headers) != 1 {
		t.Fatalf("headers %#v", fake.create.Headers)
	}

	headerIssues := func(method, path, headers string, want ...apperr.Issue) {
		t.Helper()
		fake.created, fake.updated = false, false
		res := sessionCall(t, srv, method, "/api/v1/session/"+enabled.ID+path, `{"url":"https://example.com/hook","events":{},"headers":{`+headers+`}}`, user, "")
		if res.Code != http.StatusBadRequest || fake.created || fake.updated {
			t.Fatalf("headers %d %s", res.Code, res.Body)
		}
		sameActionIssues(t, res.Body.String(), want)
	}
	wrong := func(n int) string {
		fields := make([]string, n)
		for i := range fields {
			fields[i] = fmt.Sprintf(`"X-%d":"a\n"`, i)
		}
		return strings.Join(fields, ",")
	}
	limit := apperr.Issue{Path: "headers", Code: "custom", Message: "At most 20 headers; transport and webhook secret headers cannot be overridden"}
	for method, path := range map[string]string{http.MethodPost: "/webhook", http.MethodPut: "/webhook/wh-1"} {
		headerIssues(method, path, `"X-B":5,"X-A":"a\n","X-Ok":"1","bad name":"1"`,
			apperr.Issue{Path: "headers.X-A", Code: "custom", Message: "invalid webhook header value"},
			apperr.Issue{Path: "headers.X-B", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
			apperr.Issue{Path: "headers.bad name", Code: "custom", Message: "invalid webhook header name"},
		)
		headerIssues(method, path, `"Host":"x"`, limit)
		headerIssues(method, path, wrong(21), limit)
		headerIssues(method, path, wrong(5000), limit)
	}

	updated := sessionCall(t, srv, http.MethodPut, "/api/v1/session/"+enabled.ID+"/webhook/wh-1", `{"secret":null,"displayName":""}`, user, "")
	if updated.Code != http.StatusOK || !strings.Contains(updated.Body.String(), `"status":"success"`) {
		t.Fatalf("update %d %s", updated.Code, updated.Body)
	}
	if !fake.updated || !fake.update.SecretSet || fake.update.Secret != nil {
		t.Fatalf("secret set %#v %+v", fake.update.Secret, fake.update)
	}
	if fake.update.DisplayName == nil || *fake.update.DisplayName != "" {
		t.Fatalf("empty name %#v", fake.update.DisplayName)
	}
	if fake.update.HeadersSet || fake.update.URL != nil || fake.update.Enabled != nil || fake.update.Events != nil {
		t.Fatalf("omitted fields %+v", fake.update)
	}

	logs := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+enabled.ID+"/webhook/wh-1/logs", "", user, "")
	start, end := defaultLogDates()
	if logs.Code != http.StatusOK || !strings.Contains(logs.Body.String(), `"status":"success"`) || !strings.Contains(logs.Body.String(), `"page":"1"`) {
		t.Fatalf("logs %d %s", logs.Code, logs.Body)
	}
	if fake.logQuery.Start != start || fake.logQuery.End != end || fake.logQuery.Event != nil || fake.logQuery.Status != nil || fake.logQuery.Page != "1" || fake.logQuery.PageSize != "100" {
		t.Fatalf("log query %+v want %s %s", fake.logQuery, start, end)
	}
	filtered := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+enabled.ID+"/webhook/wh-1/logs?event=call&status=200&page=3&pageSize=5&startDate=yesterday&endDate=today", "", user, "")
	if filtered.Code != http.StatusOK || fake.logQuery.Start != "yesterday" || fake.logQuery.End != "today" || fake.logQuery.Page != "3" || fake.logQuery.PageSize != "5" {
		t.Fatalf("filtered %d %s %+v", filtered.Code, filtered.Body, fake.logQuery)
	}
	if fake.logQuery.Event == nil || *fake.logQuery.Event != "call" || fake.logQuery.Status == nil || *fake.logQuery.Status != "200" {
		t.Fatalf("filters %+v", fake.logQuery)
	}

	one := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+enabled.ID+"/webhook/wh-1/logs/log-1", "", user, "")
	if one.Code != http.StatusOK {
		t.Fatalf("log %d %s", one.Code, one.Body)
	}
	var bare map[string]json.RawMessage
	if err := json.Unmarshal(one.Body.Bytes(), &bare); err != nil {
		t.Fatal(err)
	}
	if _, wrapped := bare["status"]; wrapped || string(bare["id"]) != `"log-1"` {
		t.Fatalf("bare %s", one.Body)
	}

	retried := sessionCall(t, srv, http.MethodPost, "/api/v1/session/"+enabled.ID+"/webhook/wh-1/logs/log-1/retry", "", user, "")
	if retried.Code != http.StatusOK || !fake.retried || fake.retrySession != enabled.ID || fake.retryWebhook != "wh-1" || fake.retryLog != "log-1" {
		t.Fatalf("retry %d %s %+v", retried.Code, retried.Body, fake)
	}
	var wrapped struct {
		Status string          `json:"status"`
		Data   webhooks.LogDTO `json:"data"`
	}
	if err := json.Unmarshal(retried.Body.Bytes(), &wrapped); err != nil || wrapped.Status != "success" || wrapped.Data.ID != "retried" {
		t.Fatalf("retry body %s %v", retried.Body, err)
	}

	denied := sessionCall(t, srv, http.MethodGet, "/admin/webhook", "", user, "")
	if denied.Code != http.StatusForbidden {
		t.Fatalf("user global %d %s", denied.Code, denied.Body)
	}
	globals := sessionCall(t, srv, http.MethodGet, "/admin/webhook", "", admin, "")
	if globals.Code != http.StatusOK || !strings.HasPrefix(strings.TrimSpace(globals.Body.String()), "[") {
		t.Fatalf("global %d %s", globals.Code, globals.Body)
	}
	var rows []webhooks.GlobalDTO
	if err := json.Unmarshal(globals.Body.Bytes(), &rows); err != nil || len(rows) != 1 || rows[0].ID != "g1" || rows[0].URL != "https://example.com/global" {
		t.Fatalf("global rows %s %v", globals.Body, err)
	}
}

type webhookFake struct {
	listSession   string
	listPage      string
	listSize      string
	created       bool
	createSession string
	create        webhooks.CreateInput
	updated       bool
	update        webhooks.UpdateInput
	logQuery      webhooks.LogQuery
	retried       bool
	retrySession  string
	retryWebhook  string
	retryLog      string
}

func (f *webhookFake) List(_ context.Context, sessionID, page, pageSize string) (webhooks.Page[webhooks.WebhookDTO], error) {
	f.listSession = sessionID
	f.listPage = page
	f.listSize = pageSize
	return webhooks.Page[webhooks.WebhookDTO]{Data: []webhooks.WebhookDTO{}, Page: page, PageSize: pageSize}, nil
}

func (f *webhookFake) Get(_ context.Context, sessionID, webhookID string) (webhooks.WebhookDTO, error) {
	return webhooks.WebhookDTO{ID: webhookID, SessionID: sessionID, Headers: map[string]string{}, Events: map[string]bool{}}, nil
}

func (f *webhookFake) Create(_ context.Context, sessionID string, in webhooks.CreateInput) (webhooks.WebhookDTO, error) {
	f.created = true
	f.createSession = sessionID
	f.create = in
	return webhooks.WebhookDTO{
		ID: "wh-1", URL: in.URL, Enabled: in.Enabled, CreatedAt: "2026-01-02T03:04:05.000Z",
		Events: in.Events, SessionID: sessionID, Headers: in.Headers, DisplayName: in.DisplayName, Secret: in.Secret,
	}, nil
}

func (f *webhookFake) Update(_ context.Context, _, _ string, in webhooks.UpdateInput) (webhooks.WebhookDTO, error) {
	f.updated = true
	f.update = in
	return webhooks.WebhookDTO{ID: "wh-1", URL: "https://example.com/hook", Headers: map[string]string{}, Events: map[string]bool{}}, nil
}

func (f *webhookFake) Delete(context.Context, string, string) error { return nil }

func (f *webhookFake) Logs(_ context.Context, _, _ string, q webhooks.LogQuery) (webhooks.Page[webhooks.LogDTO], error) {
	f.logQuery = q
	return webhooks.Page[webhooks.LogDTO]{Data: []webhooks.LogDTO{}, Page: q.Page, PageSize: q.PageSize}, nil
}

func (f *webhookFake) Log(_ context.Context, _, webhookID, logID string) (webhooks.LogDTO, error) {
	return webhooks.LogDTO{
		ID: logID, WebhookID: webhookID, CreatedAt: "2026-01-02T03:04:05.000Z",
		Response: json.RawMessage(`{"status":200,"data":null,"headers":null}`),
		Payload:  json.RawMessage(`null`),
	}, nil
}

func (f *webhookFake) ListGlobal(context.Context) ([]webhooks.GlobalDTO, error) {
	return []webhooks.GlobalDTO{{
		ID: "g1", URL: "https://example.com/global", Enabled: true, CreatedAt: "2026-01-02T03:04:05.000Z",
		Events: map[string]bool{}, Headers: map[string]string{},
	}}, nil
}

func (f *webhookFake) CreateGlobal(context.Context, webhooks.CreateInput) (webhooks.GlobalDTO, error) {
	return webhooks.GlobalDTO{}, nil
}

func (f *webhookFake) UpdateGlobal(context.Context, string, webhooks.UpdateInput) (webhooks.GlobalDTO, error) {
	return webhooks.GlobalDTO{}, nil
}

func (f *webhookFake) DeleteGlobal(context.Context, string) error { return nil }

func (f *webhookFake) Retry(_ context.Context, sessionID, webhookID, logID string) (webhooks.LogDTO, error) {
	f.retried = true
	f.retrySession = sessionID
	f.retryWebhook = webhookID
	f.retryLog = logID
	return webhooks.LogDTO{ID: "retried", WebhookID: webhookID, CreatedAt: "2026-01-02T03:04:05.000Z"}, nil
}
