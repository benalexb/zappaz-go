package mcpserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/google/go-cmp/cmp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// argClient posts tool calls in one preset. The user preset adds a valid sessionId to the arguments.
type argClient struct {
	handler http.Handler
	preset  string
	state   *accessState
	user    bool
}

// call sends args as written. The SDK client would encode a Go number, and it cannot send 1e400.
func (c argClient) call(t *testing.T, tool, args string) (string, bool) {
	t.Helper()
	if c.user {
		fields := strings.TrimSuffix(args, "}")
		if fields != "{" {
			fields += ","
		}
		args = fields + `"sessionId":"sess-1"}`
	}
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + tool + `","arguments":` + args + `}}`
	r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("X-Zappaz-Preset", c.preset)
	w := httptest.NewRecorder()
	c.handler.ServeHTTP(w, r.WithContext(withAccess(r.Context(), c.state)))
	messages := payloads(w.Body.Bytes())
	if w.Code != http.StatusOK || len(messages) != 1 {
		t.Fatalf("%s %s: %d %s", tool, args, w.Code, w.Body)
	}
	var answer struct{ Result *mcp.CallToolResult }
	if err := json.Unmarshal(messages[0], &answer); err != nil || answer.Result == nil {
		t.Fatalf("%s %s: %v %s", tool, args, err, messages[0])
	}
	return resultText(t, answer.Result), answer.Result.IsError
}

func argClients(b Backend) map[string]argClient {
	handler := Handler(1<<20, b)
	return map[string]argClient{
		presetUser: {
			handler: handler, preset: presetUser, user: true,
			state: &accessState{user: &auth.Principal{User: auth.User{ID: "user-1", Role: "USER"}}},
		},
		presetSession: {
			handler: handler, preset: presetSession,
			state: &accessState{session: &auth.WASession{ID: "sess-1", Enabled: true}},
		},
	}
}

func argError(tool, problems string) string {
	return "Input validation error: Invalid arguments for tool " + tool + ": " + problems
}

