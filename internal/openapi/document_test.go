package openapi

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/testutil/capture"
)

const (
	adminHistory = "/paths/~1admin~1session~1{sessionId}~1send-message-history/get/parameters"
	ownHistory   = "/paths/~1api~1v1~1session~1{sessionId}~1send-message-history/get/parameters"
	webhookLogs  = "/paths/~1api~1v1~1session~1{sessionId}~1webhook~1{webhookId}~1logs/get/parameters"
)

// contractChanges are the values that differ from the capture on purpose (§21.2).
// A new entry needs a §29 entry first.
var contractChanges = map[string]string{
	"/components/securitySchemes/cookieAuth/name": "zappaz.session_token",
	adminHistory + "/1/schema/default":            "__DEFAULT_START_DATE__",
	adminHistory + "/2/schema/default":            "__DEFAULT_END_DATE__",
	ownHistory + "/1/schema/default":              "__DEFAULT_START_DATE__",
	ownHistory + "/2/schema/default":              "__DEFAULT_END_DATE__",
	webhookLogs + "/6/schema/default":             "__DEFAULT_START_DATE__",
	webhookLogs + "/7/schema/default":             "__DEFAULT_END_DATE__",
}

// exampleText lists the translated example values. Any other example must equal the capture.
var exampleText = map[string]bool{
	"/path/to/photo.jpg":              true,
	"Available to help":               true,
	"Awaiting payment":                true,
	"Catalog":                         true,
	"Customer":                        true,
	"Demo":                            true,
	"Downtown":                        true,
	"Hello!":                          true,
	"Hello! How can we help?":         true,
	"Hello! Updated text.":            true,
	"Important":                       true,
	"Join our group":                  true,
	"Please send a message.":          true,
	"Product photo":                   true,
	"REPLACE_WITH_YOUR_SECRET":        true,
	"Sales":                           true,
	"Sales team":                      true,
	"Support":                         true,
	"Team":                            true,
	"Welcome":                         true,
	"catalog.pdf":                     true,
	"hello":                           true,
	"https://example.com/catalog.pdf": true,
	"https://example.com/photo.jpg":   true,
	"photo.jpg":                       true,
}

func readCapture(t *testing.T) []byte {
	t.Helper()
	captured, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", "zappaz-lite-openapi.json"))
	if err != nil {
		t.Fatal(err)
	}
	return captured
}

func TestDocumentMatchesCapture(t *testing.T) {
	t.Parallel()
	found, err := capture.Compare(readCapture(t), raw)
	if err != nil {
		t.Fatal(err)
	}
	changed := map[string]bool{}
	toEnglish, toCaptured := map[string]string{}, map[string]string{}
	for _, d := range found {
		was, wasString := d.Captured.(string)
		now, nowString := d.Document.(string)
		if !wasString || !nowString {
			t.Errorf("%s: captured %v, document %v", d.Pointer, d.Captured, d.Document)
			continue
		}
		want, isChange := contractChanges[d.Pointer]
		switch {
		case isChange:
			changed[d.Pointer] = true
			if now != want {
				t.Errorf("%s: %q, want %q", d.Pointer, now, want)
			}
		case capture.IsText(d.Pointer):
		case strings.Contains(d.Pointer, "/tags/"):
			// Tags group the operations, so a rename must not merge or split them.
			if en, ok := toEnglish[was]; ok && en != now {
				t.Errorf("%s: tag %q is both %q and %q", d.Pointer, was, en, now)
			}
			if pt, ok := toCaptured[now]; ok && pt != was {
				t.Errorf("%s: tag %q covers %q and %q", d.Pointer, now, pt, was)
			}
			toEnglish[was], toCaptured[now] = now, was
		case strings.Contains(d.Pointer, "/example/") && exampleText[now]:
		default:
			t.Errorf("%s: captured %q, document %q", d.Pointer, was, now)
		}
	}
	for pointer := range contractChanges {
		if !changed[pointer] {
			t.Errorf("%s is listed but equals the capture", pointer)
		}
	}
}

var jsonBlock = regexp.MustCompile("(?s)```json\n(.*?)\n```")

// The payload examples live inside a description, where TestDocumentMatchesCapture
// accepts any text. Their keys and value types are still part of the contract.
func TestPayloadExamplesMatchCapture(t *testing.T) {
	t.Parallel()
	was, now := descriptionBlocks(t, readCapture(t)), descriptionBlocks(t, raw)
	if len(was) == 0 || len(was) != len(now) {
		t.Fatalf("captured %d examples, document %d", len(was), len(now))
	}
	for i := range was {
		found, err := capture.Compare(was[i], now[i])
		if err != nil {
			t.Errorf("example %d: %v", i, err)
		}
		for _, d := range found {
			_, wasString := d.Captured.(string)
			_, nowString := d.Document.(string)
			if !wasString || !nowString {
				t.Errorf("example %d %s: captured %v, document %v", i, d.Pointer, d.Captured, d.Document)
			}
		}
	}
}

func descriptionBlocks(t *testing.T, document []byte) [][]byte {
	t.Helper()
	var doc struct {
		Info struct {
			Description string `json:"description"`
		} `json:"info"`
	}
	if err := json.Unmarshal(document, &doc); err != nil {
		t.Fatal(err)
	}
	var blocks [][]byte
	for _, match := range jsonBlock.FindAllStringSubmatch(doc.Info.Description, -1) {
		blocks = append(blocks, []byte(match[1]))
	}
	return blocks
}

func TestDocumentIsEnglish(t *testing.T) {
	t.Parallel()
	for name, body := range map[string][]byte{"openapi.json": raw, "scalar.html.tmpl": []byte(scalarTemplate)} {
		if got := capture.Portuguese(body); got != "" {
			t.Errorf("%s has Portuguese text: %s", name, got)
		}
	}
	for _, word := range []string{"Zappaz Lite", "Baileys", "Socket.IO", "Better Auth", "better-auth"} {
		if bytes.Contains(raw, []byte(word)) {
			t.Errorf("openapi.json still names %q", word)
		}
	}
}
