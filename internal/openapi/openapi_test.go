package openapi

import (
	"bytes"
	"encoding/json"
	"html"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/config"
)

func TestOpenAPIDocument(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{MediaMaxFileSizeMB: 25}
	now := time.Date(2026, 12, 4, 1, 30, 0, 0, time.UTC)
	doc := Document(now, cfg)
	if regexp.MustCompile(`__[A-Z0-9_]+__`).Match(doc) {
		t.Fatal("placeholder remains")
	}
	if !json.Valid(doc) {
		t.Fatal("invalid json")
	}
	if !bytes.Contains(doc, []byte("Limite por arquivo: 25 MiB; body multipart: 26 MiB.")) {
		t.Fatal("media limits were not filled")
	}
	paths := bytes.Index(raw, []byte(`"paths": {`))
	if paths < 0 || !bytes.HasPrefix(bytes.TrimSpace(raw[paths+len(`"paths": {`):]), []byte(`"/admin/webhook"`)) {
		t.Fatal("path order")
	}

	local := now.In(time.Local)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)
	wantStart := today.AddDate(0, 0, -30)
	var parsed any
	if err := json.Unmarshal(doc, &parsed); err != nil {
		t.Fatal(err)
	}
	var starts, ends []string
	collectDates(parsed, &starts, &ends)
	if len(starts) != 3 || len(ends) != 3 {
		t.Fatalf("dates start %d end %d", len(starts), len(ends))
	}
	assertLuxon(t, starts[0], wantStart, 0, 0, 0, 0)
	for _, start := range starts[1:] {
		if start != starts[0] {
			t.Fatalf("start %s", start)
		}
	}
	assertLuxon(t, ends[0], today, 23, 59, 59, int(999*time.Millisecond))
	for _, end := range ends[1:] {
		if end != ends[0] {
			t.Fatalf("end %s", end)
		}
	}
}

func TestDocsPage(t *testing.T) {
	t.Parallel()
	const nonce = "zzNoncezz"
	cfg := &config.Config{MediaMaxFileSizeMB: 8}
	doc := Document(time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC), cfg)
	pageBytes, err := Render(doc, nonce)
	if err != nil {
		t.Fatal(err)
	}
	page := string(pageBytes)
	if strings.Count(page, nonce) != 3 {
		t.Fatalf("nonce count %d", strings.Count(page, nonce))
	}
	if strings.Count(page, "</script>") != 2 {
		t.Fatalf("script closers %d", strings.Count(page, "</script>"))
	}
	if !strings.Contains(page, "<title>Zappaz API — Documentação</title>") {
		t.Fatal("title")
	}
	if !strings.Contains(page, "crossorigin=\"anonymous\"") || !strings.Contains(html.UnescapeString(page), ScalarSRI) {
		t.Fatal("sri")
	}
	if !strings.Contains(page, "@scalar/api-reference@"+ScalarVersion) {
		t.Fatal("scalar version")
	}
	for _, part := range []string{
		`"_integration":"hono"`,
		`"showDeveloperTools":"never"`,
		`"withDefaultFonts":false`,
		`"proxyUrl":""`,
		`"theme":"default"`,
		`"targetKey":"shell"`,
		`"clientKey":"curl"`,
	} {
		if !strings.Contains(page, part) {
			t.Fatalf("config missing %s", part)
		}
	}
	if !strings.Contains(page, `\u003cjid\u003e`) {
		t.Fatal("config left a raw <")
	}
	hostile, err := Render([]byte(`{"description":"</script><script>alert(1)</script>"}`), nonce)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(hostile), "</script>") != 2 || !strings.Contains(string(hostile), `\u003c/script\u003e`) {
		t.Fatalf("hostile config %s", hostile)
	}
}

var luxonTime = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}[+-]\d{2}:\d{2}$`)

func assertLuxon(t *testing.T, got string, day time.Time, hour, min, sec, nsec int) {
	t.Helper()
	if !luxonTime.MatchString(got) || strings.HasSuffix(got, "Z") {
		t.Fatalf("luxon %s", got)
	}
	parsed, err := time.Parse(luxonLayout, got)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Year() != day.Year() || parsed.Month() != day.Month() || parsed.Day() != day.Day() {
		t.Fatalf("day %s want %s", got, day.Format("2006-01-02"))
	}
	if parsed.Hour() != hour || parsed.Minute() != min || parsed.Second() != sec || parsed.Nanosecond() != nsec {
		t.Fatalf("clock %s", got)
	}
	_, off := parsed.Zone()
	_, want := time.Date(day.Year(), day.Month(), day.Day(), hour, min, sec, nsec, time.Local).Zone()
	if off != want {
		t.Fatalf("offset %s %d want %d", got, off, want)
	}
}

func collectDates(v any, starts, ends *[]string) {
	switch n := v.(type) {
	case map[string]any:
		if n["name"] == "startDate" {
			if schema, ok := n["schema"].(map[string]any); ok {
				if def, ok := schema["default"].(string); ok {
					*starts = append(*starts, def)
				}
			}
		}
		if n["name"] == "endDate" {
			if schema, ok := n["schema"].(map[string]any); ok {
				if def, ok := schema["default"].(string); ok {
					*ends = append(*ends, def)
				}
			}
		}
		for _, child := range n {
			collectDates(child, starts, ends)
		}
	case []any:
		for _, child := range n {
			collectDates(child, starts, ends)
		}
	}
}