// Unless a case says otherwise, its text is what zappaz-lite answered to the same call.
func TestArgumentErrors(t *testing.T) {
	b := newFake()
	cases := []struct{ name, tool, args, want string }{
		{"missing", "list_group_messages", `{}`, `groupId: Invalid input: expected string, received undefined`},
		{"missing object", "send_text_message", `{}`, `data: Invalid input: expected object, received undefined`},
		{"null", "send_text_message", `{"data":null}`, `data: Invalid input: expected object, received null`},
		{"wrong type", "list_group_messages", `{"groupId":"g","limit":"x"}`, `limit: Invalid input: expected number, received string`},
		{"unknown", "list_groups", `{"extra":1}`, `Unrecognized key: "extra"`},
		{"unknown escaped", "list_groups", `{"a\"é":1}`, `Unrecognized key: "a"é"`},
		{"nested", "send_text_message", `{"data":{"number":"1","message":5}}`, `data.message: Invalid input: expected string, received number`},
		{"nested twice", "create_webhook", `{"data":{"url":"https://example.com","events":{"call":"x"}}}`, `data.events.call: Invalid input: expected boolean, received string`},
		{"nested unknown", "edit_message", `{"messageId":"m","data":{"text":"a","x":1}}`, `data: Unrecognized key: "x"`},
		{"array items", "add_participants", `{"groupId":"g","data":["a",5,null]}`, `data.1: Invalid input: expected string, received number, data.2: Invalid input: expected string, received null`},
		{"nested array item", "create_group", `{"data":{"subject":"s","participants":[5]}}`, `data.participants.0: Invalid input: expected string, received number`},
		{"array too big", "send_text_message", `{"data":{"number":"1","message":"m","mentions":[5` + strings.Repeat(`,"b"`, 100) + `]}}`, `data.mentions: Too big: expected array to have <=100 items`},
		{"two problems", "get_webhooks", `{"pageSize":101,"page":0}`, `page: Too small: expected number to be >0, pageSize: Too big: expected number to be <=100`},
		{"schema order", "send_text_message", `{"extra":1,"data":{"message":"","mentions":["a",5]}}`, `data.number: Invalid input: expected string, received undefined, data.mentions.1: Invalid input: expected string, received number, data.message: Too small: expected string to have >=1 characters, Unrecognized key: "extra"`},
		{"two per argument", "create_webhook", `{"data":{"url":"` + strings.Repeat("x", 2049) + `","events":5}}`,
			// zappaz-lite also applies the rules that the schema does not have: "data.url: Outbound destination is not permitted".
			`data.url: Invalid URL, data.url: Too big: expected string to have <=2048 characters, data.events: Invalid input: expected object, received number`},
		{"headers type", "create_webhook", `{"data":{"url":"https://example.com","events":{},"headers":5}}`, `data.headers: Invalid input: expected record, received number`},
		// zappaz-lite lists headers and unknown keys in the order they were sent. A decoded Go map has none, so they are sorted.
		{"headers", "create_webhook", `{"data":{"url":"https://example.com","events":{},"headers":{"X-B":5,"bad name":6,"X-A":[]}}}`, `data.headers.X-A: Invalid input: expected string, received array, data.headers.X-B: Invalid input: expected string, received number, data.headers.bad name: Invalid key in record`},
		{"two unknown", "list_groups", `{"b":1,"a":2}`, `Unrecognized keys: "a", "b"`},
	}
	for preset, client := range argClients(b) {
		for _, tc := range cases {
			t.Run(preset+"/"+tc.name, func(t *testing.T) {
				// Go randomizes the order of a map, so one call would not show an unstable order.
				for range 5 {
					b.reset()
					text, isErr := client.call(t, tc.tool, tc.args)
					if diff := cmp.Diff(argError(tc.tool, tc.want), text); !isErr || diff != "" {
						t.Fatalf("isError %v %s", isErr, diff)
					}
				}
				for _, call := range b.snapshot() {
					if call.method != "Allow" && call.method != "Gate" {
						t.Fatalf("called %s", call.method)
					}
				}
			})
		}
	}
}

func TestArgumentErrorsUserPreset(t *testing.T) {
	b := newFake()
	client := argClients(b)[presetUser]
	client.user = false
	for _, tc := range []struct{ name, tool, args, want string }{
		{"missing", "get_session", `{}`, `sessionId: Invalid input: expected string, received undefined`},
		{"null", "get_session", `{"sessionId":null}`, `sessionId: Invalid input: expected string, received null`},
		{"number", "get_session", `{"sessionId":5}`, `sessionId: Invalid input: expected string, received number`},
		{"blank", "get_session", `{"sessionId":"  "}`, `sessionId: Too small: expected string to have >=1 characters`},
		{"with an unknown key", "get_session", `{"extra":1}`, `sessionId: Invalid input: expected string, received undefined, Unrecognized key: "extra"`},
		{"with other problems", "list_group_messages", `{"before":5,"limit":"x"}`, `groupId: Invalid input: expected string, received undefined, limit: Invalid input: expected number, received string, before: Invalid input: expected string, received number, sessionId: Invalid input: expected string, received undefined`},
		{"nested strict", "update_session", `{"data":{"zz":1,"displayName":5,"config":{"nope":1,"rejectCalls":"x"}}}`, `data.displayName: Invalid input: expected string, received number, data.config.rejectCalls: Invalid input: expected boolean, received string, data: Unrecognized key: "zz", sessionId: Invalid input: expected string, received undefined`},
		{"create", "create_session", `{"data":{}}`, `data.config: Invalid input: expected object, received undefined`},
		{"option", "list_sessions", `{"archived":"x","page":"0"}`, `archived: Invalid option: expected one of "true"|"false", page: Invalid string: must match pattern /^[1-9]\d{0,4}$/`},
		{"option type", "list_sessions", `{"archived":5,"page":50}`, `archived: Invalid option: expected one of "true"|"false", page: Invalid input: expected string, received number`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b.reset()
			text, isErr := client.call(t, tc.tool, tc.args)
			if diff := cmp.Diff(argError(tc.tool, tc.want), text); !isErr || diff != "" {
				t.Fatalf("isError %v %s", isErr, diff)
			}
			if calls := b.snapshot(); len(calls) != 0 {
				t.Fatalf("calls %#v", calls)
			}
		})
	}
}

