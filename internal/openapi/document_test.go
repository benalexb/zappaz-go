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
	"github.com/google/go-cmp/cmp"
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

// contractAdditions are the members that the capture does not have. A new entry needs a §29 entry first.
var contractAdditions = []string{
	"/paths/~1api~1v1~1session~1{sessionId}~1message~1{messageId}/patch" + editMentions,
	"/paths/~1api~1v1~1session~1{sessionId}~1conversations~1{conversationId}~1messages~1{messageRecordId}/patch" + editMentions,
	"/paths/~1api~1v1~1session~1{sessionId}~1conversations~1{conversationId}~1members",
	"/paths/~1api~1v1~1session~1{sessionId}~1conversations~1{conversationId}~1messages~1older",
	"/paths/~1api~1v1~1session~1{sessionId}~1message~1{messageId}~1reaction",
	"/paths/~1api~1v1~1session~1{sessionId}~1conversations~1{conversationId}~1messages~1text/post/requestBody/content/application~1json/schema/properties/mentions",
	"/paths/~1api~1v1~1session~1{sessionId}~1conversations~1{conversationId}~1messages~1media/post/requestBody/content/multipart~1form-data/schema/properties/mentions",
}

const editMentions = "/requestBody/content/application~1json/schema/properties/mentions"

// tagNames maps each captured tag to its English name. Two tags never share a name.
var tagNames = map[string]string{
	"Administração":           "Administration",
	"Ações WhatsApp":          "WhatsApp actions",
	"Contatos":                "Contacts",
	"Conversas":               "Conversations",
	"Etiquetas":               "Labels",
	"Grupos":                  "Groups",
	"Mensagens":               "Messages",
	"Mensagens WhatsApp":      "WhatsApp messages",
	"Mensagens rápidas":       "Quick messages",
	"Mídias":                  "Media",
	"Privacidade":             "Privacy",
	"Sessões":                 "Sessions",
	"Sessões administrativas": "Session administration",
	"Usuários":                "Users",
	"Webhooks de sessão":      "Session webhooks",
	"Webhooks globais":        "Global webhooks",
}

// exampleValues maps each captured example to its translation. Any other example must equal the capture.
var exampleValues = map[string]string{
	"/caminho/foto.jpg":                "/path/to/photo.jpg",
	"Aguardando pagamento":             "Awaiting payment",
	"Atendimento":                      "Support",
	"Boas-vindas":                      "Welcome",
	"Catálogo":                         "Catalog",
	"Centro":                           "Downtown",
	"Cliente":                          "Customer",
	"Comercial":                        "Sales",
	"Demonstração":                     "Demo",
	"Disponível para atendimento":      "Available to help",
	"Entre no nosso grupo":             "Join our group",
	"Envie uma mensagem, por favor.":   "Please send a message.",
	"Equipe":                           "Team",
	"Equipe comercial":                 "Sales team",
	"Foto do produto":                  "Product photo",
	"Grupo comercial":                  "Sales group",
	"Importante":                       "Important",
	"Olá!":                             "Hello!",
	"Olá! Como podemos ajudar?":        "Hello! How can we help?",
	"Olá! Texto atualizado.":           "Hello! Updated text.",
	"Priorizar retorno":                "Prioritize the reply",
	"SUBSTITUA_O_SEGREDO":              "REPLACE_WITH_YOUR_SECRET",
	"catalogo.pdf":                     "catalog.pdf",
	"foto.jpg":                         "photo.jpg",
	"https://example.com/catalogo.pdf": "https://example.com/catalog.pdf",
	"https://example.com/foto.jpg":     "https://example.com/photo.jpg",
	"ola":                              "hello",
}

// payloadValues does the same for the JSON examples inside /info/description.
var payloadValues = map[string]string{
	"/api/v1/session/sessao-123/message/ABC123/media/base64": "/api/v1/session/session-123/message/ABC123/media/base64",
	"Assuntos":    "Subjects",
	"Atendimento": "Support",
	"Av. Brigadeiro Faria Lima 3477, São Paulo, SP, Brasil": "Av. Brigadeiro Faria Lima 3477, São Paulo, SP, Brazil",
	"BASE64_JPEG_DA_MINIATURA":                              "THUMBNAIL_JPEG_BASE64",
	"BEGIN:VCARD\nVERSION:3.0\nN:de teste Zappaz;Contato;;;\nFN:undefined\nTEL;type=CELL;type=VOICE;waid=5511999999999:+5511999999999\nEND:VCARD": "BEGIN:VCARD\nVERSION:3.0\nN:test contact;Zappaz;;;\nFN:undefined\nTEL;type=CELL;type=VOICE;waid=5511999999999:+5511999999999\nEND:VCARD",
	"Contato":                     "Zappaz",
	"Contato de teste Zappaz":     "Zappaz test contact",
	"Escolha um assunto:":         "Choose a subject:",
	"Escolha uma opção:":          "Choose an option:",
	"Falar com atendente":         "Talk to an agent",
	"Foto do produto":             "Product photo",
	"MENSAGEM_ORIGINAL123":        "ORIGINAL_MESSAGE123",
	"Olá!":                        "Hello!",
	"Olá! Como posso ajudar?":     "Hello! How can I help?",
	"Pedido":                      "Order",
	"Podemos marcar amanhã?":      "Can we schedule it for tomorrow?",
	"RESPOSTA456":                 "REPLY456",
	"Sim":                         "Yes",
	"Sim, podemos marcar amanhã.": "Yes, we can schedule it for tomorrow.",
	"Ver opções":                  "View options",
	"Você confirma?":              "Do you confirm?",
	"atendente":                   "agent",
	"de teste Zappaz":             "test contact",
	"kxNFXkWqIkMKkv3btw8hMS08lEq1kN+x2oRcGpa2ZP4=": "haOas0XWcv+MqbnGh2863Kz0XufB4tvSQI/TOL1V4H4=",
	"pedido":     "order",
	"sessao-123": "session-123",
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
	found, err := capture.Compare(readCapture(t), raw, contractAdditions...)
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	for _, d := range found {
		was, wasString := d.Captured.(string)
		now, nowString := d.Document.(string)
		change, isChange := contractChanges[d.Pointer]
		want, listed := "", false
		switch {
		case isChange:
			want, listed = change, true
			used[d.Pointer] = true
		case strings.Contains(d.Pointer, "/tags/"):
			want, listed = tagNames[was]
			used[was] = true
		case strings.Contains(d.Pointer, "/example"):
			want, listed = exampleValues[was]
			used[was] = true
		case capture.IsText(d.Pointer):
			want, listed = now, now != ""
		}
		if !wasString || !nowString || !listed || now != want {
			t.Errorf("%s: captured %v, document %v", d.Pointer, d.Captured, d.Document)
		}
	}
	for _, list := range []map[string]string{contractChanges, tagNames, exampleValues} {
		for key := range list {
			if !used[key] {
				t.Errorf("%q is listed but the document does not use its new value", key)
			}
		}
	}
}

