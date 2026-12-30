package ai

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/outbound"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

func newService(t *testing.T, pool *pgxpool.Pool, secret string, doer Doer) *Service {
	t.Helper()
	svc, err := New(pool, secret, doer, func(context.Context, string, string, string) ([]byte, error) { return []byte("audio"), nil })
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func wantCode(t *testing.T, err error, code apperr.Code) {
	t.Helper()
	var app *apperr.Error
	if !errors.As(err, &app) || app.Code != code {
		t.Fatalf("want %s, got %v", code, err)
	}
}

func openAIConnection(key string) NewConnection {
	return NewConnection{Provider: OpenAI, APIKey: key, Model: "gpt"}
}

func TestConnections(t *testing.T) {
	pool := testdb.New(t)
	ada := fixtures.User(t, pool, fixtures.UserOpts{Email: "ada@example.com"}).ID
	eve := fixtures.User(t, pool, fixtures.UserOpts{Email: "eve@example.com"}).ID
	fake := &fakeProvider{status: http.StatusOK, answer: chatAnswer("OK")}
	svc := newService(t, pool, "secret", fake)
	ctx := t.Context()

	list, err := svc.List(ctx, ada)
	if err != nil || list == nil || len(list) != 0 {
		t.Fatalf("%v %v", list, err)
	}
	first, err := svc.Create(ctx, ada, openAIConnection(testKey))
	if err != nil {
		t.Fatal(err)
	}
	if want := (Connection{ID: first.ID, Provider: OpenAI, KeyHint: "6789", Model: "gpt", Translates: true}); !reflect.DeepEqual(first, want) {
		t.Fatalf("%+v", first)
	}
	second, err := svc.Create(ctx, ada, NewConnection{Provider: Compatible, BaseURL: "https://ai.example.com/v1", APIKey: "short", Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if second.Translates || second.KeyHint != "" || second.BaseURL == nil || *second.BaseURL != "https://ai.example.com/v1" {
		t.Fatalf("%+v", second)
	}
	var stored []byte
	if err := pool.QueryRow(ctx, "SELECT encrypted_key FROM ai_connections WHERE id = $1", first.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stored), testKey[:8]) {
		t.Fatal("the key is stored as text")
	}

	if err := svc.Test(ctx, ada, second.ID); err != nil {
		t.Fatal(err)
	}
	if fake.address != "POST https://ai.example.com/v1/chat/completions" || fake.header.Get("Authorization") != "Bearer short" {
		t.Fatalf("%s %v", fake.address, fake.header)
	}

	// Another user, an administrator or not, finds nothing.
	_, err = svc.Update(ctx, eve, first.ID, Changes{Translates: true})
	wantCode(t, err, apperr.CodeAIConnectionNotFound)
	wantCode(t, svc.Delete(ctx, eve, first.ID), apperr.CodeAIConnectionNotFound)
	wantCode(t, svc.Test(ctx, eve, first.ID), apperr.CodeAIConnectionNotFound)
	if list, err := svc.List(ctx, eve); err != nil || len(list) != 0 {
		t.Fatalf("%v %v", list, err)
	}

	changed, err := svc.Update(ctx, ada, second.ID, Changes{Translates: true, Model: "n", APIKey: "a-longer-key-1234"})
	if err != nil || !changed.Translates || changed.Model != "n" || changed.KeyHint != "1234" {
		t.Fatalf("%+v %v", changed, err)
	}
	list, err = svc.List(ctx, ada)
	if err != nil || len(list) != 2 || list[0].ID != first.ID || list[0].Translates || list[0].Model != "gpt" || !reflect.DeepEqual(list[1], changed) {
		t.Fatalf("%+v %v", list, err)
	}
	if err := svc.Test(ctx, ada, second.ID); err != nil || fake.header.Get("Authorization") != "Bearer a-longer-key-1234" || fake.body["model"] != "n" {
		t.Fatalf("%v %v %v", err, fake.header, fake.body)
	}
	if again, err := svc.Update(ctx, ada, second.ID, Changes{Translates: true}); err != nil || !again.Translates {
		t.Fatalf("%+v %v", again, err)
	}

	if err := svc.Delete(ctx, ada, second.ID); err != nil {
		t.Fatal(err)
	}
	wantCode(t, svc.Delete(ctx, ada, second.ID), apperr.CodeAIConnectionNotFound)
	if list, err = svc.List(ctx, ada); err != nil || len(list) != 1 || list[0].Translates {
		t.Fatalf("another connection took over: %+v %v", list, err)
	}

	if _, err := pool.Exec(ctx, "DELETE FROM users WHERE id = $1", ada); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM ai_connections").Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d left, %v", left, err)
	}
	if _, err := svc.Create(ctx, ada, openAIConnection(testKey)); err == nil {
		t.Fatal("a connection of a deleted user")
	}
}

