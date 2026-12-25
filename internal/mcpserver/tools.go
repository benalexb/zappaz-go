package mcpserver

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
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
	DeleteMessage(ctx context.Context, sessionID, messageID string) (any, error)
	EditMessage(ctx context.Context, sessionID, messageID string, data map[string]any) (any, error)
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

func registerTools(server *mcp.Server, backend Backend, preset string) {
	catalog := userCatalog
	if preset == presetSession {
		catalog = sessionCatalog
	}
	for _, tool := range catalog {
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
		"list_group_messages":
		return toolKind{scoped: true}
	case "connect_session", "logout_session":
		return toolKind{scoped: true, enabledOnly: true}
	default:
		return toolKind{scoped: true, connected: true}
	}
}

func callTool(ctx context.Context, backend Backend, preset, name string, schema json.RawMessage, handler toolFunc, req *mcp.CallToolRequest) *mcp.CallToolResult {
	args, err := decodeArgs(rawArguments(req))
	if err != nil {
		return toolFailure(name, err)
	}
	kind := classify(name)
	sessionID, err := resolveSession(ctx, preset, kind, args)
	if err != nil {
		return toolFailure(name, err)
	}
	if err = checkAccess(ctx, backend, preset, sessionID, kind); err != nil {
		return toolFailure(name, err)
	}
	if err = checkGate(ctx, backend, sessionID, kind); err != nil {
		return toolFailure(name, err)
	}
	compiled, err := schemaFor(preset, name, schema)
	if err != nil {
		return toolFailure(name, err)
	}
	if err = applyToolSchema(withoutSessionID(compiled), args); err != nil {
		return toolFailure(name, err)
	}
	if handler == nil {
		return toolError("Unable to complete operation")
	}
	result, err := handler(ctx, backend, sessionID, args)
	if err != nil {
		return toolFailure(name, err)
	}
	ok, err := toolSuccess(result)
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
	if err := dec.Decode(&value); err != nil {
		return nil, apperr.Validation("Invalid input: expected object, received undefined")
	}
	if dec.More() {
		return nil, apperr.Validation("Invalid input: expected object, received undefined")
	}
	if value == nil {
		return nil, apperr.Validation("Invalid input: expected object, received null")
	}
	args, ok := value.(map[string]any)
	if !ok {
		return nil, apperr.Validation("Invalid input: expected object, received " + jsonKind(value))
	}
	return args, nil
}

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
	return takeSessionID(args)
}

