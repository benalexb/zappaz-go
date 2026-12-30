package mcpserver

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

//go:embed tools/user.json
var userToolsJSON []byte

//go:embed tools/session.json
var sessionToolsJSON []byte

// Backend is the app surface MCP tools call. This package does not import wa, httpapi, or whatsmeow.
type Backend interface {
	Allow(ctx context.Context, userID, role, sessionID string) error
	Gate(ctx context.Context, sessionID string) (enabled, connected bool, err error)

	ListSessions(ctx context.Context, userID, role string, args map[string]any) (any, error)
	CreateSession(ctx context.Context, userID, role string, data map[string]any) (any, error)
	GetSession(ctx context.Context, userID, role, sessionID string) (any, error)
	UpdateSession(ctx context.Context, userID, role, sessionID string, data map[string]any) (any, error)
	DeleteSession(ctx context.Context, userID, role, sessionID string) (any, error)
	ConnectSession(ctx context.Context, userID, role, sessionID string) (any, error)
	LogoutSession(ctx context.Context, userID, role, sessionID string) (any, error)

	ListWebhooks(ctx context.Context, sessionID string, args map[string]any) (any, error)
	CreateWebhook(ctx context.Context, sessionID string, data map[string]any) (any, error)
	ListWebhookLogs(ctx context.Context, sessionID, webhookID string, args map[string]any) (any, error)
	GetWebhookLog(ctx context.Context, sessionID, webhookID, logID string) (any, error)
	RetryWebhookLog(ctx context.Context, sessionID, webhookID, logID string) (any, error)
	UpdateWebhook(ctx context.Context, sessionID, webhookID string, data map[string]any) (any, error)
	DeleteWebhook(ctx context.Context, sessionID, webhookID string) (any, error)

	SendMessage(ctx context.Context, sessionID, kind string, data map[string]any) (any, error)
	// CreateMediaUpload gives a link for one file of kind image, video, audio or document and of at most size bytes.
	CreateMediaUpload(ctx context.Context, sessionID, kind string, size int64) (any, error)
	DeleteMessage(ctx context.Context, sessionID, messageID string) (any, error)
	EditMessage(ctx context.Context, sessionID, messageID string, data map[string]any) (any, error)
	ListConversations(ctx context.Context, sessionID, query, labelID string, limit int, cursor string) (any, error)
	ListMessages(ctx context.Context, sessionID, conversationID string, limit int, before, after string) (any, error)
	// SearchMessages gets the arguments as the schema of the tool has checked them.
	SearchMessages(ctx context.Context, sessionID string, args map[string]any) (any, error)
	GetMessageMedia(ctx context.Context, sessionID, conversationID, messageID string) (any, error)
	CreateMediaDownload(ctx context.Context, sessionID, conversationID, messageID string) (any, error)
	// TranscribeVoiceMessage uses the AI provider of userID, who can be somebody else than the owner of the session.
	TranscribeVoiceMessage(ctx context.Context, userID, sessionID, conversationID, messageID string) (any, error)
	SendReaction(ctx context.Context, sessionID, conversationID, messageID, emoji string) (any, error)
	FetchOlderMessages(ctx context.Context, sessionID, conversationID string) (any, error)
	MarkConversation(ctx context.Context, sessionID, conversationID string, read bool) (any, error)
	ListLabels(ctx context.Context, sessionID string) (any, error)
	SetConversationLabels(ctx context.Context, sessionID, conversationID string, labelIDs []string) (any, error)
	ListContacts(ctx context.Context, sessionID, query string, limit int, cursor string) (any, error)
	SaveContact(ctx context.Context, sessionID string, data map[string]any) (any, error)
	ListGroups(ctx context.Context, sessionID string) (any, error)
	GroupParticipants(ctx context.Context, sessionID, groupID string) (any, error)
	ListGroupMessages(ctx context.Context, sessionID, groupID string, limit int, before, after string) (any, error)
	CreateGroup(ctx context.Context, sessionID string, data map[string]any) (any, error)
	UpdateGroup(ctx context.Context, sessionID, groupID string, data map[string]any) (any, error)
	ChangeParticipants(ctx context.Context, sessionID, groupID, action string, participants []string) (any, error)
	SendGroupInvite(ctx context.Context, sessionID, groupID string, data map[string]any) (any, error)
	UpdateGroupPicture(ctx context.Context, sessionID string, data map[string]any) (any, error)
	GetDisplayPicture(ctx context.Context, sessionID, identifier string) (any, error)
	UpdateDisplayPicture(ctx context.Context, sessionID string, data map[string]any) (any, error)
	UpdateProfileStatus(ctx context.Context, sessionID, status string) (any, error)
	UpdateProfileName(ctx context.Context, sessionID, name string) (any, error)
	IsOnWhatsApp(ctx context.Context, sessionID, jid string) (any, error)
	GetAbout(ctx context.Context, sessionID, jid string) (any, error)
	BlockContact(ctx context.Context, sessionID, jid string) (any, error)
	UnblockContact(ctx context.Context, sessionID, jid string) (any, error)
}

