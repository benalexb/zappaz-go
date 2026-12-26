// Package validate checks decoded JSON with the zod issue codes the API returns.
// It stays small on purpose: each route calls the helpers that match its TypeScript schema.
package validate

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/jsutil"
)

// V collects issues for one object.
type V struct {
	data   map[string]any
	issues []apperr.Issue
}

// New validates data. A missing key and a present null are different, matching zod.
func New(data map[string]any) *V {
	if data == nil {
		data = map[string]any{}
	}
	return &V{data: data}
}

// Err returns a VALIDATION_ERROR when any issue was recorded.
func (v *V) Err() error {
	if len(v.issues) == 0 {
		return nil
	}
	return &apperr.Error{
		Status:  http.StatusBadRequest,
		Code:    apperr.CodeValidationError,
		Message: "Invalid request data",
		Issues:  v.issues,
	}
}

func (v *V) add(path, code, message string) {
	v.issues = append(v.issues, apperr.Issue{Path: path, Code: code, Message: message})
}

// Custom records a failed rule that has no helper here, which zod calls a refine.
func (v *V) Custom(path, message string) {
	v.add(path, "custom", message)
}

// Strict rejects keys that are not listed. Unknown keys are sorted so the message is stable.
func (v *V) Strict(allowed ...string) {
	ok := make(map[string]struct{}, len(allowed))
	for _, key := range allowed {
		ok[key] = struct{}{}
	}
	var unknown []string
	for key := range v.data {
		if _, allowed := ok[key]; !allowed {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) == 0 {
		return
	}
	sort.Strings(unknown)
	quoted := make([]string, len(unknown))
	for i, key := range unknown {
		quoted[i] = strconv.Quote(key)
	}
	msg := "Unrecognized key: " + quoted[0]
	if len(quoted) > 1 {
		msg = "Unrecognized keys: " + strings.Join(quoted, ", ")
	}
	v.add("", "unrecognized_keys", msg)
}

// String starts a string field. Call Required or Optional before other checks.
func (v *V) String(key string) *StringField {
	f := &StringField{v: v, key: key}
	raw, exists := v.data[key]
	if !exists {
		f.missing = true
		return f
	}
	if raw == nil {
		f.null = true
		return f
	}
	s, isString := raw.(string)
	if !isString {
		f.bad = typeName(raw)
		return f
	}
	f.val = s
	f.present = true
	return f
}

// StringField is one string key.
type StringField struct {
	v       *V
	key     string
	val     string
	missing bool
	null    bool
	bad     string
	present bool
	failed  bool
}

// Required rejects a missing, null or non-string value.
func (f *StringField) Required() *StringField {
	f.checkPresent("string")
	return f
}

// Optional allows a missing key. Null still fails, matching zod's default behaviour.
func (f *StringField) Optional() *StringField {
	if f.missing {
		return f
	}
	f.checkPresent("string")
	return f
}

func (f *StringField) checkPresent(expect string) {
	if f.failed {
		return
	}
	switch {
	case f.missing:
		f.fail("invalid_type", "Invalid input: expected "+expect+", received undefined")
	case f.null:
		f.fail("invalid_type", "Invalid input: expected "+expect+", received null")
	case f.bad != "":
		f.fail("invalid_type", "Invalid input: expected "+expect+", received "+f.bad)
	}
}

// Min rejects strings shorter than n UTF-16 code units.
func (f *StringField) Min(n int) *StringField {
	if f.failed || !f.present {
		return f
	}
	if jsutil.LenUTF16(f.val) < n {
		f.fail("too_small", fmt.Sprintf("Too small: expected string to have >=%d characters", n))
	}
	return f
}

// Max rejects strings longer than n UTF-16 code units.
func (f *StringField) Max(n int) *StringField {
	if f.failed || !f.present {
		return f
	}
	if jsutil.LenUTF16(f.val) > n {
		f.fail("too_big", fmt.Sprintf("Too big: expected string to have <=%d characters", n))
	}
	return f
}

// Enum rejects values outside the list.
func (f *StringField) Enum(values ...string) *StringField {
	if f.failed || !f.present {
		return f
	}
	for _, value := range values {
		if f.val == value {
			return f
		}
	}
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = strconv.Quote(value)
	}
	f.fail("invalid_value", "Invalid option: expected one of "+strings.Join(quoted, "|"))
	return f
}

