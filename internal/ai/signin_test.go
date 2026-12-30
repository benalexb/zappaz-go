package ai

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/outbound"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
)

const back = "https://zappaz.example.com/account/openrouter"

func TestSignIn(t *testing.T) {
	pool := testdb.New(t)
	ada := fixtures.User(t, pool, fixtures.UserOpts{Email: "ada@example.com"}).ID
	eve := fixtures.User(t, pool, fixtures.UserOpts{Email: "eve@example.com"}).ID
	fake := &fakeProvider{status: http.StatusOK, answer: `{"key":"sk-or-v1-0123456789","user_id":"u"}`}
	svc := newService(t, pool, "secret", fake)
	ctx := t.Context()
	start := func(user string) url.Values {
		t.Helper()
		address, err := svc.StartSignIn(ctx, user, back)
		if err != nil {
			t.Fatal(err)
		}
		query, ok := strings.CutPrefix(address, "https://openrouter.ai/auth?")
		values, err := url.ParseQuery(query)
		if !ok || err != nil {
			t.Fatalf("%s %v", address, err)
		}
		return values
	}
	finish := func(user, state string) (Connection, error) {
		return svc.FinishSignIn(ctx, user, SignIn{Code: "the-code", State: state, Model: "a/b"})
	}
	asked := func() bool {
		defer func() { fake.address = "" }()
		return fake.address != ""
	}

	sent := start(ada)
	state := sent.Get("state")
	// Nothing else is in the address, above all not the verifier.
	if want := (url.Values{
		"callback_url": {back}, "code_challenge": {sent.Get("code_challenge")}, "code_challenge_method": {"S256"},
		"state": {state}, "key_label": {"Zappaz"},
	}); state == "" || !reflect.DeepEqual(sent, want) {
		t.Fatalf("%v", sent)
	}

	// A return without a matching start changes nothing, and the right one still works.
	for user, wrong := range map[string]string{ada: "x", eve: state} {
		_, err := finish(user, wrong)
		wantCode(t, err, apperr.CodeAISignInExpired)
	}
	start(eve)
	_, err := finish(eve, state)
	wantCode(t, err, apperr.CodeAISignInExpired)
	if asked() {
		t.Fatal("OpenRouter got a code of somebody else")
	}

	made, err := finish(ada, state)
	if err != nil || !reflect.DeepEqual(made, Connection{ID: made.ID, Provider: OpenRouter, KeyHint: "6789", Model: "a/b", Translates: true}) {
		t.Fatalf("%+v %v", made, err)
	}
	verifier, _ := fake.body["code_verifier"].(string)
	challenge := sha256.Sum256([]byte(verifier))
	if len(verifier) < 43 || base64.RawURLEncoding.EncodeToString(challenge[:]) != sent.Get("code_challenge") {
		t.Fatalf("verifier %q does not fit %q", verifier, sent.Get("code_challenge"))
	}
	if fake.address != "POST https://openrouter.ai/api/v1/auth/keys" || fake.body["code"] != "the-code" || fake.body["code_challenge_method"] != "S256" || fake.header.Get("Authorization") != "" {
		t.Fatalf("%s %v %v", fake.address, fake.header, fake.body)
	}
	fake.answer = chatAnswer("OK")
	if err := svc.Test(ctx, ada, made.ID); err != nil || fake.header.Get("Authorization") != "Bearer sk-or-v1-0123456789" {
		t.Fatalf("%v %v", err, fake.header)
	}

	// It works once, and only the last start counts.
	asked()
	_, err = finish(ada, state)
	wantCode(t, err, apperr.CodeAISignInExpired)
	old := start(ada).Get("state")
	start(ada)
	_, err = finish(ada, old)
	wantCode(t, err, apperr.CodeAISignInExpired)

	// Nobody comes back after an hour, and what is left is forgotten.
	state = start(ada).Get("state")
	now := clock.Now()
	clock.Set(t, func() time.Time { return now.Add(signInTime) })
	_, err = finish(ada, state)
	wantCode(t, err, apperr.CodeAISignInExpired)
	if asked() {
		t.Fatal("a late code went to OpenRouter")
	}
	start(ada)
	if len(svc.signIns.users) != 1 {
		t.Fatalf("%v", svc.signIns.users)
	}
}