// The comparison with the capture does not look into the members that it lists as added.
func TestEditTakesTheMentionsOfASend(t *testing.T) {
	t.Parallel()
	var doc struct {
		Paths map[string]map[string]struct {
			RequestBody struct {
				Content map[string]struct {
					Schema struct {
						Properties map[string]map[string]any `json:"properties"`
					} `json:"schema"`
				} `json:"content"`
			} `json:"requestBody"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	mentions := func(path, method string) map[string]any {
		field := doc.Paths[path][method].RequestBody.Content["application/json"].Schema.Properties["mentions"]
		if field["description"] == nil {
			t.Fatalf("%s %s: mentions %v", method, path, field)
		}
		delete(field, "description")
		return field
	}
	const session = "/api/v1/session/{sessionId}"
	want := mentions(session+"/message/text", "post")
	for _, path := range []string{"/message/{messageId}", "/conversations/{conversationId}/messages/{messageRecordId}"} {
		if diff := cmp.Diff(want, mentions(session+path, "patch")); diff != "" {
			t.Errorf("%s: %s", path, diff)
		}
	}
}

var codeBlock = regexp.MustCompile("(?s)```(json|sh|toml)\n(.*?)\n```")

// sessionHeaders finds the two headers in the examples of zappaz-lite, in JSON, sh and TOML.
// A key restricted to one session does not need them (§29.7, entry 89).
var sessionHeaders = regexp.MustCompile(`,\n *"x-zappaz-preset": "session",\n *"x-zappaz-session-id": "ID_DA_SESSAO"` +
	`| \\\n  --header 'x-zappaz-preset: session' \\\n  --header 'x-zappaz-session-id: ID_DA_SESSAO'` +
	`|\nhttp_headers = \{ "x-zappaz-preset" = "session", "x-zappaz-session-id" = "ID_DA_SESSAO" \}`)

// The payload and client examples live inside a description, where
// TestDocumentMatchesCapture accepts any text. They are still part of the contract.
func TestDescriptionExamplesMatchCapture(t *testing.T) {
	t.Parallel()
	was, now := descriptionBlocks(t, readCapture(t)), descriptionBlocks(t, raw)
	if len(was) == 0 || len(was) != len(now) {
		t.Fatalf("captured %d examples, document %d", len(was), len(now))
	}
	placeholders := strings.NewReplacer("ID_DA_SESSAO", "SESSION_ID", "SUA_API_KEY", "YOUR_API_KEY")
	shortened := 0
	for i := range was {
		for part := range was[i] {
			if short := sessionHeaders.ReplaceAllString(was[i][part], ""); short != was[i][part] {
				was[i][part] = short
				if part == 0 {
					shortened++
				}
			}
		}
		if was[i][1] != "json" {
			if want := placeholders.Replace(was[i][0]); now[i][0] != want {
				t.Errorf("example %d:\n%s\nwant\n%s", i, now[i][0], want)
			}
			continue
		}
		found, err := capture.Compare([]byte(was[i][2]), []byte(now[i][2]))
		if err != nil {
			t.Errorf("example %d: %v", i, err)
		}
		for _, d := range found {
			captured, _ := d.Captured.(string)
			if want, ok := payloadValues[captured]; !ok || d.Document != want {
				t.Errorf("example %d %s: captured %v, document %v", i, d.Pointer, d.Captured, d.Document)
			}
		}
	}
	// Claude Code twice, Codex and OpenCode.
	if shortened != 4 {
		t.Errorf("%d examples lost the session headers", shortened)
	}
}

// web/src/components/layout/app-sidebar.tsx links to this heading.
func TestDocumentKeepsLinkedHeading(t *testing.T) {
	t.Parallel()
	if !bytes.Contains(raw, []byte(`\n# How to configure MCP\n`)) {
		t.Error("the sidebar link /docs#description/how-to-configure-mcp has no heading")
	}
}

func descriptionBlocks(t *testing.T, document []byte) [][]string {
	t.Helper()
	var doc struct {
		Info struct {
			Description string `json:"description"`
		} `json:"info"`
	}
	if err := json.Unmarshal(document, &doc); err != nil {
		t.Fatal(err)
	}
	return codeBlock.FindAllStringSubmatch(doc.Info.Description, -1)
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