// ImageResult is a tool result that shows an image. Info is the text that goes with it.
type ImageResult struct {
	Data     []byte
	MimeType string
	Info     any
}

// LinkResult is a tool result with a link to a file. Info is the text that goes with it, and has the link too.
type LinkResult struct {
	URI      string
	Name     string
	MimeType string
	Info     any
}

// linkVersion is the first protocol version with resource links. A client of an older one can refuse the whole result.
const linkVersion = "2025-06-18"

type toolFunc func(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error)

// actionTools is filled by tools_actions.go init. It is allocated here, before any init,
// so that file can insert handlers and this package still links when the file is absent.
var actionTools = map[string]toolFunc{}

var sessionTools = map[string]toolFunc{}

type catalogTool struct {
	Name        string               `json:"name"`
	Description string               `json:"description"`
	InputSchema json.RawMessage      `json:"inputSchema"`
	Annotations *mcp.ToolAnnotations `json:"annotations"`
}

var (
	userCatalog    []catalogTool
	sessionCatalog []catalogTool
	schemaCache    map[string]*jsonSchema
)

func init() {
	userCatalog = mustCatalog(userToolsJSON)
	sessionCatalog = mustCatalog(sessionToolsJSON)
	schemaCache = make(map[string]*jsonSchema, len(userCatalog)+len(sessionCatalog))
	loadCatalog(presetUser, userCatalog)
	loadCatalog(presetSession, sessionCatalog)
}

func mustCatalog(raw []byte) []catalogTool {
	var tools []catalogTool
	if err := json.Unmarshal(raw, &tools); err != nil {
		panic(fmt.Errorf("mcp catalog: %w", err))
	}
	return tools
}

func loadCatalog(preset string, catalog []catalogTool) {
	seen := make(map[string]struct{}, len(catalog))
	for _, tool := range catalog {
		if _, ok := seen[tool.Name]; ok {
			panic("duplicate mcp tool " + tool.Name)
		}
		seen[tool.Name] = struct{}{}
		compiled, err := compileSchema(tool.InputSchema)
		if err != nil {
			panic(fmt.Errorf("mcp tool %s: %w", tool.Name, err))
		}
		schemaCache[schemaKey(preset, tool.Name)] = compiled
		if _, err := compactJSON(tool.InputSchema); err != nil {
			panic(fmt.Errorf("mcp tool %s: %w", tool.Name, err))
		}
		if tool.Name == "get_webhook_logs" {
			_ = withLogDates(tool.InputSchema)
		}
	}
}

func schemaKey(preset, name string) string {
	return preset + "\x00" + name
}

// registerTools adds the tools of a preset. Without webhooks, a call of one of those tools by name fails too.
func registerTools(server *mcp.Server, backend Backend, preset string, webhooks bool) {
	catalog := userCatalog
	if preset == presetSession {
		catalog = sessionCatalog
	}
	for _, tool := range catalog {
		if !webhooks && strings.Contains(tool.Name, "webhook") {
			continue
		}
		// Pretty schemas contain newlines. SSE writes one data line, so a newline would split the event.
		// Compact keeps every key and token; only insignificant whitespace changes.
		schema := advertisedSchema(tool)
		handler := sessionTools[tool.Name]
		if handler == nil {
			handler = actionTools[tool.Name]
		}
		name := tool.Name
		server.AddTool(&mcp.Tool{
			Name:        tool.Name,
			Description: tool.Description,
			InputSchema: schema,
			Annotations: tool.Annotations,
		}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return callTool(ctx, backend, preset, name, schema, handler, req), nil
		})
	}
}

func advertisedSchema(tool catalogTool) json.RawMessage {
	raw := json.RawMessage(bytes.Clone(tool.InputSchema))
	if tool.Name == "get_webhook_logs" {
		raw = withLogDates(raw)
	}
	out, err := compactJSON(raw)
	if err != nil {
		panic(fmt.Errorf("mcp tool %s schema: %w", tool.Name, err))
	}
	return out
}

func compactJSON(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Captured defaults in the embedded files. Per-request dates replace these tokens only.
const (
	capturedLogStart = "2026-11-01T00:00:00.000+00:00"
	capturedLogEnd   = "2026-12-01T23:59:59.999+00:00"
)

func withLogDates(raw json.RawMessage) json.RawMessage {
	start, end := logDates(clock.Now())
	out := bytes.Clone([]byte(raw))
	out = replaceOnce(out, `"`+capturedLogStart+`"`, `"`+start+`"`)
	return replaceOnce(out, `"`+capturedLogEnd+`"`, `"`+end+`"`)
}

func replaceOnce(raw []byte, old, next string) []byte {
	if old == next {
		return raw
	}
	count := bytes.Count(raw, []byte(old))
	if count != 1 {
		panic(fmt.Sprintf("mcp date default %s found %d times", old, count))
	}
	return bytes.Replace(raw, []byte(old), []byte(next), 1)
}

func logDates(now time.Time) (string, string) {
	now = now.UTC()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -30)
	end := time.Date(now.Year(), now.Month(), now.Day(), 23, 59, 59, 999_000_000, time.UTC)
	// Layout Z07:00 prints "Z" for UTC. The numeric offset prints "+00:00", matching Luxon toISO.
	const layout = "2006-01-02T15:04:05.000-07:00"
	return start.Format(layout), end.Format(layout)
}