func TestSignInFailures(t *testing.T) {
	pool := testdb.New(t)
	ada := fixtures.User(t, pool, fixtures.UserOpts{Email: "ada@example.com"}).ID
	fake := &fakeProvider{}
	svc := newService(t, pool, "secret", fake)
	for _, tc := range []struct {
		status int
		answer string
		code   apperr.Code
	}{
		{400, `{"error":{"message":"SECRET","code":400}}`, apperr.CodeAISignInExpired},
		{403, `{"error":{"message":"SECRET","code":403}}`, apperr.CodeAISignInExpired},
		{404, ``, apperr.CodeAISignInExpired},
		{429, ``, apperr.CodeAIRateLimited},
		{500, `SECRET`, apperr.CodeAIUnavailable},
		{200, `SECRET`, apperr.CodeAIUnavailable},
		{200, `{"key":7}`, apperr.CodeAIUnavailable},
		{200, `{}`, apperr.CodeAIUnavailable},
		{200, `{"key":"SECRET with spaces"}`, apperr.CodeAIUnavailable},
		{200, `{"key":"SECRET` + strings.Repeat("k", maxKey) + `"}`, apperr.CodeAIUnavailable},
	} {
		address, err := svc.StartSignIn(t.Context(), ada, back)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		fake.status, fake.answer = tc.status, tc.answer
		in := SignIn{Code: "c", State: parsed.Query().Get("state"), Model: "a/b"}
		_, err = svc.FinishSignIn(t.Context(), ada, in)
		wantCode(t, err, tc.code)
		if cause := fmt.Sprint(errors.Unwrap(err)); strings.Contains(cause, "SECRET") {
			t.Fatalf("%d %s: %s", tc.status, tc.answer, cause)
		}
		// The code is used up either way.
		_, err = svc.FinishSignIn(t.Context(), ada, in)
		wantCode(t, err, apperr.CodeAISignInExpired)
	}
	if list, err := svc.List(t.Context(), ada); err != nil || len(list) != 0 {
		t.Fatalf("%v %v", list, err)
	}

	// OpenRouter would make a key that has no place here.
	if _, err := pool.Exec(t.Context(), `INSERT INTO ai_connections (id, user_id, provider, encrypted_key, key_hint, model, translates, created_at, updated_at)
		SELECT gen_random_uuid(), $1, 'openai', 'x', '', 'm', false, now(), now() FROM generate_series(1, $2::int)`, ada, maxConnections); err != nil {
		t.Fatal(err)
	}
	_, err := svc.StartSignIn(t.Context(), ada, back)
	wantCode(t, err, apperr.CodeAIConnectionLimitReached)
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := svc.StartSignIn(gone, ada, back); !errors.Is(err, context.Canceled) {
		t.Fatalf("%v", err)
	}
	fake.address = ""
	in := SignIn{Code: "c", State: svc.signIns.start(ada).state, Model: "a/b"}
	_, err = svc.FinishSignIn(t.Context(), ada, in)
	wantCode(t, err, apperr.CodeAIConnectionLimitReached)
	if fake.address != "" {
		t.Fatal("the code was exchanged without room for the key")
	}
	// The return still works after the person removed one.
	if _, err := pool.Exec(t.Context(), `DELETE FROM ai_connections WHERE user_id = $1`, ada); err != nil {
		t.Fatal(err)
	}
	fake.status, fake.answer = 200, `{"key":"sk-or-v1-0123456789"}`
	if _, err := svc.FinishSignIn(t.Context(), ada, in); err != nil {
		t.Fatal(err)
	}
}

// The code works once, so the key must not be lost with the browser. The shutdown does not wait for it.
func TestSignInBrowserLeaves(t *testing.T) {
	pool := testdb.New(t)
	ada := fixtures.User(t, pool, fixtures.UserOpts{Email: "ada@example.com"}).ID
	started, open := make(chan struct{}, 10), make(chan struct{})
	svc := newService(t, pool, "secret", doerFunc(func(ctx context.Context) (*outbound.Response, error) {
		started <- struct{}{}
		select {
		case <-open:
			return &outbound.Response{Status: http.StatusOK, Body: []byte(`{"key":"sk-or-v1-0123456789"}`)}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}))
	serving, stop := context.WithCancel(t.Context())
	svc.StopWith(serving)
	begin := func(ctx context.Context) chan error {
		address, err := svc.StartSignIn(t.Context(), ada, back)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			_, err := svc.FinishSignIn(ctx, ada, SignIn{Code: "c", State: parsed.Query().Get("state"), Model: "a/b"})
			done <- err
		}()
		<-started
		return done
	}
	leaving, leave := context.WithCancel(t.Context())
	done := begin(leaving)
	leave()
	open <- struct{}{}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// It is already gone when the server starts to work on the return.
	done = begin(leaving)
	open <- struct{}{}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	list, err := svc.List(t.Context(), ada)
	if err != nil || len(list) != 2 {
		t.Fatalf("%v %v", list, err)
	}
	// One user cannot take all the places for requests to providers.
	var running []chan error
	for range maxAtOnce {
		running = append(running, begin(t.Context()))
	}
	in := SignIn{Code: "c", State: svc.signIns.start(ada).state, Model: "a/b"}
	_, err = svc.FinishSignIn(t.Context(), ada, in)
	wantCode(t, err, apperr.CodeAIBusy)
	wantCode(t, svc.Test(t.Context(), ada, list[0].ID), apperr.CodeAIBusy)
	stop()
	for _, done := range running {
		wantCode(t, <-done, apperr.CodeAIUnavailable)
	}
	// That did not use up the start.
	_, err = svc.FinishSignIn(t.Context(), ada, in)
	wantCode(t, err, apperr.CodeAIUnavailable)
	if len(svc.running) != 0 {
		t.Fatalf("%v", svc.running)
	}
}