// A caller who may not use the session, or a session that cannot run the tool, is the answer even when the arguments are wrong.
func TestArgumentErrorsAfterAccess(t *testing.T) {
	b := newFake()
	clients := argClients(b)
	b.allowErr = errors.New("Access denied")
	if text, isErr := clients[presetUser].call(t, "list_group_messages", `{"limit":0}`); !isErr || text != "Access denied" {
		t.Errorf("stranger: %q %v", text, isErr)
	}
	for preset, client := range clients {
		b.reset()
		b.gateConnected = false
		if text, isErr := client.call(t, "send_text_message", `{"extra":1}`); !isErr || text != "Session not connected" {
			t.Errorf("%s: %q %v", preset, text, isErr)
		}
	}
}

func TestArgumentsNotAnObject(t *testing.T) {
	b := newFake()
	ctx := withAccess(t.Context(), &accessState{session: &auth.WASession{ID: "sess-1", Enabled: true}})
	for raw, kind := range map[string]string{`null`: "null", `[]`: "array", `"x"`: "string", `5.0`: "number", `true`: "boolean"} {
		res := callTool(ctx, b, presetSession, "get_webhooks", nil, sessionTools["get_webhooks"], &mcp.CallToolRequest{
			Params: &mcp.CallToolParamsRaw{Arguments: json.RawMessage(raw)},
		})
		want := argError("get_webhooks", "Invalid input: expected object, received "+kind)
		if text := resultText(t, res); !res.IsError || text != want {
			t.Errorf("%s: %q %v", raw, text, res.IsError)
		}
	}
	if calls := b.snapshot(); len(calls) != 0 {
		t.Fatalf("calls %#v", calls)
	}
}

func TestArgumentErrorsHideValues(t *testing.T) {
	b := newFake()
	const secret = "s3cr3t"
	for preset, client := range argClients(b) {
		for tool, args := range map[string]string{
			"create_webhook": `{"data":{"url":"` + secret + `","events":"` + secret + `","enabled":"` + secret + `","secret":["` + secret + `"],"headers":{"X-A":"` + strings.Repeat(secret, 400) + `","X-B":["` + secret + `"],"bad name":"` + secret + `"}}}`,
			"update_webhook": `{"webhookId":"w","data":{"secret":"` + strings.Repeat(secret, 400) + `","headers":"` + secret + `"}}`,
			"get_webhooks":   `{"page":"` + secret + `","extra":"` + secret + `"}`,
		} {
			b.reset()
			text, isErr := client.call(t, tool, args)
			if !isErr || !strings.HasPrefix(text, argError(tool, "")) || strings.Contains(text, secret) {
				t.Errorf("%s %s: %q %v", preset, tool, text, isErr)
			}
		}
		text, isErr := client.call(t, "send_location_message", `{"data":{"number":"1","location":{"degreesLatitude":1e400,"degreesLongitude":-1e400}}}`)
		want := argError("send_location_message", "data.location.degreesLatitude: Invalid input: expected number, received Infinity, data.location.degreesLongitude: Invalid input: expected number, received -Infinity")
		if !isErr || text != want {
			t.Errorf("%s: %q %v", preset, text, isErr)
		}
	}
}