// Pattern rejects strings that do not match re. An empty message uses the zod regex text.
func (f *StringField) Pattern(re *regexp.Regexp, message string) *StringField {
	if f.failed || !f.present {
		return f
	}
	if re.MatchString(f.val) {
		return f
	}
	if message == "" {
		message = "Invalid string: must match pattern /" + re.String() + "/"
	}
	f.fail("invalid_format", message)
	return f
}

// Value returns the string when the checks so far succeeded.
func (f *StringField) Value() (string, bool) {
	if f.failed || !f.present {
		return "", false
	}
	return f.val, true
}

func (f *StringField) fail(code, message string) {
	f.failed = true
	f.v.add(f.key, code, message)
}

// Int starts an integer field. Non-integer numbers fail as "expected int".
func (v *V) Int(key string) *IntField {
	f := &IntField{v: v, key: key}
	raw, exists := v.data[key]
	if !exists {
		f.missing = true
		return f
	}
	if raw == nil {
		f.null = true
		return f
	}
	n, kind := asInt(raw)
	switch kind {
	case numberInt:
		f.val = n
		f.present = true
	case numberFloat:
		f.bad = "int-received-number"
	default:
		f.bad = typeName(raw)
	}
	return f
}

type numberKind int

const (
	numberOther numberKind = iota
	numberInt
	numberFloat
)

// IntField is one integer key.
type IntField struct {
	v       *V
	key     string
	val     int64
	missing bool
	null    bool
	bad     string
	present bool
	failed  bool
}

// Required rejects a missing or non-integer value.
func (f *IntField) Required() *IntField {
	if f.failed {
		return f
	}
	switch {
	case f.missing:
		f.fail("invalid_type", "Invalid input: expected number, received undefined")
	case f.null:
		f.fail("invalid_type", "Invalid input: expected number, received null")
	case f.bad == "int-received-number":
		f.fail("invalid_type", "Invalid input: expected int, received number")
	case f.bad != "":
		f.fail("invalid_type", "Invalid input: expected number, received "+f.bad)
	}
	return f
}

// Min rejects integers below n.
func (f *IntField) Min(n int) *IntField {
	if f.failed || !f.present {
		return f
	}
	if f.val < int64(n) {
		f.fail("too_small", fmt.Sprintf("Too small: expected number to be >=%d", n))
	}
	return f
}

// Max rejects integers above n.
func (f *IntField) Max(n int) *IntField {
	if f.failed || !f.present {
		return f
	}
	if f.val > int64(n) {
		f.fail("too_big", fmt.Sprintf("Too big: expected number to be <=%d", n))
	}
	return f
}

// Value returns the integer when the checks so far succeeded.
func (f *IntField) Value() (int64, bool) {
	if f.failed || !f.present {
		return 0, false
	}
	return f.val, true
}

func (f *IntField) fail(code, message string) {
	f.failed = true
	f.v.add(f.key, code, message)
}

// Bool starts a boolean field.
func (v *V) Bool(key string) *BoolField {
	f := &BoolField{v: v, key: key}
	raw, exists := v.data[key]
	if !exists {
		f.missing = true
		return f
	}
	if raw == nil {
		f.null = true
		return f
	}
	b, isBool := raw.(bool)
	if !isBool {
		f.bad = typeName(raw)
		return f
	}
	f.val = b
	f.present = true
	return f
}

// BoolField is one boolean key.
type BoolField struct {
	v       *V
	key     string
	val     bool
	missing bool
	null    bool
	bad     string
	present bool
	failed  bool
}

// Optional allows a missing key. Null and other types still fail.
func (f *BoolField) Optional() *BoolField {
	if f.missing {
		return f
	}
	return f.Required()
}

