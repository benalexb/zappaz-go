package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/limits"
	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/benalexb/zappaz-go/internal/outbound"
)

const testKey = "sk-test-0123456789"

// fakeProvider answers every request and keeps the last one.
type fakeProvider struct {
	status int
	answer string
	err    error

	address string
	header  http.Header
	body    map[string]any
}

func (f *fakeProvider) Do(_ context.Context, req *http.Request, maxBody int64) (*outbound.Response, error) {
	f.address, f.header = req.Method+" "+req.URL.String(), req.Header
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	f.body = nil
	if err := json.Unmarshal(raw, &f.body); err != nil {
		return nil, err
	}
	if f.err != nil {
		return nil, f.err
	}
	if int64(len(f.answer)) > maxBody {
		return nil, outbound.ErrBodyTooLarge
	}
	return &outbound.Response{Status: f.status, Body: []byte(f.answer)}, nil
}

func chatAnswer(content string) string {
	return `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"` + content + `"}}]}`
}

func TestRequestPerProvider(t *testing.T) {
	t.Parallel()
	anthropic := `{"stop_reason":"end_turn","content":[{"type":"thinking","thinking":"","signature":"x"},{"type":"text","text":"O"},{"type":"text","text":"K"}]}`
	cases := []struct {
		to      target
		answer  string
		address string
		header  http.Header
		body    string
	}{
		{
			target{provider: OpenRouter, model: "a/b"}, chatAnswer("OK"), "POST https://openrouter.ai/api/v1/chat/completions",
			http.Header{"Authorization": {"Bearer " + testKey}}, `{"messages":[{"content":"Hi","role":"user"}],"model":"a/b"}`,
		},
		{
			target{provider: OpenAI, model: "gpt"}, chatAnswer(" OK\\n"), "POST https://api.openai.com/v1/chat/completions",
			http.Header{"Authorization": {"Bearer " + testKey}}, `{"messages":[{"content":"Hi","role":"user"}],"model":"gpt","store":false}`,
		},
		{
			target{provider: Compatible, baseURL: "https://ai.example.com/v1", model: "m"}, `{"choices":[{"message":{"content":"OK"}}],"error":null}`, "POST https://ai.example.com/v1/chat/completions",
			http.Header{"Authorization": {"Bearer " + testKey}}, `{"messages":[{"content":"Hi","role":"user"}],"model":"m"}`,
		},
		{
			target{provider: Anthropic, model: "claude"}, anthropic, "POST https://api.anthropic.com/v1/messages",
			http.Header{"X-Api-Key": {testKey}, "Anthropic-Version": {"2026-10-21"}}, `{"max_tokens":8192,"messages":[{"content":"Hi","role":"user"}],"model":"claude"}`,
		},
	}
	for _, tc := range cases {
		t.Run(string(tc.to.provider), func(t *testing.T) {
			t.Parallel()
			fake := &fakeProvider{status: http.StatusOK, answer: tc.answer}
			tc.to.key = testKey
			got, err := complete(t.Context(), fake, tc.to, "Hi")
			if err != nil || got != "OK" {
				t.Fatalf("%q %v", got, err)
			}
			body, err := json.Marshal(fake.body)
			if err != nil {
				t.Fatal(err)
			}
			if fake.address != tc.address || string(body) != tc.body {
				t.Fatalf("%s %s", fake.address, body)
			}
			tc.header.Set("Content-Type", "application/json")
			if len(fake.header) != len(tc.header) {
				t.Fatalf("headers %v", fake.header)
			}
			for name := range tc.header {
				if fake.header.Get(name) != tc.header.Get(name) {
					t.Fatalf("header %s: %v", name, fake.header)
				}
			}
		})
	}
	if _, err := complete(t.Context(), &fakeProvider{}, target{provider: "other"}, "Hi"); err == nil {
		t.Fatal("unknown provider")
	}
}