type toolKind struct {
	scoped      bool
	connected   bool
	enabledOnly bool
}

func classify(name string) toolKind {
	switch name {
	case "list_sessions", "create_session":
		return toolKind{}
	case "get_session", "update_session", "delete_session",
		"get_webhooks", "create_webhook", "get_webhook_logs", "get_webhook_log",
		"retry_webhook_log", "update_webhook", "delete_webhook",
		"list_conversations", "list_messages", "search_messages", "get_message_media", "create_media_download", "transcribe_voice_message", "list_group_messages", "mark_conversation",
		"list_labels", "set_conversation_labels", "list_contacts", "save_contact":
		return toolKind{scoped: true}
	case "connect_session", "logout_session":
		return toolKind{scoped: true, enabledOnly: true}
	default:
		return toolKind{scoped: true, connected: true}
	}
}

func callTool(ctx context.Context, backend Backend, preset, name string, schema json.RawMessage, handler toolFunc, req *mcp.CallToolRequest) (result *mcp.CallToolResult) {
	// The SDK runs a tool in its own goroutine, outside the recover of the HTTP server, so a panic would end the process.
	defer func() {
		if p := recover(); p != nil {
			slog.Error("MCP tool panic", "tool", name, "err", p, "trace", string(debug.Stack()))
			result = toolError("Unable to complete operation")
		}
	}()
	args, err := decodeArgs(rawArguments(req))
	if err != nil {
		return toolFailure(name, err)
	}
	compiled, err := schemaFor(preset, name, schema)
	if err != nil {
		return toolFailure(name, err)
	}
	kind := classify(name)
	sessionID, err := resolveSession(ctx, preset, kind, args)
	if err != nil {
		return toolFailure(name, err)
	}
	if kind.scoped && sessionID == "" {
		// No access to check, so the bad sessionId is reported together with the other problems.
		return toolFailure(name, applyToolSchema(compiled, args))
	}
	if err = checkAccess(ctx, backend, preset, sessionID, kind); err != nil {
		return toolFailure(name, err)
	}
	if err = checkGate(ctx, backend, sessionID, kind); err != nil {
		return toolFailure(name, err)
	}
	if err = applyToolSchema(compiled, args); err != nil {
		return toolFailure(name, err)
	}
	delete(args, "sessionId")
	if handler == nil {
		return toolError("Unable to complete operation")
	}
	value, err := handler(ctx, backend, sessionID, args)
	if err != nil {
		return toolFailure(name, nestIssues(args, err))
	}
	ok, err := toolSuccess(value, protocolVersion(req))
	if err != nil {
		return toolFailure(name, err)
	}
	return ok
}

func rawArguments(req *mcp.CallToolRequest) json.RawMessage {
	if req == nil || req.Params == nil {
		return nil
	}
	return req.Params.Arguments
}

