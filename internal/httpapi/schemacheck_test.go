package httpapi

import (
	"bytes"
	"encoding/json"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/openapi"
	"github.com/benalexb/zappaz-go/internal/testutil/jsonschema"
)

// schemaSkip names an operation whose Go body cannot match the captured schema without a §29 change.
// The value is the mismatch. Do not add an entry to hide a handler bug.
var schemaSkip = map[string]string{}

type specOp struct {
	method  string
	path    string
	re      *regexp.Regexp
	schemas map[int]any
}

var (
	specOnce sync.Once
	specOps  []specOp
	specRoot map[string]any
	specErr  error
)

func loadSpec() ([]specOp, map[string]any, error) {
	specOnce.Do(func() {
		specOps, specRoot, specErr = parseSpec()
	})
	return specOps, specRoot, specErr
}

func parseSpec() ([]specOp, map[string]any, error) {
	raw := openapi.Document(time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC), &config.Config{MediaMaxFileSizeMB: 25})
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, nil, err
	}
	root, _ := doc.(map[string]any)
	paths, _ := root["paths"].(map[string]any)
	var ops []specOp
	for path, item := range paths {
		obj, _ := item.(map[string]any)
		for method, rawOp := range obj {
			if !isHTTPMethod(method) {
				continue
			}
			op, _ := rawOp.(map[string]any)
			ops = append(ops, specOp{
				method:  strings.ToUpper(method),
				path:    path,
				re:      pathRegexp(path),
				schemas: responseSchemas(op),
			})
		}
	}
	return ops, root, nil
}

func isHTTPMethod(method string) bool {
	switch method {
	case "get", "post", "put", "patch", "delete", "head", "options", "trace":
		return true
	default:
		return false
	}
}

func responseSchemas(op map[string]any) map[int]any {
	responses, _ := op["responses"].(map[string]any)
	out := map[int]any{}
	for _, code := range []int{http.StatusOK, http.StatusCreated} {
		raw, ok := responses[strconv.Itoa(code)]
		if !ok {
			continue
		}
		body, _ := raw.(map[string]any)
		content, _ := body["content"].(map[string]any)
		media, _ := content["application/json"].(map[string]any)
		schema, ok := media["schema"]
		if !ok || schema == nil {
			continue
		}
		out[code] = schema
	}
	return out
}

func pathRegexp(pattern string) *regexp.Regexp {
	parts := strings.Split(pattern, "/")
	for i, part := range parts {
		if len(part) >= 2 && part[0] == '{' && part[len(part)-1] == '}' {
			parts[i] = "[^/]+"
			continue
		}
		parts[i] = regexp.QuoteMeta(part)
	}
	return regexp.MustCompile("^" + strings.Join(parts, "/") + "$")
}

func matchOp(ops []specOp, method, rawURL string) (specOp, bool) {
	path := rawURL
	if u, err := url.Parse(rawURL); err == nil && u.Path != "" {
		path = u.Path
	}
	method = strings.ToUpper(method)
	for _, op := range ops {
		if op.method == method && op.re.MatchString(path) {
			return op, true
		}
	}
	return specOp{}, false
}

func checkResponseSchema(t *testing.T, method, rawURL string, rec *httptest.ResponseRecorder) {
	t.Helper()
	if err := responseSchemaError(method, rawURL, rec.Code, rec.Header().Get("Content-Type"), rec.Body.Bytes()); err != nil {
		t.Fatalf("%s %s: %v", method, rawURL, err)
	}
}

func responseSchemaError(method, rawURL string, code int, contentType string, body []byte) error {
	if code != http.StatusOK && code != http.StatusCreated {
		return nil
	}
	mediaType, _, parseErr := mime.ParseMediaType(contentType)
	if parseErr != nil {
		mediaType = ""
	}
	if mediaType != "application/json" {
		return nil
	}
	ops, root, err := loadSpec()
	if err != nil {
		return err
	}
	op, ok := matchOp(ops, method, rawURL)
	if !ok {
		return nil
	}
	if reason, skip := schemaSkip[op.method+" "+op.path]; skip {
		if reason == "" {
			return skipError{method: op.method, path: op.path}
		}
		return nil
	}
	schema, ok := op.schemas[code]
	if !ok {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return err
	}
	return jsonschema.Validate(root, schema, value)
}

type skipError struct{ method, path string }

func (e skipError) Error() string {
	return "schema skip " + e.method + " " + e.path + " has no reason"
}

func TestOpenAPIResponseSchema(t *testing.T) {
	t.Parallel()
	good := []byte(`{"status":"success","data":{"media":"YQ==","mimeType":"text/plain","fileName":null}}`)
	if err := responseSchemaError(http.MethodGet, "/api/v1/session/s1/message/m1/media/base64", http.StatusOK, "application/json", good); err != nil {
		t.Fatal(err)
	}
	bad := []byte(`{"status":"nope"}`)
	if err := responseSchemaError(http.MethodGet, "/api/v1/session/s1/message/m1/media/base64", http.StatusOK, "application/json", bad); err == nil {
		t.Fatal("expected schema error")
	}
	if err := responseSchemaError(http.MethodGet, "/api/v1/session", http.StatusOK, "application/json", []byte(`{"status":"success"}`)); err != nil {
		t.Fatal(err)
	}
	if err := responseSchemaError(http.MethodGet, "/api/v1/session/s1/message/m1/media/base64", http.StatusUnauthorized, "application/json", bad); err != nil {
		t.Fatal(err)
	}
	if err := responseSchemaError(http.MethodGet, "/api/v1/session/s1/message/m1/media/binary", http.StatusOK, "application/octet-stream", []byte{1}); err != nil {
		t.Fatal(err)
	}
}
