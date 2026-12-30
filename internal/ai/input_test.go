package ai

import (
	"errors"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
)

func issuePaths(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		return ""
	}
	var app *apperr.Error
	if !errors.As(err, &app) || app.Code != apperr.CodeValidationError || len(app.Issues) == 0 {
		t.Fatalf("%v", err)
	}
	paths := make([]string, len(app.Issues))
	for i, issue := range app.Issues {
		paths[i] = "[" + issue.Path + "]"
	}
	return strings.Join(paths, "")
}

func TestParseNew(t *testing.T) {
	t.Parallel()
	got, err := ParseNew(map[string]any{"provider": "compatible", "apiKey": "  key ", "model": " m ", "baseUrl": " https://AI.example.com:8443/v1// "})
	if want := (NewConnection{Provider: Compatible, APIKey: "key", Model: "m", BaseURL: "https://AI.example.com:8443/v1"}); err != nil || got != want {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err := ParseNew(map[string]any{"provider": "openai", "apiKey": "key", "model": "m"}); err != nil || got.BaseURL != "" {
		t.Fatalf("%+v %v", got, err)
	}
	cases := []struct {
		name   string
		change map[string]any
		want   string
	}{
		{"provider", map[string]any{"provider": "ollama"}, "[provider]"},
		{"extra", map[string]any{"userId": "x"}, "[]"},
		{"empty key", map[string]any{"apiKey": "  "}, "[apiKey]"},
		{"key with a line break", map[string]any{"apiKey": "a\r\nX-Evil: 1"}, "[apiKey]"},
		{"key with an accent", map[string]any{"apiKey": "chavé"}, "[apiKey]"},
		{"long key", map[string]any{"apiKey": strings.Repeat("k", maxKey+1)}, "[apiKey]"},
		{"key as number", map[string]any{"apiKey": 5}, "[apiKey]"},
		{"empty model", map[string]any{"model": ""}, "[model]"},
		{"model with a space", map[string]any{"model": "gpt 6"}, "[model]"},
		{"long model", map[string]any{"model": strings.Repeat("m", maxModel+1)}, "[model]"},
		{"address of another provider", map[string]any{"baseUrl": "https://ai.example.com"}, "[baseUrl]"},
		{"no address", map[string]any{"provider": "compatible"}, "[baseUrl]"},
		{"http", map[string]any{"provider": "compatible", "baseUrl": "http://ai.example.com"}, "[baseUrl]"},
		{"no host", map[string]any{"provider": "compatible", "baseUrl": "https:///v1"}, "[baseUrl]"},
		{"only a port", map[string]any{"provider": "compatible", "baseUrl": "https://:443"}, "[baseUrl]"},
		{"user", map[string]any{"provider": "compatible", "baseUrl": "https://u:p@ai.example.com"}, "[baseUrl]"},
		{"query", map[string]any{"provider": "compatible", "baseUrl": "https://ai.example.com/v1?a=1"}, "[baseUrl]"},
		{"empty query", map[string]any{"provider": "compatible", "baseUrl": "https://ai.example.com/v1?"}, "[baseUrl]"},
		{"fragment", map[string]any{"provider": "compatible", "baseUrl": "https://ai.example.com/v1#"}, "[baseUrl]"},
		{"space", map[string]any{"provider": "compatible", "baseUrl": "https://ai.example.com/a b"}, "[baseUrl]"},
		{"long address", map[string]any{"provider": "compatible", "baseUrl": "https://ai.example.com/" + strings.Repeat("a", maxBaseURL)}, "[baseUrl]"},
	}
	for _, tc := range cases {
		body := map[string]any{"provider": "openai", "apiKey": "key", "model": "m"}
		for name, value := range tc.change {
			body[name] = value
		}
		_, err := ParseNew(body)
		if got := issuePaths(t, err); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestParseChanges(t *testing.T) {
	t.Parallel()
	got, err := ParseChanges(map[string]any{"apiKey": " key ", "model": " m", "translates": true})
	if err != nil || got != (Changes{APIKey: "key", Model: "m", Translates: true}) {
		t.Fatalf("%+v %v", got, err)
	}
	for want, body := range map[string]map[string]any{
		"[]":           {},
		"[apiKey]":     {"apiKey": ""},
		"[model]":      {"model": nil},
		"[translates]": {"translates": false},
	} {
		if _, err := ParseChanges(body); issuePaths(t, err) != want {
			t.Errorf("%v: %v", body, err)
		}
	}
	for _, name := range []string{"provider", "baseUrl"} {
		if _, err := ParseChanges(map[string]any{"model": "m", name: "https://evil.example.com"}); issuePaths(t, err) != "[]" {
			t.Errorf("%s: %v", name, err)
		}
	}
}