func TestProviderFailures(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		provider Provider
		status   int
		answer   string
		err      error
		want     apperr.Code
	}{
		{"key refused", OpenAI, 401, `{"error":{"code":"invalid_api_key","type":"invalid_request_error"}}`, nil, apperr.CodeAIKeyRefused},
		{"key refused", Anthropic, 401, `{"type":"error","error":{"type":"authentication_error"}}`, nil, apperr.CodeAIKeyRefused},
		{"key refused", OpenRouter, 401, `{"error":{"code":401}}`, nil, apperr.CodeAIKeyRefused},
		{"no credit", OpenRouter, 402, `{"error":{"code":402}}`, nil, apperr.CodeAINoCredit},
		{"no credit", OpenAI, 429, `{"error":{"type":"insufficient_quota","code":"insufficient_quota"}}`, nil, apperr.CodeAINoCredit},
		{"no credit by code", OpenAI, 429, `{"error":{"type":"other","code":"credit_balance_exhausted"}}`, nil, apperr.CodeAINoCredit},
		{"no credit", Anthropic, 402, `{"error":{"type":"billing_error"}}`, nil, apperr.CodeAINoCredit},
		{"spending limit", Anthropic, 429, `{"error":{"type":"rate_limit_error","details":{"error_code":"enforced_spend_limit_reached"}}}`, nil, apperr.CodeAINoCredit},
		{"own spending limit", Anthropic, 400, `{"error":{"type":"invalid_request_error","message":"You have reached your specified API usage limits. You will regain access on 2027-01-01."}}`, nil, apperr.CodeAINoCredit},
		{"workspace limit", Anthropic, 400, `{"error":{"type":"invalid_request_error","message":"You have reached your specified workspace API usage limits."}}`, nil, apperr.CodeAINoCredit},
		{"prepaid credit", Anthropic, 400, `{"error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API."}}`, nil, apperr.CodeAINoCredit},
		{"contract limit", Anthropic, 429, `{"error":{"type":"rate_limit_error","details":{"error_code":"contract_spend_limit_reached"}}}`, nil, apperr.CodeAINoCredit},
		{"other bad request", Anthropic, 400, `{"error":{"type":"invalid_request_error","message":"model: Field required"}}`, nil, apperr.CodeAIRequestRefused},
		{"budget", OpenRouter, 403, `{"error":{"code":403,"message":"m","metadata":{"limit_source":"openrouter_guardrail_budget"}}}`, nil, apperr.CodeAINoCredit},
		{"moderation", OpenRouter, 403, `{"error":{"code":403,"metadata":{"reasons":["x"]}}}`, nil, apperr.CodeAIRequestRefused},
		{"key limit", OpenAI, 429, `{"error":{"type":"other","code":"api_key_spend_limit_exceeded"}}`, nil, apperr.CodeAINoCredit},
		{"project limit", OpenAI, 429, `{"error":{"code":"project_spend_limit_exceeded"}}`, nil, apperr.CodeAINoCredit},
		{"organization limit", OpenAI, 429, `{"error":{"code":"organization_spend_limit_exceeded"}}`, nil, apperr.CodeAINoCredit},
		{"usage limit", OpenAI, 429, `{"error":{"code":"organization_usage_limit_exceeded"}}`, nil, apperr.CodeAINoCredit},
		{"too many requests", Anthropic, 429, `{"error":{"type":"rate_limit_error"}}`, nil, apperr.CodeAIRateLimited},
		{"unknown model", Anthropic, 404, `{"error":{"type":"not_found_error"}}`, nil, apperr.CodeAIModelNotFound},
		{"unknown model as 400", OpenAI, 400, `{"error":{"code":"model_not_found"}}`, nil, apperr.CodeAIModelNotFound},
		{"bad request", OpenRouter, 400, `{"error":{"code":400}}`, nil, apperr.CodeAIRequestRefused},
		{"forbidden", OpenAI, 403, `null`, nil, apperr.CodeAIRequestRefused},
		{"too large", Anthropic, 413, ``, nil, apperr.CodeAIRequestRefused},
		{"not processable", Compatible, 422, `{"error":"text"}`, nil, apperr.CodeAIRequestRefused},
		{"overloaded", Anthropic, 529, `{"error":{"type":"overloaded_error"}}`, nil, apperr.CodeAIUnavailable},
		{"redirect", Compatible, 302, ``, nil, apperr.CodeAIUnavailable},
		{"not JSON", Compatible, 503, `<html>`, nil, apperr.CodeAIUnavailable},

		{"200 with no credit", OpenRouter, 200, `{"error":{"code":402}}`, nil, apperr.CodeAINoCredit},
		{"200 with a limit", OpenRouter, 200, `{"error":{"code":429}}`, nil, apperr.CodeAIRateLimited},
		{"200 with an odd error", OpenRouter, 200, `{"error":{"code":7}}`, nil, apperr.CodeAIUnavailable},
		{"200 with a text error", Compatible, 200, `{"error":"broken"}`, nil, apperr.CodeAIUnavailable},
		{"200 with a page", Compatible, 200, `<html>`, nil, apperr.CodeAIUnavailable},
		{"200 without choices", Compatible, 200, `{}`, nil, apperr.CodeAIUnavailable},
		{"empty", OpenAI, 200, chatAnswer("  "), nil, apperr.CodeAIUnavailable},
		{"null content", OpenAI, 200, `{"choices":[{"message":{"content":null}}]}`, nil, apperr.CodeAIUnavailable},
		{"cut off", OpenAI, 200, `{"choices":[{"finish_reason":"length","message":{"content":"half"}}]}`, nil, apperr.CodeAIUnavailable},
		{"failed half way", OpenRouter, 200, `{"choices":[{"finish_reason":"error","message":{"content":"half"}}]}`, nil, apperr.CodeAIUnavailable},
		{"refusal", OpenAI, 200, `{"choices":[{"finish_reason":"stop","message":{"refusal":"no"}}]}`, nil, apperr.CodeAIRequestRefused},
		{"filtered", OpenAI, 200, `{"choices":[{"finish_reason":"content_filter","message":{"content":"half"}}]}`, nil, apperr.CodeAIRequestRefused},
		{"refusal", Anthropic, 200, `{"stop_reason":"refusal","content":[{"type":"text","text":"half"}]}`, nil, apperr.CodeAIRequestRefused},
		{"cut off", Anthropic, 200, `{"stop_reason":"max_tokens","content":[{"type":"text","text":"half"}]}`, nil, apperr.CodeAIUnavailable},
		{"only thinking", Anthropic, 200, `{"stop_reason":"end_turn","content":[{"type":"thinking","thinking":"hm"}]}`, nil, apperr.CodeAIUnavailable},
		{"page", Anthropic, 200, `<html>`, nil, apperr.CodeAIUnavailable},
		{"too long", OpenAI, 200, strings.Repeat("x", maxAnswerBytes+1), nil, apperr.CodeAIUnavailable},

		{"timeout", OpenAI, 0, ``, context.DeadlineExceeded, apperr.CodeAIUnavailable},
		{"private address", Compatible, 0, ``, outbound.ErrNotPermitted, apperr.CodeAIAddressNotPermitted},
		{"no free slot", OpenAI, 0, ``, apperr.RateLimited("full"), apperr.CodeRateLimited},
	}
	for _, tc := range cases {
		t.Run(string(tc.provider)+" "+tc.name, func(t *testing.T) {
			t.Parallel()
			fake := &fakeProvider{status: tc.status, answer: tc.answer, err: tc.err}
			got, err := complete(t.Context(), fake, target{provider: tc.provider, baseURL: "https://ai.example.com", key: testKey, model: "m"}, "Hi")
			var app *apperr.Error
			if got != "" || !errors.As(err, &app) || app.Code != tc.want {
				t.Fatalf("%q %v", got, err)
			}
			if app.Status == http.StatusUnauthorized || app.Status < 400 {
				t.Fatalf("status %d", app.Status)
			}
		})
	}
}

