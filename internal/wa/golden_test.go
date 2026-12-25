package wa

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/google/go-cmp/cmp"
)

func TestGoldenWebhook(t *testing.T) {
	dir := filepath.Join("normalize", "testdata")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	changes, err := os.ReadFile(filepath.Join(dir, "changes.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".input.json") {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ".input.json")
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		fixture, err := normalize.ParseFixture(raw)
		if err != nil {
			t.Fatal(err)
		}
		if !fixture.WebhookSet {
			continue
		}
		t.Run(name, func(t *testing.T) {
			wantRaw, err := os.ReadFile(filepath.Join(dir, name+".ts.json"))
			if err != nil {
				t.Fatal(err)
			}
			var want map[string]any
			if err := json.Unmarshal(wantRaw, &want); err != nil {
				t.Fatal(err)
			}
			msg, err := normalize.Normalize(fixture.SessionID, fixture.Env, fixture.OwnJID)
			if err != nil {
				t.Fatal(err)
			}
			var ref *StoredRef
			if fixture.Webhook != nil {
				ref = &StoredRef{
					ID:             fixture.Webhook.ID,
					ConversationID: fixture.Webhook.ConversationID,
					MessageID:      fixture.Webhook.MessageID,
				}
			}
			got, err := webhookMessage(msg, ref)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := want["webhook"].(map[string]any)
			if err := normalize.ApplyGoldenChanges(changes, name, body); err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(want["webhook"], jsonAny(t, got)); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func jsonAny(t *testing.T, v any) any {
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