func decodeArgs(raw json.RawMessage) (map[string]any, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return map[string]any{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil || dec.More() {
		return nil, invalidArguments([]apperr.Issue{typeIssue("", "object", "undefined")})
	}
	args, ok := normalizeNumbers(value).(map[string]any)
	if !ok {
		return nil, invalidArguments([]apperr.Issue{typeIssue("", "object", jsonKind(value))})
	}
	// The schema cannot say that this one is trimmed before its length is checked.
	if text, ok := args["sessionId"].(string); ok {
		args["sessionId"] = jsutil.Trim(text)
	}
	return args, nil
}

// maxSafeInteger is Number.MAX_SAFE_INTEGER, the limit of zod's int().
const maxSafeInteger = 1<<53 - 1

// normalizeNumbers rewrites whole numbers as plain digits. JSON has one number type, so 50, 50.0
// and 5e1 are the same argument, and the code that reads it later parses or forwards the text.
func normalizeNumbers(v any) any {
	switch val := v.(type) {
	case map[string]any:
		for key, item := range val {
			val[key] = normalizeNumbers(item)
		}
	case []any:
		for i, item := range val {
			val[i] = normalizeNumbers(item)
		}
	case json.Number:
		if f := numberValue(val); f == math.Trunc(f) && math.Abs(f) <= maxSafeInteger {
			return json.Number(strconv.FormatInt(int64(f), 10))
		}
	}
	return v
}

// numberValue reads a number as JavaScript does. The decoder has checked the syntax, so the only
// possible error is a number out of range, which ParseFloat returns as infinity.
func numberValue(n json.Number) float64 {
	f, _ := strconv.ParseFloat(n.String(), 64)
	return f
}

// resolveSession returns the session of the call. It is "" when the caller sent no usable sessionId.
func resolveSession(ctx context.Context, preset string, kind toolKind, args map[string]any) (string, error) {
	if !kind.scoped {
		return "", nil
	}
	if preset == presetSession {
		state := accessFrom(ctx)
		if state == nil || state.session == nil || state.session.ID == "" {
			return "", apperr.Unauthorized("Access denied")
		}
		return state.session.ID, nil
	}
	sessionID, _ := args["sessionId"].(string)
	return sessionID, nil
}

func checkAccess(ctx context.Context, backend Backend, preset, sessionID string, kind toolKind) error {
	if preset != presetUser || !kind.scoped {
		return nil
	}
	state := accessFrom(ctx)
	if state == nil || state.user == nil || state.user.User.ID == "" {
		return apperr.Unauthorized("Access denied")
	}
	return backend.Allow(ctx, state.user.User.ID, state.user.User.Role, sessionID)
}

func checkGate(ctx context.Context, backend Backend, sessionID string, kind toolKind) error {
	if !kind.connected && !kind.enabledOnly {
		return nil
	}
	enabled, connected, err := backend.Gate(ctx, sessionID)
	if err != nil {
		return err
	}
	if !enabled {
		return apperr.New(http.StatusBadRequest, apperr.CodeSessionNotEnabled, "Session not enabled")
	}
	if kind.connected && !connected {
		return apperr.New(http.StatusBadRequest, apperr.CodeSessionNotConnected, "Session not connected")
	}
	return nil
}

func schemaFor(preset, name string, advertised json.RawMessage) (*jsonSchema, error) {
	if name == "get_webhook_logs" {
		return compileSchema(advertised)
	}
	if s := schemaCache[schemaKey(preset, name)]; s != nil {
		return s, nil
	}
	return compileSchema(advertised)
}

// protocolVersion is the version that the client declares, or "", which stands for one before linkVersion.
func protocolVersion(req *mcp.CallToolRequest) string {
	if req == nil || req.Extra == nil {
		return ""
	}
	return req.Extra.Header.Get("Mcp-Protocol-Version")
}

func toolSuccess(result any, version string) (*mcp.CallToolResult, error) {
	var extra mcp.Content
	switch value := result.(type) {
	case ImageResult:
		result, extra = value.Info, &mcp.ImageContent{Data: value.Data, MIMEType: value.MimeType}
	case LinkResult:
		result = value.Info
		if version >= linkVersion {
			extra = &mcp.ResourceLink{URI: value.URI, Name: value.Name, MIMEType: value.MimeType}
		}
	}
	if isNil(result) {
		result = map[string]string{"status": "success"}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(result); err != nil {
		return nil, err
	}
	content := []mcp.Content{&mcp.TextContent{Text: strings.TrimSuffix(buf.String(), "\n")}}
	if extra != nil {
		content = append(content, extra)
	}
	return &mcp.CallToolResult{Content: content}, nil
}

func toolError(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}
}

func toolFailure(name string, err error) *mcp.CallToolResult {
	if err == nil {
		return toolError("Unable to complete operation")
	}
	var appErr *apperr.Error
	if errors.As(err, &appErr) {
		if appErr.Cause != nil && strings.HasPrefix(string(appErr.Code), "AI_") { // as httpapi.logFailure
			slog.Warn("MCP tool failed", "tool", name, "err", err, "cause", appErr.Cause)
		}
		if len(appErr.Issues) > 0 {
			return toolError(argumentText(name, appErr.Issues))
		}
		if appErr.Message == "" {
			return toolError("Unable to complete operation")
		}
		return toolError(appErr.Message)
	}
	if err.Error() == "Access denied" {
		return toolError("Access denied")
	}
	slog.Error("MCP tool failed", "tool", name)
	return toolError("Unable to complete operation")
}

// The text goes to a language model, and a body of a few megabytes can hold millions of problems.
const (
	maxProblems   = 20  // problems in one text
	maxNames      = 20  // unknown keys in one problem
	maxNameLength = 100 // UTF-16 units of a name that the caller chose
)

// problems holds one problem more than the text lists, which shows that there are others.
type problems []apperr.Issue

func (p *problems) add(issues ...apperr.Issue) {
	*p = append(*p, issues[:min(len(issues), maxProblems+1-len(*p))]...)
}

// full tells a validator to stop: more problems would not change the answer.
func (p *problems) full() bool { return len(*p) > maxProblems }

func invalidArguments(issues []apperr.Issue) error {
	err := apperr.Validation("")
	err.Issues = issues
	return err
}

// argumentText is what the MCP library of zappaz-lite answers: the problems, each after the path of its argument.
// zappaz-lite lists all of them.
func argumentText(tool string, issues []apperr.Issue) string {
	var text strings.Builder
	text.WriteString("Input validation error: Invalid arguments for tool " + tool + ": ")
	for i, issue := range issues {
		if i == maxProblems {
			text.WriteString(", and more")
			break
		}
		if i > 0 {
			text.WriteString(", ")
		}
		if issue.Path != "" {
			text.WriteString(issue.Path + ": ")
		}
		text.WriteString(issue.Message)
	}
	return text.String()
}

// nestIssues completes the paths of the problems that a backend validator found.
// The backend receives the data argument alone, so its paths start inside it.
func nestIssues(args map[string]any, err error) error {
	var appErr *apperr.Error
	if _, nested := args["data"].(map[string]any); !nested || !errors.As(err, &appErr) || len(appErr.Issues) == 0 {
		return err
	}
	var issues problems
	for _, issue := range appErr.Issues {
		if issues.full() {
			break
		}
		if issue.Path == "" {
			issue.Path = "data"
		} else {
			issue.Path = joinPath("data", issue.Path)
		}
		issues.add(issue)
	}
	return invalidArguments(issues)
}

func isNil(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}

func jsonKind(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "boolean"
	case json.Number:
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	default:
		return "unknown"
	}
}