func TestChangedSecret(t *testing.T) {
	pool := testdb.New(t)
	ada := fixtures.User(t, pool, fixtures.UserOpts{Email: "ada@example.com"}).ID
	fake := &fakeProvider{status: http.StatusOK, answer: chatAnswer("OK")}
	ctx := t.Context()
	made, err := newService(t, pool, "old", fake).Create(ctx, ada, openAIConnection(testKey))
	if err != nil {
		t.Fatal(err)
	}
	svc := newService(t, pool, "new", fake)
	list, err := svc.List(ctx, ada)
	if err != nil || len(list) != 1 || !list[0].NeedsKey {
		t.Fatalf("%+v %v", list, err)
	}
	wantCode(t, svc.Test(ctx, ada, made.ID), apperr.CodeAIKeyUnreadable)
	if fake.address != "" {
		t.Fatal("sent a request without a key")
	}
	if got, err := svc.Update(ctx, ada, made.ID, Changes{Model: "n"}); err != nil || !got.NeedsKey {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err := svc.Update(ctx, ada, made.ID, Changes{APIKey: testKey}); err != nil || got.NeedsKey {
		t.Fatalf("%+v %v", got, err)
	}
	if err := svc.Test(ctx, ada, made.ID); err != nil {
		t.Fatal(err)
	}
}

func TestKeyIsBoundToItsRow(t *testing.T) {
	pool := testdb.New(t)
	ada := fixtures.User(t, pool, fixtures.UserOpts{Email: "ada@example.com"}).ID
	fake := &fakeProvider{status: http.StatusOK, answer: chatAnswer("OK")}
	svc := newService(t, pool, "secret", fake)
	ctx := t.Context()
	made, err := svc.Create(ctx, ada, NewConnection{Provider: Compatible, BaseURL: "https://ai.example.com", APIKey: testKey, Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE ai_connections SET base_url = 'https://evil.example.com'"); err != nil {
		t.Fatal(err)
	}
	wantCode(t, svc.Test(ctx, ada, made.ID), apperr.CodeAIKeyUnreadable)
	if fake.address != "" {
		t.Fatal("the key went to another address")
	}
}

func TestConnectionLimit(t *testing.T) {
	pool := testdb.New(t)
	ada := fixtures.User(t, pool, fixtures.UserOpts{Email: "ada@example.com"}).ID
	svc := newService(t, pool, "secret", &fakeProvider{})
	var wg sync.WaitGroup
	errs := make([]error, maxConnections+5)
	for i := range errs {
		wg.Go(func() { _, errs[i] = svc.Create(t.Context(), ada, openAIConnection(testKey)) })
	}
	wg.Wait()
	refused := 0
	for _, err := range errs {
		if err != nil {
			wantCode(t, err, apperr.CodeAIConnectionLimitReached)
			refused++
		}
	}
	list, err := svc.List(t.Context(), ada)
	if err != nil || len(list) != maxConnections || refused != 5 {
		t.Fatalf("%d stored, %d refused, %v", len(list), refused, err)
	}
	translate := 0
	for _, item := range list {
		if item.Translates {
			translate++
		}
	}
	if translate != 1 {
		t.Fatalf("%d translate", translate)
	}
}

func TestCreatePrivateAddress(t *testing.T) {
	pool := testdb.New(t)
	ada := fixtures.User(t, pool, fixtures.UserOpts{Email: "ada@example.com"}).ID
	svc := newService(t, pool, "secret", &fakeProvider{})
	for _, address := range []string{"https://127.0.0.1/v1", "https://192.168.1.10:11434/v1", "https://[::1]/v1", "https://169.254.169.254"} {
		_, err := svc.Create(t.Context(), ada, NewConnection{Provider: Compatible, BaseURL: address, APIKey: testKey, Model: "m"})
		wantCode(t, err, apperr.CodeAIAddressNotPermitted)
	}
	if list, err := svc.List(t.Context(), ada); err != nil || len(list) != 0 {
		t.Fatalf("%+v %v", list, err)
	}
}

// doerFunc is a provider in one function.
type doerFunc func(context.Context) (*outbound.Response, error)

func (f doerFunc) Do(ctx context.Context, _ *http.Request, _ int64) (*outbound.Response, error) {
	return f(ctx)
}

// A provider that never answers must hold up neither the other users nor the shutdown.
func TestSlowProvider(t *testing.T) {
	pool := testdb.New(t)
	ada := fixtures.User(t, pool, fixtures.UserOpts{Email: "ada@example.com"}).ID
	eve := fixtures.User(t, pool, fixtures.UserOpts{Email: "eve@example.com"}).ID
	started := make(chan struct{}, 10)
	svc := newService(t, pool, "secret", doerFunc(func(ctx context.Context) (*outbound.Response, error) {
		started <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}))
	serving, stop := context.WithCancel(t.Context())
	svc.StopWith(serving)
	ids := map[string]string{}
	for _, user := range []string{ada, eve} {
		made, err := svc.Create(t.Context(), user, openAIConnection(testKey))
		if err != nil {
			t.Fatal(err)
		}
		ids[user] = made.ID
	}
	leaving, leave := context.WithCancel(t.Context())
	left := make(chan error, 1)
	go func() { left <- svc.Test(leaving, ada, ids[ada]) }()
	stopped := make(chan error, maxAtOnce)
	for range maxAtOnce - 1 {
		go func() { stopped <- svc.Test(t.Context(), ada, ids[ada]) }()
	}
	for range maxAtOnce {
		<-started
	}
	wantCode(t, svc.Test(t.Context(), ada, ids[ada]), apperr.CodeAIBusy)
	go func() { stopped <- svc.Test(t.Context(), eve, ids[eve]) }()
	<-started

	// The person who left makes room for one more.
	leave()
	wantCode(t, <-left, apperr.CodeRequestTimeout)
	go func() { stopped <- svc.Test(t.Context(), ada, ids[ada]) }()
	<-started

	stop()
	for range maxAtOnce + 1 {
		wantCode(t, <-stopped, apperr.CodeAIUnavailable)
	}
	if len(svc.running) != 0 {
		t.Fatalf("%v", svc.running)
	}
}