func TestArgumentErrorLimits(t *testing.T) {
	b := newFake()
	numbers := func(n int) string {
		return `{"groupId":"g","data":[5511999999999` + strings.Repeat(`,5511999999999`, n-1) + `]}`
	}
	// keys returns n names in sorted order, each with the value 1.
	keys := func(n int) (string, []string) {
		names, fields := make([]string, n), make([]string, n)
		for i := range names {
			names[i] = fmt.Sprintf("k%04d", i)
			fields[i] = `"` + names[i] + `":1`
		}
		return strings.Join(fields, ","), names
	}
	items := func(path string, names []string) string {
		out := make([]string, len(names))
		for i, name := range names {
			out[i] = path + "." + name + ": Invalid input: expected string, received number"
		}
		return strings.Join(out, ", ")
	}
	indexes := make([]string, 20)
	for i := range indexes {
		indexes[i] = strconv.Itoa(i)
	}
	first20 := items("data", indexes)
	twenty, names := keys(20)
	thousand, _ := keys(1000)
	quoted := `"` + strings.Join(names, `", "`) + `"`
	webhook := func(headers string) string {
		return `{"data":{"url":"https://example.com","events":{},"headers":{` + headers + `}}}`
	}
	x100, x99 := strings.Repeat("x", 100), strings.Repeat("x", 99)
	cases := []struct{ name, tool, args, want string }{
		{"20 problems", "add_participants", numbers(20), first20},
		{"21 problems", "add_participants", numbers(21), first20 + ", and more"},
		{"many problems", "add_participants", numbers(50_000), first20 + ", and more"},
		{"later arguments", "add_participants", strings.Replace(numbers(20), `"groupId":"g"`, `"extra":1,"groupId":"g"`, 1), first20 + ", and more"},
		{"earlier argument", "create_group", `{"data":{"participants":[` + strings.Repeat("1,", 1000) + `1]}}`, "data.subject: Invalid input: expected string, received undefined, " + items("data.participants", indexes[:19]) + ", and more"},
		{"20 unknown", "list_groups", `{` + twenty + `}`, "Unrecognized keys: " + quoted},
		{"21 unknown", "list_groups", `{` + twenty + `,"z":1}`, "Unrecognized keys: " + quoted + " and 1 more"},
		{"many unknown", "list_groups", `{` + thousand + `}`, "Unrecognized keys: " + quoted + " and 980 more"},
		{"many headers", "create_webhook", webhook(thousand), items("data.headers", names) + ", and more"},
		{"name of 100", "list_groups", `{"` + x100 + `":1}`, `Unrecognized key: "` + x100 + `"`},
		{"name of 101", "list_groups", `{"` + x100 + `y":1}`, `Unrecognized key: "` + x100 + `…"`},
		{"name in UTF-8", "list_groups", `{"` + strings.Repeat("é", 5000) + `":1}`, `Unrecognized key: "` + strings.Repeat("é", 100) + `…"`},
		{"surrogate pair at the limit", "list_groups", `{"` + x99 + `😀":1}`, `Unrecognized key: "` + x99 + `…"`},
		{"long header", "create_webhook", webhook(`"` + x100 + `y":"v"`), "data.headers." + x100 + "…: Invalid key in record"},
	}
	for preset, client := range argClients(b) {
		for _, tc := range cases {
			t.Run(preset+"/"+tc.name, func(t *testing.T) {
				for range 3 {
					text, isErr := client.call(t, tc.tool, tc.args)
					if diff := cmp.Diff(argError(tc.tool, tc.want), text); !isErr || diff != "" {
						t.Fatalf("isError %v %s", isErr, diff)
					}
				}
			})
		}
	}
}

// The limit on the text would not be enough: the list itself must not grow with the arguments.
func TestValidationStopsEarly(t *testing.T) {
	values := make([]any, 100_000)
	fields := make(map[string]any, len(values))
	for i := range values {
		values[i] = json.Number("1")
		fields[strconv.Itoa(i)] = values[i]
	}
	for schema, v := range map[string]any{
		`{"type":"array","items":{"type":"string"}}`:                                                  values,
		`{"type":"object","additionalProperties":{"type":"string"}}`:                                  fields,
		`{"anyOf":[{"type":"array","items":{"type":"string"}}]}`:                                      values,
		`{"type":"array","items":{"anyOf":[{"type":"string"}]}}`:                                      values,
		`{"type":"object","propertyNames":{"type":"string","maxLength":0},"additionalProperties":{}}`: fields,
	} {
		compiled, err := parseSchema(json.RawMessage(schema))
		if err != nil {
			t.Fatal(err)
		}
		var found problems
		validateValue(&found, compiled, v, "")
		if len(found) != maxProblems+1 {
			t.Errorf("%s: %d problems", schema, len(found))
		}
	}
}