type additionalMode int

const (
	additionalStrip additionalMode = iota
	additionalReject
	additionalAllow
	additionalSchemaMode
)

type schemaProp struct {
	name   string
	schema *jsonSchema
}

type jsonSchema struct {
	typ              string
	props            []schemaProp
	propIndex        map[string]*schemaProp
	required         map[string]struct{}
	additional       additionalMode
	additionalSchema *jsonSchema
	items            *jsonSchema
	propertyNames    *jsonSchema
	anyOf            []*jsonSchema
	enum             []any
	hasEnum          bool
	hasDefault       bool
	def              any
	minLength        *int
	maxLength        *int
	minItems         *int
	maxItems         *int
	minimum          *float64
	maximum          *float64
	exclusiveMin     *float64
	exclusiveMax     *float64
	pattern          *regexp.Regexp
	format           string
}

func compileSchema(raw json.RawMessage) (*jsonSchema, error) {
	s, err := parseSchema(raw)
	if err != nil {
		return nil, err
	}
	if s.typ != "object" {
		return nil, fmt.Errorf("root type %q", s.typ)
	}
	return s, nil
}

func decodeJSON(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, err
	}
	return value, nil
}

func parseSchema(raw json.RawMessage) (*jsonSchema, error) {
	v, err := decodeJSON(raw)
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("schema is %T", v)
	}
	// The nested schemas stay raw: a decoded map loses the order of the properties.
	var nested struct {
		Properties, AdditionalProperties, Items, PropertyNames json.RawMessage
		AnyOf                                                  []json.RawMessage
	}
	if err := json.Unmarshal(raw, &nested); err != nil {
		return nil, err
	}
	s := &jsonSchema{}
	if raw, ok := m["type"].(string); ok {
		s.typ = raw
	}
	if err := parseProps(s, nested.Properties); err != nil {
		return nil, err
	}
	if err := parseRequired(s, m["required"]); err != nil {
		return nil, err
	}
	if err := parseAdditional(s, m["additionalProperties"], nested.AdditionalProperties); err != nil {
		return nil, err
	}
	if raw, ok := m["items"]; ok {
		if _, isArray := raw.([]any); isArray {
			return nil, errors.New("tuple items are not supported")
		}
		child, err := parseSchema(nested.Items)
		if err != nil {
			return nil, fmt.Errorf("items: %w", err)
		}
		s.items = child
	}
	if nested.PropertyNames != nil {
		child, err := parseSchema(nested.PropertyNames)
		if err != nil {
			return nil, fmt.Errorf("propertyNames: %w", err)
		}
		s.propertyNames = child
	}
	for i, item := range nested.AnyOf {
		child, err := parseSchema(item)
		if err != nil {
			return nil, fmt.Errorf("anyOf %d: %w", i, err)
		}
		s.anyOf = append(s.anyOf, child)
	}
	if raw, ok := m["enum"]; ok {
		list, ok := raw.([]any)
		if !ok {
			return nil, fmt.Errorf("enum is %T", raw)
		}
		s.hasEnum = true
		s.enum = list
	}
	if raw, ok := m["default"]; ok {
		s.hasDefault = true
		s.def = raw
	}
	if s.minLength, err = optionalInt(m, "minLength"); err != nil {
		return nil, err
	}
	if s.maxLength, err = optionalInt(m, "maxLength"); err != nil {
		return nil, err
	}
	if s.minItems, err = optionalInt(m, "minItems"); err != nil {
		return nil, err
	}
	if s.maxItems, err = optionalInt(m, "maxItems"); err != nil {
		return nil, err
	}
	if s.minimum, err = optionalFloat(m, "minimum"); err != nil {
		return nil, err
	}
	if s.maximum, err = optionalFloat(m, "maximum"); err != nil {
		return nil, err
	}
	if s.exclusiveMin, err = optionalFloat(m, "exclusiveMinimum"); err != nil {
		return nil, err
	}
	if s.exclusiveMax, err = optionalFloat(m, "exclusiveMaximum"); err != nil {
		return nil, err
	}
	if raw, ok := m["pattern"].(string); ok {
		re, err := regexp.Compile(raw)
		if err != nil {
			return nil, fmt.Errorf("pattern %q: %w", raw, err)
		}
		s.pattern = re
	}
	if raw, ok := m["format"].(string); ok {
		s.format = raw
	}
	return s, nil
}