// Required rejects a missing or non-boolean value.
func (f *BoolField) Required() *BoolField {
	if f.failed {
		return f
	}
	switch {
	case f.missing:
		f.fail("invalid_type", "Invalid input: expected boolean, received undefined")
	case f.null:
		f.fail("invalid_type", "Invalid input: expected boolean, received null")
	case f.bad != "":
		f.fail("invalid_type", "Invalid input: expected boolean, received "+f.bad)
	}
	return f
}

// Value returns the boolean when the checks so far succeeded.
func (f *BoolField) Value() (bool, bool) {
	if f.failed || !f.present {
		return false, false
	}
	return f.val, true
}

func (f *BoolField) fail(code, message string) {
	f.failed = true
	f.v.add(f.key, code, message)
}

// Array starts an array field.
func (v *V) Array(key string) *ArrayField {
	f := &ArrayField{v: v, key: key}
	raw, exists := v.data[key]
	if !exists {
		f.missing = true
		return f
	}
	if raw == nil {
		f.null = true
		return f
	}
	items, isArray := raw.([]any)
	if !isArray {
		f.bad = typeName(raw)
		return f
	}
	f.val = items
	f.present = true
	return f
}

// ArrayField is one array key.
type ArrayField struct {
	v       *V
	key     string
	val     []any
	missing bool
	null    bool
	bad     string
	present bool
	failed  bool
}

// Required rejects a missing or non-array value.
func (f *ArrayField) Required() *ArrayField {
	if f.failed {
		return f
	}
	switch {
	case f.missing:
		f.fail("invalid_type", "Invalid input: expected array, received undefined")
	case f.null:
		f.fail("invalid_type", "Invalid input: expected array, received null")
	case f.bad != "":
		f.fail("invalid_type", "Invalid input: expected array, received "+f.bad)
	}
	return f
}

// Min rejects arrays shorter than n.
func (f *ArrayField) Min(n int) *ArrayField {
	if f.failed || !f.present {
		return f
	}
	if len(f.val) < n {
		f.fail("too_small", fmt.Sprintf("Too small: expected array to have >=%d items", n))
	}
	return f
}

// Max rejects arrays longer than n.
func (f *ArrayField) Max(n int) *ArrayField {
	if f.failed || !f.present {
		return f
	}
	if len(f.val) > n {
		f.fail("too_big", fmt.Sprintf("Too big: expected array to have <=%d items", n))
	}
	return f
}

// Strings reads an optional array of strings. Nil means that the key is missing or a check failed.
// The items of a list that is too long are not checked, as in zod: each one could add an issue to the answer.
func (v *V) Strings(key string, maxLength, maxItems int) []string {
	raw, exists := v.data[key]
	if !exists {
		return nil
	}
	before := len(v.issues)
	v.Array(key).Required().Max(maxItems)
	if len(v.issues) > before {
		return nil
	}
	items, _ := raw.([]any)
	out := make([]string, 0, len(items))
	for i, item := range items {
		one := New(map[string]any{"item": item})
		value, _ := one.String("item").Required().Max(maxLength).Value()
		for _, issue := range one.issues {
			v.add(fmt.Sprintf("%s.%d", key, i), issue.Code, issue.Message)
		}
		out = append(out, value)
	}
	if len(v.issues) > before {
		return nil
	}
	return out
}

func (f *ArrayField) fail(code, message string) {
	f.failed = true
	f.v.add(f.key, code, message)
}

func asInt(raw any) (int64, numberKind) {
	switch n := raw.(type) {
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, numberFloat
		}
		return i, numberInt
	case float64:
		if math.IsInf(n, 0) || math.Trunc(n) != n {
			return 0, numberFloat
		}
		return int64(n), numberInt
	case int:
		return int64(n), numberInt
	case int64:
		return n, numberInt
	default:
		return 0, numberOther
	}
}

func typeName(raw any) string {
	switch raw.(type) {
	case string:
		return "string"
	case bool:
		return "boolean"
	case float64, json.Number, int, int64:
		return "number"
	case map[string]any:
		return "object"
	case []any:
		return "array"
	default:
		return "object"
	}
}