// An alternative that fits must fit, and a wrong one must fail, however many problems were found before or inside it.
func TestAnyOfWithLimit(t *testing.T) {
	compiled, err := parseSchema(json.RawMessage(`{"anyOf":[{"type":"array","items":{"type":"string"}},{"type":"array","items":{"type":"number"}},{"type":"null"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	numbers, mixed := make([]any, 1000), make([]any, 1000)
	for i := range numbers {
		numbers[i], mixed[i] = json.Number("1"), json.Number("1")
	}
	mixed[999] = true
	for _, before := range []int{0, 19, 20, 21} {
		for _, tc := range []struct {
			name  string
			value any
			added int
			first string
		}{
			{"second alternative", numbers, 0, ""},
			{"last alternative", nil, 0, ""},
			{"none", "x", 1, "Invalid input: expected array, received string"},
			{"none, with many problems", mixed, 21, "Invalid input: expected string, received number"},
		} {
			found := make(problems, before)
			validateValue(&found, compiled, tc.value, "a")
			want := min(before+tc.added, maxProblems+1)
			if len(found) != want || want > before && found[before].Message != tc.first {
				t.Errorf("%s after %d: %d problems, want %d: %+v", tc.name, before, len(found), want, found[before:])
			}
		}
	}
}

// The backend validates data on its own, so its paths start inside it.
func TestBackendArgumentErrors(t *testing.T) {
	b := newFake()
	issues := []apperr.Issue{
		{Path: "source", Message: "Expected base64"}, {Path: "", Message: `Unrecognized key: "x"`},
	}
	for preset, client := range argClients(b) {
		b.reset()
		b.err = &apperr.Error{Status: 400, Code: apperr.CodeValidationError, Message: "Invalid request data", Issues: issues}
		text, isErr := client.call(t, "send_image_message", `{"data":{"number":"1","source":"x"}}`)
		if want := argError("send_image_message", `data.source: Expected base64, data: Unrecognized key: "x"`); !isErr || text != want {
			t.Errorf("%s: %q %v", preset, text, isErr)
		}
		text, isErr = client.call(t, "get_webhooks", `{}`)
		if want := argError("get_webhooks", `source: Expected base64, Unrecognized key: "x"`); !isErr || text != want {
			t.Errorf("%s: %q %v", preset, text, isErr)
		}
		for _, n := range []int{20, 21, 1000} {
			b.err = &apperr.Error{Status: 400, Code: apperr.CodeValidationError, Issues: slices.Repeat([]apperr.Issue{{Path: "a", Message: "b"}}, n)}
			more := ""
			if n > 20 {
				more = ", and more"
			}
			text, _ = client.call(t, "send_image_message", `{"data":{"number":"1","source":"x"}}`)
			if want := argError("send_image_message", strings.Repeat("data.a: b, ", 19)+"data.a: b"+more); text != want {
				t.Errorf("%s: %d issues: %q", preset, n, text)
			}
			text, _ = client.call(t, "get_webhooks", `{}`)
			if want := argError("get_webhooks", strings.Repeat("a: b, ", 19)+"a: b"+more); text != want {
				t.Errorf("%s: %d issues: %q", preset, n, text)
			}
		}
	}
}

// zappaz-lite accepts and refuses the same numbers.
func TestIntegerArguments(t *testing.T) {
	b := newFake()
	page := func(call recordedCall) any { return call.args["page"] }
	arguments := []struct {
		name, tool, method string
		args               func(n string) string
		got                func(recordedCall) any
		text               bool // the service takes the number as text
		zero               string
		big                string
	}{
		{
			name: "page", tool: "get_webhooks", method: "ListWebhooks", got: page, text: true,
			args: func(n string) string { return `{"page":` + n + `}` }, zero: "page: Too small: expected number to be >0",
		},
		{
			name: "pageSize", tool: "get_webhooks", method: "ListWebhooks", text: true,
			got:  func(call recordedCall) any { return call.args["pageSize"] },
			args: func(n string) string { return `{"pageSize":` + n + `}` }, zero: "pageSize: Too small: expected number to be >0",
			big: "pageSize: Too big: expected number to be <=100",
		},
		{
			name: "log page", tool: "get_webhook_logs", method: "ListWebhookLogs", got: page, text: true,
			args: func(n string) string { return `{"webhookId":"w","page":` + n + `}` }, zero: "page: Too small: expected number to be >0",
			big: "page: Too big: expected number to be <=10000",
		},
		{
			name: "limit", tool: "list_group_messages", method: "ListGroupMessages",
			got:  func(call recordedCall) any { return call.args["limit"] },
			args: func(n string) string { return `{"groupId":"g","limit":` + n + `}` }, zero: "limit: Too small: expected number to be >=1",
			big: "limit: Too big: expected number to be <=100",
		},
		{
			name: "delay", tool: "send_text_message", method: "SendMessage",
			got:  func(call recordedCall) any { return call.data["delay"] },
			args: func(n string) string { return `{"data":{"number":"1","message":"m","delay":` + n + `}}` },
			big:  "data.delay: Too big: expected number to be <=10000",
		},
	}
	for preset, client := range argClients(b) {
		for _, arg := range arguments {
			t.Run(preset+"/"+arg.name, func(t *testing.T) {
				accepts := func(n, want string) {
					t.Helper()
					b.reset()
					if text, isErr := client.call(t, arg.tool, arg.args(n)); isErr {
						t.Errorf("%s: %s", n, text)
						return
					}
					var wanted any = json.Number(want)
					switch {
					case arg.text:
						wanted = want
					case arg.name == "limit":
						wanted = 50
					}
					if got := arg.got(b.last(arg.method)); got != wanted {
						t.Errorf("%s: got %#v want %#v", n, got, wanted)
					}
				}
				refuses := func(n, want string) {
					t.Helper()
					b.reset()
					if text, isErr := client.call(t, arg.tool, arg.args(n)); !isErr || text != argError(arg.tool, want) {
						t.Errorf("%s: %q %v", n, text, isErr)
					}
					if b.has(arg.method) {
						t.Errorf("%s: called %s", n, arg.method)
					}
				}
				path, _, _ := strings.Cut(arg.zero+arg.big, ":")
				for _, n := range []string{"50", "50.0", "5e1", "5E+1", "500e-1", "0.5e2"} {
					accepts(n, "50")
				}
				for _, n := range []string{"50.5", "0.5", "5e-1", "-1.5", "1000000.5"} {
					refuses(n, path+": Invalid input: expected int, received number")
				}
				for _, n := range []string{"-0", "-0.0", "0", "0e5", "1e-400"} {
					if arg.zero == "" {
						accepts(n, "0")
					} else {
						refuses(n, arg.zero)
					}
				}
				refuses("1e400", path+": Invalid input: expected number, received Infinity")
				refuses("-1e400", path+": Invalid input: expected number, received -Infinity")
				unsafe := path + ": Too big: expected int to be <=9007199254740991"
				if arg.big != "" {
					refuses("10001.0", arg.big)
					unsafe += ", " + arg.big
				} else {
					accepts("9007199254740991.0", "9007199254740991")
					accepts("9.007199254740991e15", "9007199254740991")
				}
				for _, n := range []string{"9007199254740992", "9007199254740993", "1e20", "1e308"} {
					refuses(n, unsafe)
				}
				small := arg.zero
				if small == "" {
					small = path + ": Too small: expected number to be >=0"
				}
				refuses("-9007199254740991", small)
				for _, n := range []string{"-9007199254740992", "-1e20", "-1e308"} {
					refuses(n, path+": Too small: expected int to be >=-9007199254740991, "+small)
				}
			})
		}
	}
}