// parseProps keeps the order of the schema, which is the order in which problems are reported.
func parseProps(s *jsonSchema, raw json.RawMessage) error {
	if raw == nil {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if open, err := dec.Token(); err != nil || open != json.Delim('{') {
		return errors.New("properties is not an object")
	}
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return fmt.Errorf("properties: %w", err)
		}
		name, ok := token.(string)
		if !ok {
			return fmt.Errorf("property name is %T", token)
		}
		var item json.RawMessage
		if err := dec.Decode(&item); err != nil {
			return fmt.Errorf("property %s: %w", name, err)
		}
		child, err := parseSchema(item)
		if err != nil {
			return fmt.Errorf("property %s: %w", name, err)
		}
		s.props = append(s.props, schemaProp{name: name, schema: child})
	}
	s.propIndex = make(map[string]*schemaProp, len(s.props))
	for i := range s.props {
		s.propIndex[s.props[i].name] = &s.props[i]
	}
	return nil
}

func parseRequired(s *jsonSchema, raw any) error {
	if raw == nil {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		return fmt.Errorf("required is %T", raw)
	}
	s.required = make(map[string]struct{}, len(list))
	for _, item := range list {
		name, ok := item.(string)
		if !ok {
			return fmt.Errorf("required entry %T", item)
		}
		s.required[name] = struct{}{}
	}
	return nil
}

func parseAdditional(s *jsonSchema, value any, raw json.RawMessage) error {
	switch ap := value.(type) {
	case nil:
		return nil
	case bool:
		if ap {
			s.additional = additionalAllow
			return nil
		}
		s.additional = additionalReject
		return nil
	case map[string]any:
		child, err := parseSchema(raw)
		if err != nil {
			return fmt.Errorf("additionalProperties: %w", err)
		}
		s.additional = additionalSchemaMode
		s.additionalSchema = child
		return nil
	default:
		return fmt.Errorf("additionalProperties is %T", value)
	}
}

func optionalInt(m map[string]any, key string) (*int, error) {
	raw, ok := m[key]
	if !ok {
		return nil, nil
	}
	n, ok := raw.(json.Number)
	if !ok {
		return nil, fmt.Errorf("%s is not a number", key)
	}
	parsed, err := strconv.Atoi(n.String())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}
	return &parsed, nil
}

func optionalFloat(m map[string]any, key string) (*float64, error) {
	raw, ok := m[key]
	if !ok {
		return nil, nil
	}
	f, ok := asFloat(raw)
	if !ok {
		return nil, fmt.Errorf("%s is not a number", key)
	}
	return &f, nil
}

func asFloat(v any) (float64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		f, ok := v.(float64)
		if !ok || math.IsInf(f, 0) || math.IsNaN(f) {
			return 0, false
		}
		return f, true
	}
	f, err := n.Float64()
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, false
	}
	return f, true
}

func applyToolSchema(s *jsonSchema, args map[string]any) error {
	var issues problems
	validateValue(&issues, s, args, "")
	if len(issues) == 0 {
		stringifyPagination(args)
		return nil
	}
	return invalidArguments(issues)
}

func stringifyPagination(args map[string]any) {
	for _, key := range []string{"page", "pageSize"} {
		n, ok := args[key].(json.Number)
		if !ok {
			continue
		}
		args[key] = n.String()
	}
}

func validateValue(out *problems, s *jsonSchema, v any, path string) {
	if s == nil {
		return
	}
	if len(s.anyOf) > 0 && s.typ == "" {
		validateAnyOf(out, s, v, path)
		return
	}
	if s.hasEnum {
		out.add(checkEnum(s, v, path)...)
		return
	}
	if s.typ != "" {
		if issues := checkType(s, v, path); len(issues) > 0 {
			out.add(issues...)
			return
		}
	}
	switch s.typ {
	case "object":
		validateObject(out, s, v.(map[string]any), path)
	case "array":
		validateArray(out, s, v.([]any), path)
	case "string":
		out.add(validateString(s, v.(string), path)...)
	case "integer", "number":
		out.add(validateNumber(s, v.(json.Number), path)...)
	}
}