// A provider can repeat the key or the text in what it says about an error.
func TestProviderTextStaysOut(t *testing.T) {
	buf := logging.Capture(t)
	secret := "private words of a customer"
	fake := &fakeProvider{status: http.StatusBadRequest, answer: `{"error":{"message":"` + secret + `","type":"` + secret + `","code":"` + secret + `","details":{"error_code":"` + secret + `"}}}`}
	_, err := complete(t.Context(), fake, target{provider: OpenAI, key: testKey, model: "m"}, secret)
	var app *apperr.Error
	if !errors.As(err, &app) || app.Cause == nil {
		t.Fatal(err)
	}
	slog.Error("HTTP request failed", "err", err)
	if all := app.Error() + app.Cause.Error() + buf.String(); strings.Contains(all, "private") || strings.Contains(all, testKey) {
		t.Fatal(all)
	}
	if !strings.Contains(app.Cause.Error(), "answered 400") {
		t.Fatal(app.Cause)
	}

	// net/http repeats a status line that it cannot read. A refused connection is worth logging.
	for text, stays := range map[string]bool{"HTTP/1.1 " + secret: false, "": true} {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		if text == "" {
			_ = listener.Close()
		} else {
			defer func() { _ = listener.Close() }()
			go func() {
				conn, err := listener.Accept()
				if err == nil {
					_, _ = conn.Write([]byte(text + "\r\n\r\n"))
					_ = conn.Close()
				}
			}()
		}
		options := clientOptions()
		options.AllowPrivate = true
		_, err = complete(t.Context(), outbound.New(options), target{provider: Compatible, baseURL: "http://" + listener.Addr().String(), key: testKey, model: "m"}, "hi")
		if !errors.As(err, &app) || app.Cause == nil || strings.Contains(app.Cause.Error(), "private") || strings.Contains(app.Cause.Error(), "refused") != stays {
			t.Fatalf("%q: %v", text, app.Cause)
		}
	}
}

// The answer comes only when the whole text is ready, and many slow ones must not take the slots of link previews.
func TestClientOptions(t *testing.T) {
	opts := clientOptions()
	if opts.AllowPrivate || opts.Timeout != time.Minute || opts.HeaderTimeout != time.Minute || opts.MaxRequestBytes != 901*6000+1<<20 {
		t.Fatalf("%+v", opts)
	}
	var releases []func()
	for {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		release, ok := limits.AcquireAI(ctx)
		cancel()
		if !ok {
			break
		}
		releases = append(releases, release)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err := opts.Acquire(ctx)
	wantCode(t, err, apperr.CodeRateLimited)
	releases[0]()
	release, err := opts.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if release(); len(releases) < 2 {
		t.Fatalf("%d slots", len(releases))
	}
	for _, release := range releases[1:] {
		release()
	}
}

// The name localhost looks harmless until it is resolved, so this needs the real client.
func TestClientRefusesPrivateAddress(t *testing.T) {
	t.Parallel()
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	t.Cleanup(srv.Close)
	base := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	_, err := complete(t.Context(), NewClient(), target{provider: Compatible, baseURL: base, key: testKey, model: "m"}, "Hi")
	var app *apperr.Error
	if !errors.As(err, &app) || app.Code != apperr.CodeAIAddressNotPermitted || hits != 0 {
		t.Fatalf("%v, %d requests", err, hits)
	}
}