func takeSessionID(args map[string]any) (string, error) {
	raw, ok := args["sessionId"]
	if !ok {
		return "", apperr.Validation("Invalid input: expected string, received undefined")
	}
	if raw == nil {
		return "", apperr.Validation("Invalid input: expected string, received null")
	}
	text, ok := raw.(string)
	if !ok {
		return "", apperr.Validation("Invalid input: expected string, received " + jsonKind(raw))
	}
	text = jsutil.Trim(text)
	if jsutil.LenUTF16(text) < 1 {
		return "", apperr.Validation("Too small: expected string to have >=1 characters")
	}
	delete(args, "sessionId")
	return text, nil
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

func toolSuccess(result any) (*mcp.CallToolResult, error) {
	if isNil(result) {
		result = map[string]string{"status": "success"}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(result); err != nil {
		return nil, err
	}
	text := strings.TrimSuffix(buf.String(), "\n")
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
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
	value, err := decodeJSON(raw)
	if err != nil {
		return nil, err
	}
	s, err := parseSchema(value)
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

func parseSchema(v any) (*jsonSchema, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("schema is %T", v)
	}
	s := &jsonSchema{}
	if raw, ok := m["type"].(string); ok {
		s.typ = raw
	}
	if err := parseProps(s, m["properties"]); err != nil {
		return nil, err
	}
	if err := parseRequired(s, m["required"]); err != nil {
		return nil, err
	}
	if err := parseAdditional(s, m); err != nil {
		return nil, err
	}
	if raw, ok := m["items"]; ok {
		if _, isArray := raw.([]any); isArray {
			return nil, errors.New("tuple items are not supported")
		}
		child, err := parseSchema(raw)
		if err != nil {
			return nil, fmt.Errorf("items: %w", err)
		}
		s.items = child
	}
	if raw, ok := m["propertyNames"]; ok {
		child, err := parseSchema(raw)
		if err != nil {
			return nil, fmt.Errorf("propertyNames: %w", err)
		}
		s.propertyNames = child
	}
	if raw, ok := m["anyOf"]; ok {
		list, ok := raw.([]any)
		if !ok {
			return nil, fmt.Errorf("anyOf is %T", raw)
		}
		for i, item := range list {
			child, err := parseSchema(item)
			if err != nil {
				return nil, fmt.Errorf("anyOf %d: %w", i, err)
			}
			s.anyOf = append(s.anyOf, child)
		}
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
	var err error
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

func parseProps(s *jsonSchema, raw any) error {
	if raw == nil {
		return nil
	}
	props, ok := raw.(map[string]any)
	if !ok {
		return fmt.Errorf("properties is %T", raw)
	}
	s.props = make([]schemaProp, 0, len(props))
	for name, item := range props {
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

func parseAdditional(s *jsonSchema, m map[string]any) error {
	raw, ok := m["additionalProperties"]
	if !ok {
		return nil
	}
	switch ap := raw.(type) {
	case bool:
		if ap {
			s.additional = additionalAllow
			return nil
		}
		s.additional = additionalReject
		return nil
	case map[string]any:
		child, err := parseSchema(ap)
		if err != nil {
			return fmt.Errorf("additionalProperties: %w", err)
		}
		s.additional = additionalSchemaMode
		s.additionalSchema = child
		return nil
	default:
		return fmt.Errorf("additionalProperties is %T", raw)
	}
}

func optionalInt(m map[string]any, key string) (*int, error) {
	raw, ok := m[key]
	if !ok {
		return nil, nil
	}
	n, ok := raw.(json.Number)
	if !ok || !numberIsInt(n) {
		return nil, fmt.Errorf("%s is not an integer", key)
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

func numberIsInt(n json.Number) bool {
	s := n.String()
	if s == "" {
		return false
	}
	i := 0
	if s[0] == '-' {
		if len(s) == 1 {
			return false
		}
		i = 1
	}
	for ; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func withoutSessionID(s *jsonSchema) *jsonSchema {
	if s == nil || s.propIndex["sessionId"] == nil {
		return s
	}
	next := *s
	next.props = make([]schemaProp, 0, len(s.props))
	for _, prop := range s.props {
		if prop.name == "sessionId" {
			continue
		}
		next.props = append(next.props, prop)
	}
	next.propIndex = make(map[string]*schemaProp, len(next.props))
	for i := range next.props {
		next.propIndex[next.props[i].name] = &next.props[i]
	}
	if s.required != nil {
		next.required = maps.Clone(s.required)
		delete(next.required, "sessionId")
	}
	return &next
}

func applyToolSchema(s *jsonSchema, args map[string]any) error {
	issues := validateValue(s, args, "")
	if len(issues) == 0 {
		stringifyPagination(args)
		return nil
	}
	sort.Slice(issues, func(i, j int) bool {
		if issues[i].Path != issues[j].Path {
			return issues[i].Path < issues[j].Path
		}
		return issues[i].Message < issues[j].Message
	})
	err := apperr.Validation(issues[0].Message)
	err.Issues = issues
	return err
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

func validateValue(s *jsonSchema, v any, path string) []apperr.Issue {
	if s == nil {
		return nil
	}
	if len(s.anyOf) > 0 && s.typ == "" {
		return validateAnyOf(s, v, path)
	}
	if s.typ != "" {
		if issues := checkType(s, v, path); len(issues) > 0 {
			return issues
		}
	}
	var issues []apperr.Issue
	switch s.typ {
	case "object":
		issues = validateObject(s, v.(map[string]any), path)
	case "array":
		issues = validateArray(s, v.([]any), path)
	case "string":
		issues = validateString(s, v.(string), path)
	case "integer", "number":
		issues = validateNumber(s, v.(json.Number), path)
	}
	if s.hasEnum {
		issues = append(issues, checkEnum(s, v, path)...)
	}
	return issues
}

func validateAnyOf(s *jsonSchema, v any, path string) []apperr.Issue {
	var first []apperr.Issue
	for i, sub := range s.anyOf {
		issues := validateValue(sub, cloneJSON(v), path)
		if len(issues) == 0 {
			return nil
		}
		if i == 0 {
			first = issues
		}
	}
	if first == nil {
		return []apperr.Issue{{Path: path, Code: "invalid_union", Message: "Invalid input"}}
	}
	return first
}

func validateObject(s *jsonSchema, args map[string]any, path string) []apperr.Issue {
	if args == nil {
		args = map[string]any{}
	}
	var issues []apperr.Issue
	var unknown []string
	for key := range args {
		if s.propIndex[key] == nil {
			unknown = append(unknown, key)
		}
	}
	sort.Strings(unknown)
	switch s.additional {
	case additionalReject:
		if len(unknown) > 0 {
			issues = append(issues, apperr.Issue{Path: path, Code: "unrecognized_keys", Message: unrecognized(unknown)})
		}
	case additionalSchemaMode:
		for _, key := range unknown {
			issues = append(issues, validateValue(s.additionalSchema, args[key], joinPath(path, key))...)
		}
	case additionalStrip:
		for _, key := range unknown {
			delete(args, key)
		}
	}
	if s.propertyNames != nil {
		for key := range args {
			issues = append(issues, validateValue(s.propertyNames, key, joinPath(path, key))...)
		}
	}
	for _, prop := range s.props {
		val, ok := args[prop.name]
		child := joinPath(path, prop.name)
		if !ok && !prop.schema.hasDefault {
			if _, req := s.required[prop.name]; req {
				issues = append(issues, missingIssue(child, prop.schema))
			}
			continue
		}
		if !ok {
			val = cloneJSON(prop.schema.def)
			args[prop.name] = val
		}
		issues = append(issues, validateValue(prop.schema, val, child)...)
	}
	return issues
}

func validateArray(s *jsonSchema, arr []any, path string) []apperr.Issue {
	var issues []apperr.Issue
	if s.minItems != nil && len(arr) < *s.minItems {
		issues = append(issues, apperr.Issue{
			Path: path, Code: "too_small",
			Message: fmt.Sprintf("Too small: expected array to have >=%d items", *s.minItems),
		})
	}
	if s.maxItems != nil && len(arr) > *s.maxItems {
		issues = append(issues, apperr.Issue{
			Path: path, Code: "too_big",
			Message: fmt.Sprintf("Too big: expected array to have <=%d items", *s.maxItems),
		})
	}
	if s.items == nil {
		return issues
	}
	for i, item := range arr {
		issues = append(issues, validateValue(s.items, item, indexPath(path, i))...)
	}
	return issues
}

func validateString(s *jsonSchema, val, path string) []apperr.Issue {
	n := jsutil.LenUTF16(val)
	var issues []apperr.Issue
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
	if s.format == "uri" && !absoluteURI(val) {
		issues = append(issues, apperr.Issue{Path: path, Code: "invalid_format", Message: "Invalid URL"})
	}
	return issues
}

func validateNumber(s *jsonSchema, n json.Number, path string) []apperr.Issue {
	f, ok := asFloat(n)
	if !ok {
		return []apperr.Issue{typeIssue(path, "number", n.String())}
	}
	var issues []apperr.Issue
	if s.minimum != nil && f < *s.minimum {
		issues = append(issues, numberBound(path, "too_small", ">=", *s.minimum))
	}
	if s.exclusiveMin != nil && f <= *s.exclusiveMin {
		issues = append(issues, numberBound(path, "too_small", ">", *s.exclusiveMin))
	}
	if s.maximum != nil && f > *s.maximum {
		issues = append(issues, numberBound(path, "too_big", "<=", *s.maximum))
	}
	if s.exclusiveMax != nil && f >= *s.exclusiveMax {
		issues = append(issues, numberBound(path, "too_big", "<", *s.exclusiveMax))
	}
	return issues
}

func numberBound(path, code, op string, limit float64) apperr.Issue {
	word := "small"
	if code == "too_big" {
		word = "big"
	}
	return apperr.Issue{
		Path: path, Code: code,
		Message: fmt.Sprintf("Too %s: expected number to be %s%s", word, op, strconv.FormatFloat(limit, 'f', -1, 64)),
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
		return []apperr.Issue{typeIssue(path, "object", jsonKind(v))}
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
	case "integer":
		n, ok := v.(json.Number)
		if ok && numberIsInt(n) {
			return nil
		}
		if ok {
			return []apperr.Issue{typeIssue(path, "int", "number")}
		}
		return []apperr.Issue{typeIssue(path, "number", jsonKind(v))}
	case "number":
		if _, ok := v.(json.Number); ok {
			return nil
		}
		return []apperr.Issue{typeIssue(path, "number", jsonKind(v))}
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
	quoted := make([]string, len(keys))
	for i, key := range keys {
		quoted[i] = strconv.Quote(key)
	}
	if len(quoted) == 1 {
		return "Unrecognized key: " + quoted[0]
	}
	return "Unrecognized keys: " + strings.Join(quoted, ", ")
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