// validateAnyOf reports the problems of the first alternative when none fits.
// Each one gets a list of its own: in a list that is already full, a wrong alternative would add nothing and look right.
func validateAnyOf(out *problems, s *jsonSchema, v any, path string) {
	var first problems
	for i, sub := range s.anyOf {
		var issues problems
		validateValue(&issues, sub, cloneJSON(v), path)
		if len(issues) == 0 {
			return
		}
		if i == 0 {
			first = issues
		}
	}
	out.add(first...)
}

func validateObject(out *problems, s *jsonSchema, args map[string]any, path string) {
	var unknown []string
	for key := range args {
		if s.propIndex[key] == nil {
			unknown = append(unknown, key)
		}
	}
	sort.Strings(unknown)
	for _, prop := range s.props {
		if out.full() {
			return
		}
		val, ok := args[prop.name]
		child := joinPath(path, prop.name)
		if !ok && !prop.schema.hasDefault {
			if _, req := s.required[prop.name]; req {
				out.add(missingIssue(child, prop.schema))
			}
			continue
		}
		if !ok {
			val = cloneJSON(prop.schema.def)
			args[prop.name] = val
		}
		validateValue(out, prop.schema, val, child)
	}
	switch s.additional {
	case additionalReject:
		if len(unknown) > 0 {
			out.add(apperr.Issue{Path: path, Code: "unrecognized_keys", Message: unrecognized(unknown)})
		}
	case additionalSchemaMode:
		for _, key := range unknown {
			if out.full() {
				return
			}
			child := joinPath(path, shortName(key))
			var badKey problems
			validateValue(&badKey, s.propertyNames, key, child)
			if len(badKey) > 0 {
				out.add(apperr.Issue{Path: child, Code: "invalid_key", Message: "Invalid key in record"})
				continue
			}
			validateValue(out, s.additionalSchema, args[key], child)
		}
	case additionalStrip:
		for _, key := range unknown {
			delete(args, key)
		}
	}
}

func validateArray(out *problems, s *jsonSchema, arr []any, path string) {
	if s.maxItems != nil && len(arr) > *s.maxItems {
		// Like zod, an oversized array is refused without checking its items.
		out.add(apperr.Issue{
			Path: path, Code: "too_big",
			Message: fmt.Sprintf("Too big: expected array to have <=%d items", *s.maxItems),
		})
		return
	}
	if s.minItems != nil && len(arr) < *s.minItems {
		out.add(apperr.Issue{
			Path: path, Code: "too_small",
			Message: fmt.Sprintf("Too small: expected array to have >=%d items", *s.minItems),
		})
	}
	if s.items == nil {
		return
	}
	for i, item := range arr {
		if out.full() {
			return
		}
		validateValue(out, s.items, item, indexPath(path, i))
	}
}

func validateString(s *jsonSchema, val, path string) []apperr.Issue {
	n := jsutil.LenUTF16(val)
	var issues []apperr.Issue
	if s.format == "uri" && !absoluteURI(val) {
		issues = append(issues, apperr.Issue{Path: path, Code: "invalid_format", Message: "Invalid URL"})
	}
	if s.minLength != nil && n < *s.minLength {
		issues = append(issues, apperr.Issue{
			Path: path, Code: "too_small",
			Message: fmt.Sprintf("Too small: expected string to have >=%d characters", *s.minLength),
		})
	}
	if s.maxLength != nil && n > *s.maxLength {
		issues = append(issues, apperr.Issue{
			Path: path, Code: "too_big",
			Message: fmt.Sprintf("Too big: expected string to have <=%d characters", *s.maxLength),
		})
	}
	if s.pattern != nil && !s.pattern.MatchString(val) {
		issues = append(issues, apperr.Issue{
			Path: path, Code: "invalid_format",
			Message: "Invalid string: must match pattern /" + s.pattern.String() + "/",
		})
	}
	return issues
}

func validateNumber(s *jsonSchema, n json.Number, path string) []apperr.Issue {
	f := numberValue(n)
	var issues []apperr.Issue
	if s.typ == "integer" && f < -maxSafeInteger {
		issues = append(issues, numberBound(path, "too_small", "int", ">=", -maxSafeInteger))
	}
	if s.typ == "integer" && f > maxSafeInteger {
		issues = append(issues, numberBound(path, "too_big", "int", "<=", maxSafeInteger))
	}
	if s.minimum != nil && f < *s.minimum {
		issues = append(issues, numberBound(path, "too_small", "number", ">=", *s.minimum))
	}
	if s.exclusiveMin != nil && f <= *s.exclusiveMin {
		issues = append(issues, numberBound(path, "too_small", "number", ">", *s.exclusiveMin))
	}
	// An integer without a maximum of its own has the limit above in the schema.
	if s.maximum != nil && *s.maximum != maxSafeInteger && f > *s.maximum {
		issues = append(issues, numberBound(path, "too_big", "number", "<=", *s.maximum))
	}
	if s.exclusiveMax != nil && f >= *s.exclusiveMax {
		issues = append(issues, numberBound(path, "too_big", "number", "<", *s.exclusiveMax))
	}
	return issues
}

