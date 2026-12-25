package normalize

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/google/go-cmp/cmp"
)

func TestGoldenFixtures(t *testing.T) {
	entries, err := os.ReadDir("testdata")
	if err != nil {
		t.Fatal(err)
	}
	var inputs []string
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".input.json") {
			inputs = append(inputs, entry.Name())
		}
	}
	if len(inputs) == 0 {
		t.Fatal("no golden inputs")
	}
	changes, err := os.ReadFile(filepath.Join("testdata", "changes.json"))
	if err != nil {
		t.Fatal(err)
	}
	var listed map[string]any
	if err := json.Unmarshal(changes, &listed); err != nil {
		t.Fatal(err)
	}
	for name := range listed {
		if !slices.Contains(inputs, name+".input.json") {
			t.Errorf("changes.json lists %q, which is not a fixture", name)
		}
	}
	for _, name := range inputs {
		fixtureName := strings.TrimSuffix(name, ".input.json")
		t.Run(fixtureName, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			fixture, err := ParseFixture(raw)
			if err != nil {
				t.Fatal(err)
			}
			wantRaw, err := os.ReadFile(filepath.Join("testdata", fixtureName+".ts.json"))
			if err != nil {
				t.Fatalf("missing TS output; run make golden-ts: %v", err)
			}
			var want map[string]any
			if err := json.Unmarshal(wantRaw, &want); err != nil {
				t.Fatal(err)
			}
			got, err := Normalize(fixture.SessionID, fixture.Env, fixture.OwnJID)
			if code, ok := want["error"].(map[string]any); ok {
				var app *apperr.Error
				if !errors.As(err, &app) || string(app.Code) != code["code"] {
					t.Fatalf("error %v, want %v", err, code["code"])
				}
				if want["normalized"] != nil {
					t.Fatal("error case also has a message")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			message, _ := want["normalized"].(map[string]any)
			if err := ApplyGoldenChanges(changes, fixtureName, message); err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(want["normalized"], jsonValue(t, got)); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func TestParseFixtureRejectsUnknownField(t *testing.T) {
	_, err := ParseFixture([]byte(`{"info":{"message":{"noSuchMessage":{}}}}`))
	if err == nil {
		t.Fatal("accepted an unknown field")
	}
}

func jsonValue(t *testing.T, v any) any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}
