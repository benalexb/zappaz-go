package main

import (
	"fmt"
	"strconv"
	"strings"
)

// jsonPointer builds an RFC 6901 pointer. Slash and tilde in a segment are escaped.
func jsonPointer(parts ...string) string {
	var b strings.Builder
	for _, part := range parts {
		b.WriteByte('/')
		part = strings.ReplaceAll(part, "~", "~0")
		part = strings.ReplaceAll(part, "/", "~1")
		b.WriteString(part)
	}
	return b.String()
}

func unescapeToken(token string) string {
	token = strings.ReplaceAll(token, "~1", "/")
	return strings.ReplaceAll(token, "~0", "~")
}

func walkPointer(root any, pointer string) (any, error) {
	if pointer == "" {
		return root, nil
	}
	if !strings.HasPrefix(pointer, "/") {
		return nil, fmt.Errorf("pointer %q", pointer)
	}
	cur := root
	for _, part := range strings.Split(pointer[1:], "/") {
		part = unescapeToken(part)
		next, err := step(cur, part)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", pointer, err)
		}
		cur = next
	}
	return cur, nil
}

func step(cur any, key string) (any, error) {
	switch node := cur.(type) {
	case *orderedObject:
		val, ok := node.values[key]
		if !ok {
			return nil, fmt.Errorf("missing %q", key)
		}
		return val, nil
	case []any:
		idx, err := strconv.Atoi(key)
		if err != nil || idx < 0 || idx >= len(node) {
			return nil, fmt.Errorf("index %q", key)
		}
		return node[idx], nil
	default:
		return nil, fmt.Errorf("cannot index %T", cur)
	}
}

func setPointer(root any, pointer string, value any) error {
	if pointer == "" || !strings.HasPrefix(pointer, "/") {
		return fmt.Errorf("pointer %q", pointer)
	}
	i := strings.LastIndex(pointer, "/")
	parentPtr := pointer[:i]
	key := unescapeToken(pointer[i+1:])
	parent, err := walkPointer(root, parentPtr)
	if err != nil {
		return err
	}
	switch node := parent.(type) {
	case *orderedObject:
		if _, ok := node.values[key]; !ok {
			return fmt.Errorf("%s: missing %q", pointer, key)
		}
		node.values[key] = value
		return nil
	case []any:
		idx, err := strconv.Atoi(key)
		if err != nil || idx < 0 || idx >= len(node) {
			return fmt.Errorf("%s: index %q", pointer, key)
		}
		node[idx] = value
		return nil
	default:
		return fmt.Errorf("%s: parent is %T", pointer, parent)
	}
}
