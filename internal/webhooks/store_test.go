package webhooks

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestStore(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	svc := &Service{Pool: pool}

	_, err := svc.Create(ctx, "missing", CreateInput{URL: "https://example.com/h"})
	mustApp(t, err, 404, "Session not found")

	bad := "has space"
	_, err = svc.Create(ctx, session.ID, CreateInput{URL: "https://example.com/h", Secret: &bad})
	if !errors.Is(err, errSecret) {
		t.Fatal(err)
	}

	name := "Nome"
	secret := "old"
	created, err := svc.Create(ctx, session.ID, CreateInput{
		URL: "https://example.com/old", DisplayName: &name,
		Events: map[string]bool{"call": true, "nope": true}, Enabled: true,
		Secret: &secret, Headers: map[string]string{"X-Trace": "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, parseErr := uuid.Parse(created.ID); parseErr != nil || uuid.MustParse(created.ID).Version() != 7 {
		t.Fatalf("id %s", created.ID)
	}
	if _, parseErr := time.Parse(stampLayout, created.CreatedAt); parseErr != nil {
		t.Fatal(created.CreatedAt)
	}
	if created.SessionID != session.ID || !created.Enabled || created.DisplayName == nil || *created.DisplayName != "Nome" {
		t.Fatalf("%+v", created)
	}
	if created.Secret == nil || *created.Secret != "old" || created.Headers[SecretHeader] != "" || created.Headers["X-Trace"] != "1" {
		t.Fatalf("headers %#v secret %v", created.Headers, created.Secret)
	}
	if _, ok := created.Headers[SecretHeader]; ok {
		t.Fatal(created.Headers)
	}
	if len(created.Events) != 26 || !created.Events["call"] || created.Events["nope"] || created.Events["messages.send"] {
		t.Fatalf("%v", created.Events)
	}
	if got := storedSecret(t, pool, false, created.ID); got == nil || *got != "old" {
		t.Fatalf("stored %v", got)
	}
	got, err := svc.Get(ctx, session.ID, created.ID)
	if err != nil || got.Secret == nil || *got.Secret != "old" {
		t.Fatal(err, got.Secret)
	}
	other := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	_, err = svc.Get(ctx, other.ID, created.ID)
	mustApp(t, err, 404, "Webhook not found")
	_, err = svc.Get(ctx, session.ID, "missing")
	mustApp(t, err, 404, "Webhook not found")

	empty := ""
	updated, err := svc.Update(ctx, session.ID, created.ID, UpdateInput{URL: &empty, DisplayName: &empty})
	if err != nil {
		t.Fatal(err)
	}
	if updated.URL != "https://example.com/old" || updated.DisplayName == nil || *updated.DisplayName != "Nome" {
		t.Fatalf("empty patch %+v", updated)
	}
	if updated.Secret == nil || *updated.Secret != "old" {
		t.Fatal(updated.Secret)
	}

	next := "new-secret"
	updated, err = svc.Update(ctx, session.ID, created.ID, UpdateInput{SecretSet: true, Secret: &next})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Secret == nil || *updated.Secret != "new-secret" || updated.Headers["X-Trace"] != "1" {
		t.Fatalf("%#v %v", updated.Headers, updated.Secret)
	}
	if _, ok := updated.Headers[SecretHeader]; ok {
		t.Fatal(updated.Headers)
	}
	if got := storedSecret(t, pool, false, created.ID); got == nil || *got != "new-secret" {
		t.Fatalf("stored %v", got)
	}

	updated, err = svc.Update(ctx, session.ID, created.ID, UpdateInput{SecretSet: true})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Secret != nil || updated.Headers["X-Trace"] != "1" {
		t.Fatalf("removed %#v %v", updated.Headers, updated.Secret)
	}
	if got := storedSecret(t, pool, false, created.ID); got != nil {
		t.Fatal(*got)
	}
	updated, err = svc.Update(ctx, session.ID, created.ID, UpdateInput{SecretSet: true, Secret: &empty})
	if err != nil || updated.Secret != nil {
		t.Fatal(err, updated.Secret)
	}

	again := "again"
	updated, err = svc.Update(ctx, session.ID, created.ID, UpdateInput{
		HeadersSet: true, Headers: map[string]string{"X-Other": "2"}, SecretSet: true, Secret: &again,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Headers["X-Other"] != "2" || updated.Headers["X-Trace"] != "" || updated.Secret == nil || *updated.Secret != "again" {
		t.Fatalf("%#v %v", updated.Headers, updated.Secret)
	}

	renamed := "Outro"
	newURL := "https://example.com/new"
	off := false
	updated, err = svc.Update(ctx, session.ID, created.ID, UpdateInput{
		URL: &newURL, DisplayName: &renamed, Enabled: &off, Events: map[string]bool{"messages.send": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.URL != newURL || updated.DisplayName == nil || *updated.DisplayName != "Outro" || updated.Enabled {
		t.Fatalf("%+v", updated)
	}
	if updated.Secret == nil || *updated.Secret != "again" || !updated.Events["messages.send"] || updated.Events["call"] {
		t.Fatalf("events %v secret %v", updated.Events, updated.Secret)
	}
	if len(updated.Events) != 26 {
		t.Fatal(len(updated.Events))
	}

	_, err = svc.Update(ctx, session.ID, "missing", UpdateInput{URL: &newURL})
	mustApp(t, err, 404, "Webhook not found")
	_, err = svc.List(ctx, session.ID, "0", "10")
	if !errors.Is(err, errPage) {
		t.Fatal(err)
	}
	_, err = svc.List(ctx, session.ID, "1", "0")
	if !errors.Is(err, errPageSize) {
		t.Fatal(err)
	}

	if _, err := svc.Create(ctx, session.ID, CreateInput{URL: "https://example.com/b"}); err != nil {
		t.Fatal(err)
	}
	third, err := svc.Create(ctx, session.ID, CreateInput{URL: "https://example.com/c"})
	if err != nil {
		t.Fatal(err)
	}
	listed, err := svc.List(ctx, session.ID, "1", "2")
	if err != nil {
		t.Fatal(err)
	}
	if listed.Page != "1" || listed.PageSize != "2" || listed.Total != 3 || len(listed.Data) != 2 {
		t.Fatalf("%+v", listed)
	}
	if listed.Data[0].CreatedAt > listed.Data[1].CreatedAt {
		t.Fatal(listed.Data[0].CreatedAt, listed.Data[1].CreatedAt)
	}
	if listed.Data[0].CreatedAt == listed.Data[1].CreatedAt && listed.Data[0].ID > listed.Data[1].ID {
		t.Fatal(listed.Data[0].ID, listed.Data[1].ID)
	}
	page2, err := svc.List(ctx, session.ID, "2", "2")
	if err != nil || page2.Total != 3 || len(page2.Data) != 1 || page2.Page != "2" {
		t.Fatal(err, page2)
	}
	if page2.Data[0].ID != third.ID {
		t.Fatal(page2.Data[0].ID)
	}

	parent := insertLog(t, pool, created.ID, session.ID, "call", 200, time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC), nil)
	child := insertLog(t, pool, created.ID, session.ID, "call", 200, time.Date(2026, 6, 2, 12, 0, 0, 0, time.UTC), &parent)
	if err := svc.Delete(ctx, session.ID, created.ID); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM webhook_logs WHERE id = $1 OR id = $2`, parent, child).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Fatal(left)
	}
	_, err = svc.Get(ctx, session.ID, created.ID)
	mustApp(t, err, 404, "Webhook not found")
	err = svc.Delete(ctx, session.ID, created.ID)
	mustApp(t, err, 404, "Webhook not found")
}

func TestStoreCallbacks(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	var changes []string
	var owners []string
	fail := false
	svc := &Service{
		Pool: pool,
		OnChange: func(_ context.Context, sessionID string) error {
			changes = append(changes, sessionID)
			if fail {
				return errors.New("boom")
			}
			return nil
		},
		OnInvalidate: func(_ context.Context, sessionID, ownerID string) {
			owners = append(owners, sessionID+" "+ownerID)
		},
	}
	created, err := svc.Create(ctx, session.ID, CreateInput{URL: "https://example.com/a", Enabled: false})
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 || changes[0] != session.ID {
		t.Fatalf("enabled create %v", changes)
	}
	if len(owners) != 1 || owners[0] != session.ID+" "+user.ID {
		t.Fatalf("owner %v", owners)
	}
	if _, err := pool.Exec(ctx, `UPDATE wa_sessions SET enabled = false WHERE id = $1`, session.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, session.ID, CreateInput{URL: "https://example.com/b"}); err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 {
		t.Fatalf("disabled create %v", changes)
	}
	if len(owners) != 2 || owners[1] != session.ID+" "+user.ID {
		t.Fatalf("disabled owner %v", owners)
	}
	if _, err := svc.Update(ctx, session.ID, created.ID, UpdateInput{Enabled: boolPtr(true)}); err != nil {
		t.Fatal(err)
	}
	if len(changes) != 2 || changes[1] != session.ID {
		t.Fatalf("update %v", changes)
	}
	if err := svc.Delete(ctx, session.ID, created.ID); err != nil {
		t.Fatal(err)
	}
	if len(changes) != 3 {
		t.Fatalf("delete %v", changes)
	}
	orphan := fixtures.Session(t, pool, fixtures.SessionOpts{})
	if _, err := svc.Create(ctx, orphan.ID, CreateInput{URL: "https://example.com/orphan"}); err != nil {
		t.Fatal(err)
	}
	if owners[len(owners)-1] != orphan.ID+" " {
		t.Fatalf("null owner %v", owners)
	}
	fail = true
	if _, err := svc.Create(ctx, orphan.ID, CreateInput{URL: "https://example.com/boom"}); err != nil {
		t.Fatal(err)
	}
	if len(changes) != 5 {
		t.Fatalf("error callback %v", changes)
	}
}

func TestWebhookQuotaSession(t *testing.T) {
	pool := testdb.New(t)
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	svc := &Service{Pool: pool}
	ok, limited := raceCreates(t, 30, "Webhook quota exceeded (100 per user, 20 per session)", func() error {
		_, err := svc.Create(t.Context(), session.ID, CreateInput{URL: "https://example.com/q"})
		return err
	})
	if ok != 20 || limited != 10 {
		t.Fatalf("ok %d limited %d", ok, limited)
	}
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT COUNT(*) FROM webhooks WHERE wa_session_id = $1`, session.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 20 {
		t.Fatal(n)
	}
}

func TestWebhookQuotaUser(t *testing.T) {
	pool := testdb.New(t)
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	counts := []int{20, 20, 20, 20, 19}
	for _, n := range counts {
		session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
		seedWebhooks(t, pool, session.ID, n)
	}
	target := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	svc := &Service{Pool: pool}
	ok, limited := raceCreates(t, 5, "Webhook quota exceeded (100 per user, 20 per session)", func() error {
		_, err := svc.Create(t.Context(), target.ID, CreateInput{URL: "https://example.com/q"})
		return err
	})
	if ok != 1 || limited != 4 {
		t.Fatalf("ok %d limited %d", ok, limited)
	}
	var n int
	if err := pool.QueryRow(t.Context(), `
		SELECT COUNT(*) FROM webhooks w
		JOIN wa_sessions s ON s.id = w.wa_session_id
		WHERE s.user_id = $1
	`, user.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 100 {
		t.Fatal(n)
	}
}

func TestWebhookQuotaNullUser(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	filled := fixtures.Session(t, pool, fixtures.SessionOpts{})
	open := fixtures.Session(t, pool, fixtures.SessionOpts{})
	seedWebhooks(t, pool, filled.ID, 100)
	svc := &Service{Pool: pool}
	_, err := svc.Create(ctx, open.ID, CreateInput{URL: "https://example.com/q"})
	mustApp(t, err, 429, "Webhook quota exceeded (100 per user, 20 per session)")
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	owned := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	if _, err := svc.Create(ctx, owned.ID, CreateInput{URL: "https://example.com/owned"}); err != nil {
		t.Fatal(err)
	}
}

func TestGlobalStore(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	calls := 0
	fail := false
	svc := &Service{
		Pool: pool,
		OnGlobal: func(context.Context) error {
			calls++
			if fail {
				return errors.New("boom")
			}
			return nil
		},
		OnInvalidate: func(context.Context, string, string) { t.Fatal("invalidate") },
	}
	listed, err := svc.ListGlobal(ctx)
	if err != nil || listed == nil || len(listed) != 0 {
		t.Fatal(err, listed)
	}
	secret := "s3cret"
	created, err := svc.CreateGlobal(ctx, CreateInput{
		URL: "https://example.com/g", Events: map[string]bool{"call": true},
		Secret: &secret, Headers: map[string]string{"X-Trace": "1"}, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || created.Secret == nil || *created.Secret != "s3cret" || created.Headers["X-Trace"] != "1" {
		t.Fatalf("calls %d %#v", calls, created)
	}
	if _, ok := created.Headers[SecretHeader]; ok || len(created.Events) != 26 || !created.Events["call"] {
		t.Fatal(created)
	}
	if got := storedSecret(t, pool, true, created.ID); got == nil || *got != "s3cret" {
		t.Fatalf("stored %v", got)
	}
	name := "ignored"
	empty := ""
	updated, err := svc.UpdateGlobal(ctx, created.ID, UpdateInput{DisplayName: &name, URL: &empty})
	if err != nil || updated.URL != "https://example.com/g" || updated.Secret == nil || *updated.Secret != "s3cret" {
		t.Fatal(err, updated)
	}
	updated, err = svc.UpdateGlobal(ctx, created.ID, UpdateInput{SecretSet: true})
	if err != nil || updated.Secret != nil || updated.Headers["X-Trace"] != "1" {
		t.Fatal(err, updated.Secret, updated.Headers)
	}
	next := "next"
	updated, err = svc.UpdateGlobal(ctx, created.ID, UpdateInput{SecretSet: true, Secret: &next, URL: strPtr("https://example.com/g2")})
	if err != nil || updated.URL != "https://example.com/g2" || updated.Secret == nil || *updated.Secret != "next" {
		t.Fatal(err, updated)
	}
	if calls != 4 {
		t.Fatal(calls)
	}
	if err := svc.DeleteGlobal(ctx, created.ID); err != nil {
		t.Fatal(err)
	}
	if calls != 5 {
		t.Fatal(calls)
	}
	listed, err = svc.ListGlobal(ctx)
	if err != nil || len(listed) != 0 {
		t.Fatal(err, listed)
	}
	_, err = svc.UpdateGlobal(ctx, created.ID, UpdateInput{URL: strPtr("https://example.com/g")})
	mustApp(t, err, 404, "Global webhook not found")
	err = svc.DeleteGlobal(ctx, created.ID)
	mustApp(t, err, 404, "Global webhook not found")
	fail = true
	if _, err := svc.CreateGlobal(ctx, CreateInput{URL: "https://example.com/kept"}); err != nil {
		t.Fatal(err)
	}
	if calls != 6 {
		t.Fatal(calls)
	}
}

func TestGlobalStoreQuota(t *testing.T) {
	pool := testdb.New(t)
	seedGlobals(t, pool, 49)
	svc := &Service{Pool: pool}
	ok, limited := raceCreates(t, 5, "Maximum 50 global webhooks", func() error {
		_, err := svc.CreateGlobal(t.Context(), CreateInput{URL: "https://example.com/g"})
		return err
	})
	if ok != 1 || limited != 4 {
		t.Fatalf("ok %d limited %d", ok, limited)
	}
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT COUNT(*) FROM global_webhooks`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 50 {
		t.Fatal(n)
	}
}

func TestLogQuery(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	svc := &Service{Pool: pool}
	created, err := svc.Create(ctx, session.ID, CreateInput{URL: "https://example.com/h", DisplayName: strPtr("Nome")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.Logs(ctx, session.ID, created.ID, LogQuery{Page: "1", PageSize: "10", Start: "yesterday", End: "2026-06-03"})
	mustApp(t, err, 400, "Start date must be before end date")
	_, err = svc.Logs(ctx, session.ID, created.ID, LogQuery{Page: "1", PageSize: "10", Start: "2026-06-03", End: "2026-06-01"})
	mustApp(t, err, 400, "Start date must be before end date")
	_, err = svc.Logs(ctx, session.ID, created.ID, LogQuery{Page: "0", PageSize: "10", Start: "2026-06-01", End: "2026-06-03"})
	if !errors.Is(err, errPage) {
		t.Fatal(err)
	}

	older := insertLog(t, pool, created.ID, session.ID, "call", 200, time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC), nil)
	newer := insertLog(t, pool, created.ID, session.ID, "messages.send", 500, time.Date(2026, 6, 2, 15, 4, 5, int(time.Millisecond*250), time.UTC), &older)
	insertLog(t, pool, created.ID, session.ID, "messages.send", 500, time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC), nil)
	insertLog(t, pool, created.ID, "other-session", "messages.send", 500, time.Date(2026, 6, 2, 12, 0, 0, 0, time.UTC), nil)

	q := LogQuery{Page: "1", PageSize: "10", Start: "2026-06-01", End: "2026-06-03"}
	page, err := svc.Logs(ctx, session.ID, created.ID, q)
	if err != nil {
		t.Fatal(err)
	}
	if page.Page != "1" || page.PageSize != "10" || page.Total != 2 || len(page.Data) != 2 {
		t.Fatalf("%+v", page)
	}
	if page.Data[0].ID != newer || page.Data[1].ID != older {
		t.Fatalf("%s %s", page.Data[0].ID, page.Data[1].ID)
	}
	if page.Data[0].CreatedAt != "2026-06-02T15:04:05.250Z" {
		t.Fatal(page.Data[0].CreatedAt)
	}
	second, err := svc.Logs(ctx, session.ID, created.ID, LogQuery{Page: "2", PageSize: "1", Start: "2026-06-01", End: "2026-06-03"})
	if err != nil || second.Total != 2 || len(second.Data) != 1 || second.Data[0].ID != older || second.Page != "2" {
		t.Fatal(err, second)
	}

	abc := "abc"
	none, err := svc.Logs(ctx, session.ID, created.ID, LogQuery{Status: &abc, Page: "1", PageSize: "10", Start: "2026-06-01", End: "2026-06-03"})
	if err != nil || none.Total != 0 || len(none.Data) != 0 || none.Data == nil || none.Page != "1" {
		t.Fatal(err, none)
	}
	prefix := "500abc"
	none, err = svc.Logs(ctx, session.ID, created.ID, LogQuery{Status: &prefix, Page: "1", PageSize: "10", Start: "2026-06-01", End: "2026-06-03"})
	if err != nil || none.Total != 0 {
		t.Fatal(err, none.Total)
	}
	status := "500"
	matched, err := svc.Logs(ctx, session.ID, created.ID, LogQuery{Status: &status, Page: "1", PageSize: "10", Start: "2026-06-01", End: "2026-06-03"})
	if err != nil || matched.Total != 1 || len(matched.Data) != 1 || matched.Data[0].ID != newer {
		t.Fatal(err, matched)
	}
	plus := "+500"
	matched, err = svc.Logs(ctx, session.ID, created.ID, LogQuery{Status: &plus, Page: "1", PageSize: "10", Start: "2026-06-01", End: "2026-06-03"})
	if err != nil || matched.Total != 1 || matched.Data[0].ID != newer {
		t.Fatal(err, matched.Total)
	}
	event := "messages.send"
	filtered, err := svc.Logs(ctx, session.ID, created.ID, LogQuery{Event: &event, Page: "1", PageSize: "10", Start: "2026-06-01", End: "2026-06-03"})
	if err != nil || filtered.Total != 1 || filtered.Data[0].ID != newer {
		t.Fatal(err, filtered)
	}

	one, err := svc.Log(ctx, session.ID, created.ID, newer)
	if err != nil {
		t.Fatal(err)
	}
	if one.WaSessionEventID != nil || one.ParentLogID == nil || *one.ParentLogID != older {
		t.Fatalf("parent %v event %v", one.ParentLogID, one.WaSessionEventID)
	}
	if one.MessageID == nil || *one.MessageID != "m1" || one.WebhookDisplayName == nil || *one.WebhookDisplayName != "Nome" {
		t.Fatalf("%+v", one)
	}
	var body struct {
		Status *int `json:"status"`
	}
	if err := json.Unmarshal(one.Response, &body); err != nil || body.Status == nil || *body.Status != 500 {
		t.Fatal(err, body.Status)
	}
	if one.Payload == nil || one.SessionID == nil || *one.SessionID != session.ID {
		t.Fatalf("%+v", one)
	}
	bare, err := svc.Log(ctx, session.ID, created.ID, older)
	if err != nil || bare.ParentLogID != nil || bare.WaSessionEventID != nil {
		t.Fatal(err, bare.ParentLogID, bare.WaSessionEventID)
	}
	_, err = svc.Log(ctx, session.ID, created.ID, "missing")
	mustApp(t, err, 404, "Webhook log not found")
	_, err = svc.Log(ctx, "other-session", created.ID, newer)
	mustApp(t, err, 404, "Webhook log not found")
	empty, err := svc.Logs(ctx, session.ID, "missing-hook", q)
	if err != nil || empty.Total != 0 {
		t.Fatal(err, empty.Total)
	}
}

func raceCreates(t *testing.T, n int, message string, fn func() error) (int, int) {
	t.Helper()
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, limited := 0, 0
	var extra []error
	start := make(chan struct{})
	wg.Add(n)
	for range n {
		go func() {
			defer wg.Done()
			<-start
			err := fn()
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				ok++
				return
			}
			var app *apperr.Error
			if errors.As(err, &app) && app.Code == apperr.CodeWebhookLimitReached && app.Message == message {
				limited++
				return
			}
			extra = append(extra, err)
		}()
	}
	close(start)
	wg.Wait()
	if len(extra) > 0 {
		t.Fatalf("%v", extra)
	}
	return ok, limited
}

func seedWebhooks(t *testing.T, pool *pgxpool.Pool, sessionID string, n int) {
	t.Helper()
	_, err := pool.Exec(t.Context(), `
		INSERT INTO webhooks (id, wa_session_id, url, enabled, events, headers)
		SELECT u.id, $1, 'https://example.com/seed', false, '{}'::jsonb, '{}'::jsonb
		FROM unnest($2::text[]) AS u(id)
	`, sessionID, newIDs(t, n))
	if err != nil {
		t.Fatal(err)
	}
}

func seedGlobals(t *testing.T, pool *pgxpool.Pool, n int) {
	t.Helper()
	_, err := pool.Exec(t.Context(), `
		INSERT INTO global_webhooks (id, url, enabled, events, headers)
		SELECT u.id, 'https://example.com/seed', false, '{}'::jsonb, '{}'::jsonb
		FROM unnest($1::text[]) AS u(id)
	`, newIDs(t, n))
	if err != nil {
		t.Fatal(err)
	}
}

func newIDs(t *testing.T, n int) []string {
	t.Helper()
	ids := make([]string, n)
	for i := range ids {
		id, err := uuid.NewV7()
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = id.String()
	}
	return ids
}

func insertLog(t *testing.T, pool *pgxpool.Pool, webhookID, sessionID, event string, status int, at time.Time, parent *string) string {
	t.Helper()
	id, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}
	response, err := json.Marshal(map[string]any{"status": status, "data": nil, "headers": nil})
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(t.Context(), `
		INSERT INTO webhook_logs (
			id, webhook_id, parent_log_id, session_id, event, url, webhook_display_name,
			response, payload, message_id, created_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8::jsonb, $9::jsonb, $10, $11
		)
	`, id.String(), webhookID, parent, sessionID, event, "https://example.com/h", "Nome",
		json.RawMessage(response), json.RawMessage(`{"message":{"messageId":"m1"}}`), "m1", at)
	if err != nil {
		t.Fatal(err)
	}
	return id.String()
}

func storedSecret(t *testing.T, pool *pgxpool.Pool, global bool, id string) *string {
	t.Helper()
	query := `SELECT headers->>$2 FROM webhooks WHERE id = $1`
	if global {
		query = `SELECT headers->>$2 FROM global_webhooks WHERE id = $1`
	}
	var value *string
	if err := pool.QueryRow(t.Context(), query, id, SecretHeader).Scan(&value); err != nil {
		t.Fatal(err)
	}
	return value
}

func mustApp(t *testing.T, err error, status int, message string) {
	t.Helper()
	var app *apperr.Error
	if !errors.As(err, &app) {
		t.Fatalf("%v", err)
	}
	if app.Status != status || app.Message != message {
		t.Fatalf("status %d message %q", app.Status, app.Message)
	}
}

func strPtr(value string) *string { return &value }

func boolPtr(value bool) *bool { return &value }
