package jsonschema

import (
	"encoding/json"
	"testing"
)

func TestValidate(t *testing.T) {
	t.Parallel()
	root := map[string]any{
		"components": map[string]any{
			"schemas": map[string]any{
				"User": map[string]any{
					"type":     "object",
					"required": []any{"id"},
					"properties": map[string]any{
						"id": map[string]any{"type": "string"},
					},
					"additionalProperties": false,
				},
			},
		},
	}
	user := map[string]any{"$ref": "#/components/schemas/User"}
	cases := []struct {
		name   string
		schema any
		value  any
		ok     bool
	}{
		{name: "string", schema: map[string]any{"type": "string"}, value: "a", ok: true},
		{name: "string rejects number", schema: map[string]any{"type": "string"}, value: json.Number("1"), ok: false},
		{name: "nullable", schema: map[string]any{"type": []any{"string", "null"}}, value: nil, ok: true},
		{name: "nullable string", schema: map[string]any{"type": []any{"string", "null"}}, value: "a", ok: true},
		{name: "nullable rejects bool", schema: map[string]any{"type": []any{"string", "null"}}, value: true, ok: false},
		{name: "integer", schema: map[string]any{"type": "integer"}, value: json.Number("2"), ok: true},
		{name: "integer rejects fraction", schema: map[string]any{"type": "integer"}, value: json.Number("1.5"), ok: false},
		{name: "number", schema: map[string]any{"type": "number"}, value: json.Number("1.5"), ok: true},
		{name: "enum", schema: map[string]any{"type": "string", "enum": []any{"success"}}, value: "success", ok: true},
		{name: "enum miss", schema: map[string]any{"enum": []any{"success"}}, value: "nope", ok: false},
		{name: "required", schema: map[string]any{"type": "object", "required": []any{"a"}}, value: map[string]any{}, ok: false},
		{name: "property type", schema: map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "string"}}}, value: map[string]any{"a": "x"}, ok: true},
		{name: "additional forbidden", schema: map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "string"}}, "additionalProperties": false}, value: map[string]any{"a": "x", "b": "y"}, ok: false},
		{name: "additional schema", schema: map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "integer"}}, value: map[string]any{"n": json.Number("1")}, ok: true},
		{name: "additional schema miss", schema: map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "integer"}}, value: map[string]any{"n": "x"}, ok: false},
		{name: "items", schema: map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, value: []any{"a", "b"}, ok: true},
		{name: "items miss", schema: map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, value: []any{"a", json.Number("1")}, ok: false},
		{name: "anyOf", schema: map[string]any{"anyOf": []any{map[string]any{"type": "string"}, map[string]any{"type": "integer"}}}, value: json.Number("3"), ok: true},
		{name: "anyOf miss", schema: map[string]any{"anyOf": []any{map[string]any{"type": "string"}}}, value: true, ok: false},
		{name: "oneOf", schema: map[string]any{"oneOf": []any{map[string]any{"type": "string"}, map[string]any{"type": "boolean"}}}, value: "a", ok: true},
		{name: "oneOf both", schema: map[string]any{"oneOf": []any{map[string]any{}, map[string]any{}}}, value: "a", ok: false},
		{name: "ref", schema: user, value: map[string]any{"id": "u"}, ok: true},
		{name: "ref extra", schema: user, value: map[string]any{"id": "u", "extra": true}, ok: false},
		{name: "ref missing", schema: user, value: map[string]any{}, ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := Validate(root, tc.schema, tc.value)
			if tc.ok && err != nil {
				t.Fatal(err)
			}
			if !tc.ok && err == nil {
				t.Fatal("expected error")
			}
		})
	}
}
