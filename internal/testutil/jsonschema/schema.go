package jsonschema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const maxDepth = 64

// Error is one schema violation. Path is a dotted location starting at $.
type Error struct {
	Path string
	Msg  string
}

func (e *Error) Error() string {
	if e.Path == "" || e.Path == "$" {
		return e.Msg
	}
	return e.Path + ": " + e.Msg
}

// Validate checks value against schema.
// root is the OpenAPI document, used to resolve $ref to #/components/schemas.
func Validate(root map[string]any, schema, value any) error {
	return check(schema, value, root, "$", 0)
}

func check(schema, value any, root map[string]any, path string, depth int) error {
	if depth > maxDepth {
		return &Error{Path: path, Msg: "schema too deep"}
	}
	switch s := schema.(type) {
	case nil:
		return nil
	case bool:
		if s {
			return nil
		}
		return &Error{Path: path, Msg: "schema is false"}
	case map[string]any:
		return checkMap(s, value, root, path, depth)
	default:
		return &Error{Path: path, Msg: fmt.Sprintf("schema is %T", schema)}
	}
}

func checkMap(s map[string]any, value any, root map[string]any, path string, depth int) error {
	if ref, ok := s["$ref"].(string); ok {
		target, err := resolveRef(root, ref)
		if err != nil {
			return &Error{Path: path, Msg: err.Error()}
		}
		if err := check(target, value, root, path, depth+1); err != nil {
			return err
		}
	}
	if raw, ok := s["type"]; ok {
		names, err := typeNames(raw)
		if err != nil {
			return &Error{Path: path, Msg: err.Error()}
		}
		if !matchesAnyType(names, value) {
			return &Error{Path: path, Msg: "does not match type " + strings.Join(names, ", ")}
		}
	}
	if enums, ok := s["enum"].([]any); ok {
		if !matchesEnum(enums, value) {
			return &Error{Path: path, Msg: "not in enum"}
		}
	}
	if err := checkCombinators(s, value, root, path, depth); err != nil {
		return err
	}
	if obj, ok := value.(map[string]any); ok {
		if err := checkObject(s, obj, root, path, depth); err != nil {
			return err
		}
	}
	if arr, ok := value.([]any); ok {
		return checkItems(s, arr, root, path, depth)
	}
	return nil
}

func checkCombinators(s map[string]any, value any, root map[string]any, path string, depth int) error {
	if alts, ok := s["anyOf"].([]any); ok {
		var last error
		for _, alt := range alts {
			err := check(alt, value, root, path, depth+1)
			if err == nil {
				last = nil
				break
			}
			last = err
		}
		if last != nil {
			return &Error{Path: path, Msg: "anyOf: " + last.Error()}
		}
	}
	if alts, ok := s["oneOf"].([]any); ok {
		matched := 0
		for _, alt := range alts {
			if check(alt, value, root, path, depth+1) == nil {
				matched++
			}
		}
		if matched != 1 {
			return &Error{Path: path, Msg: fmt.Sprintf("oneOf matched %d schemas", matched)}
		}
	}
	return nil
}

func checkObject(s map[string]any, obj map[string]any, root map[string]any, path string, depth int) error {
	props, _ := s["properties"].(map[string]any)
	for key, sub := range props {
		val, ok := obj[key]
		if !ok {
			continue
		}
		if err := check(sub, val, root, path+"."+key, depth+1); err != nil {
			return err
		}
	}
	if required, ok := s["required"].([]any); ok {
		for _, item := range required {
			name, ok := item.(string)
			if !ok {
				return &Error{Path: path, Msg: "required entry is not a string"}
			}
			if _, ok := obj[name]; !ok {
				return &Error{Path: path, Msg: name + " is required"}
			}
		}
	}
	extra, ok := s["additionalProperties"]
	if !ok {
		return nil
	}
	switch rule := extra.(type) {
	case bool:
		if rule {
			return nil
		}
		for key := range obj {
			if _, known := props[key]; known {
				continue
			}
			return &Error{Path: path, Msg: key + " is not allowed"}
		}
	default:
		for key, val := range obj {
			if _, known := props[key]; known {
				continue
			}
			if err := check(rule, val, root, path+"."+key, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkItems(s map[string]any, arr []any, root map[string]any, path string, depth int) error {
	items, ok := s["items"]
	if !ok {
		return nil
	}
	if _, tuple := items.([]any); tuple {
		return &Error{Path: path, Msg: "tuple items are not supported"}
	}
	for i, item := range arr {
		if err := check(items, item, root, path+"["+strconv.Itoa(i)+"]", depth+1); err != nil {
			return err
		}
	}
	return nil
}

func typeNames(raw any) ([]string, error) {
	switch t := raw.(type) {
	case string:
		return []string{t}, nil
	case []any:
		names := make([]string, 0, len(t))
		for _, item := range t {
			name, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("type entry is %T", item)
			}
			names = append(names, name)
		}
		return names, nil
	default:
		return nil, fmt.Errorf("type is %T", raw)
	}
}

func matchesAnyType(names []string, value any) bool {
	for _, name := range names {
		if matchType(name, value) {
			return true
		}
	}
	return false
}

func matchType(name string, value any) bool {
	switch name {
	case "null":
		return value == nil
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "string":
		_, ok := value.(string)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	case "object":
		_, ok := value.(map[string]any)
		return ok
	case "number":
		_, ok := numberOf(value)
		return ok
	case "integer":
		n, ok := numberOf(value)
		return ok && integerNumber(n)
	default:
		return false
	}
}

func numberOf(value any) (json.Number, bool) {
	n, ok := value.(json.Number)
	return n, ok
}

func integerNumber(n json.Number) bool {
	f, err := n.Float64()
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return false
	}
	return f == math.Trunc(f)
}

func matchesEnum(enums []any, value any) bool {
	for _, item := range enums {
		if equalValue(item, value) {
			return true
		}
	}
	return false
}

func equalValue(a, b any) bool {
	an, aok := a.(json.Number)
	bn, bok := b.(json.Number)
	if aok || bok {
		if !aok || !bok {
			return false
		}
		af, aerr := an.Float64()
		bf, berr := bn.Float64()
		if aerr != nil || berr != nil {
			return an.String() == bn.String()
		}
		return af == bf
	}
	ab, aerr := json.Marshal(a)
	bb, berr := json.Marshal(b)
	if aerr != nil || berr != nil {
		return false
	}
	return bytes.Equal(ab, bb)
}

func resolveRef(root map[string]any, ref string) (any, error) {
	if !strings.HasPrefix(ref, "#/") {
		return nil, fmt.Errorf("unsupported ref %s", ref)
	}
	var cur any = root
	for _, part := range strings.Split(ref[2:], "/") {
		part = strings.ReplaceAll(part, "~1", "/")
		part = strings.ReplaceAll(part, "~0", "~")
		obj, ok := cur.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("ref %s is not an object", ref)
		}
		cur, ok = obj[part]
		if !ok {
			return nil, fmt.Errorf("missing ref %s", ref)
		}
	}
	return cur, nil
}