func numberBound(path, code, kind, op string, limit float64) apperr.Issue {
	word := "small"
	if code == "too_big" {
		word = "big"
	}
	return apperr.Issue{
		Path: path, Code: code,
		Message: fmt.Sprintf("Too %s: expected %s to be %s%s", word, kind, op, strconv.FormatFloat(limit, 'f', -1, 64)),
	}
}

func checkType(s *jsonSchema, v any, path string) []apperr.Issue {
	switch s.typ {
	case "string":
		if _, ok := v.(string); ok {
			return nil
		}
		return []apperr.Issue{typeIssue(path, "string", jsonKind(v))}
	case "boolean":
		if _, ok := v.(bool); ok {
			return nil
		}
		return []apperr.Issue{typeIssue(path, "boolean", jsonKind(v))}
	case "object":
		if _, ok := v.(map[string]any); ok {
			return nil
		}
		expect := "object"
		if s.propertyNames != nil {
			expect = "record"
		}
		return []apperr.Issue{typeIssue(path, expect, jsonKind(v))}
	case "array":
		if _, ok := v.([]any); ok {
			return nil
		}
		return []apperr.Issue{typeIssue(path, "array", jsonKind(v))}
	case "null":
		if v == nil {
			return nil
		}
		return []apperr.Issue{typeIssue(path, "null", jsonKind(v))}
	case "integer", "number":
		n, ok := v.(json.Number)
		if !ok {
			return []apperr.Issue{typeIssue(path, "number", jsonKind(v))}
		}
		f := numberValue(n)
		switch {
		case math.IsInf(f, 1):
			return []apperr.Issue{typeIssue(path, "number", "Infinity")}
		case math.IsInf(f, -1):
			return []apperr.Issue{typeIssue(path, "number", "-Infinity")}
		case s.typ == "integer" && f != math.Trunc(f):
			return []apperr.Issue{typeIssue(path, "int", "number")}
		}
		return nil
	default:
		return nil
	}
}

func checkEnum(s *jsonSchema, v any, path string) []apperr.Issue {
	for _, item := range s.enum {
		if reflect.DeepEqual(item, v) {
			return nil
		}
	}
	parts := make([]string, len(s.enum))
	for i, item := range s.enum {
		parts[i] = enumToken(item)
	}
	return []apperr.Issue{{
		Path: path, Code: "invalid_value",
		Message: "Invalid option: expected one of " + strings.Join(parts, "|"),
	}}
}

func enumToken(v any) string {
	if s, ok := v.(string); ok {
		return strconv.Quote(s)
	}
	encoded, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(encoded)
}

func typeIssue(path, expect, got string) apperr.Issue {
	return apperr.Issue{
		Path: path, Code: "invalid_type",
		Message: "Invalid input: expected " + expect + ", received " + got,
	}
}

func missingIssue(path string, s *jsonSchema) apperr.Issue {
	expect := "object"
	if s != nil {
		switch s.typ {
		case "string":
			expect = "string"
		case "boolean":
			expect = "boolean"
		case "array":
			expect = "array"
		case "integer", "number":
			expect = "number"
		case "null":
			expect = "null"
		}
	}
	return typeIssue(path, expect, "undefined")
}

func unrecognized(keys []string) string {
	listed := keys[:min(len(keys), maxNames)]
	quoted := make([]string, len(listed))
	for i, key := range listed {
		quoted[i] = `"` + shortName(key) + `"`
	}
	if len(keys) == 1 {
		return "Unrecognized key: " + quoted[0]
	}
	text := "Unrecognized keys: " + strings.Join(quoted, ", ")
	if more := len(keys) - len(listed); more > 0 {
		text += " and " + strconv.Itoa(more) + " more"
	}
	return text
}

// shortName cuts a name that the caller chose, such as an unknown key or a header.
func shortName(name string) string {
	if cut := jsutil.TruncateUTF16(name, maxNameLength); cut != name {
		return cut + "…"
	}
	return name
}

func joinPath(parent, key string) string {
	if parent == "" {
		return key
	}
	return parent + "." + key
}

func indexPath(parent string, i int) string {
	if parent == "" {
		return strconv.Itoa(i)
	}
	return parent + "." + strconv.Itoa(i)
}

func absoluteURI(raw string) bool {
	parsed, err := url.ParseRequestURI(raw)
	if err != nil {
		return false
	}
	return parsed.Scheme != "" && parsed.Host != ""
}

func cloneJSON(v any) any {
	switch val := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(val))
		for key, item := range val {
			out[key] = cloneJSON(item)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = cloneJSON(item)
		}
		return out
	default:
		return v
	}
}
