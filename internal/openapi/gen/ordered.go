package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// orderedObject keeps object keys in document order.
// encoding/json maps do not, and Scalar shows paths and tags in that order.
type orderedObject struct {
	keys   []string
	values map[string]any
}

func decodeOrdered(r io.Reader) (any, error) {
	dec := json.NewDecoder(r)
	dec.UseNumber()
	v, err := decodeValue(dec)
	if err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("trailing JSON after the document")
	}
	return v, nil
}

func decodeValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return tok, nil
	}
	switch delim {
	case '{':
		return decodeObject(dec)
	case '[':
		return decodeArray(dec)
	default:
		return nil, fmt.Errorf("unexpected %s", delim)
	}
}

func decodeObject(dec *json.Decoder) (*orderedObject, error) {
	obj := &orderedObject{values: map[string]any{}}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := tok.(string)
		if !ok {
			return nil, fmt.Errorf("object key %T", tok)
		}
		if _, exists := obj.values[key]; exists {
			return nil, fmt.Errorf("duplicate key %q", key)
		}
		val, err := decodeValue(dec)
		if err != nil {
			return nil, err
		}
		obj.keys = append(obj.keys, key)
		obj.values[key] = val
	}
	end, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := end.(json.Delim)
	if !ok || delim != '}' {
		return nil, fmt.Errorf("object end %v", end)
	}
	return obj, nil
}

func decodeArray(dec *json.Decoder) ([]any, error) {
	arr := make([]any, 0)
	for dec.More() {
		val, err := decodeValue(dec)
		if err != nil {
			return nil, err
		}
		arr = append(arr, val)
	}
	end, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := end.(json.Delim)
	if !ok || delim != ']' {
		return nil, fmt.Errorf("array end %v", end)
	}
	return arr, nil
}

// marshalOrdered emits indented JSON with HTML left unescaped.
// MarshalJSON writes compact JSON; json.Indent only reformats it, so key order and
// SetEscapeHTML(false) both survive. json.MarshalIndent cannot take SetEscapeHTML.
func marshalOrdered(v any) ([]byte, error) {
	compact, err := marshalAny(v)
	if err != nil {
		return nil, err
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, compact, "", "  "); err != nil {
		return nil, fmt.Errorf("indent: %w", err)
	}
	if err := pretty.WriteByte('\n'); err != nil {
		return nil, err
	}
	return pretty.Bytes(), nil
}

func marshalAny(v any) ([]byte, error) {
	switch t := v.(type) {
	case *orderedObject:
		if t == nil {
			return []byte("null"), nil
		}
		return t.marshalJSON()
	case []any:
		return marshalArray(t)
	case json.Number:
		b, err := json.Marshal(t)
		if err != nil {
			return nil, fmt.Errorf("number %q: %w", t, err)
		}
		return b, nil
	case string:
		return marshalString(t)
	case bool:
		if t {
			return []byte("true"), nil
		}
		return []byte("false"), nil
	case nil:
		return []byte("null"), nil
	default:
		return nil, fmt.Errorf("unexpected JSON %T", v)
	}
}

func (o *orderedObject) marshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, key := range o.keys {
		if i > 0 {
			buf.WriteByte(',')
		}
		kb, err := marshalString(key)
		if err != nil {
			return nil, err
		}
		buf.Write(kb)
		buf.WriteByte(':')
		vb, err := marshalAny(o.values[key])
		if err != nil {
			return nil, err
		}
		buf.Write(vb)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

func marshalArray(arr []any) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('[')
	for i, item := range arr {
		if i > 0 {
			buf.WriteByte(',')
		}
		b, err := marshalAny(item)
		if err != nil {
			return nil, err
		}
		buf.Write(b)
	}
	buf.WriteByte(']')
	return buf.Bytes(), nil
}

func marshalString(s string) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}
