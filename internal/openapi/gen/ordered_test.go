package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestOrderedRoundTrip(t *testing.T) {
	const raw = `{"b":1,"a":"<tag>","n":null,"arr":[],"child":{"z":true,"y":"&"}}` + "\n"
	root, err := decodeOrdered(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	obj := root.(*orderedObject)
	if strings.Join(obj.keys, ",") != "b,a,n,arr,child" {
		t.Fatalf("keys %v", obj.keys)
	}
	out, err := marshalOrdered(root)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out, []byte(`\u003c`)) || bytes.Contains(out, []byte(`\u0026`)) {
		t.Fatalf("html escaped\n%s", out)
	}
	if !bytes.Contains(out, []byte("<tag>")) || !bytes.Contains(out, []byte("&")) {
		t.Fatalf("missing raw text\n%s", out)
	}
	again, err := decodeOrdered(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(again.(*orderedObject).keys, ",") != "b,a,n,arr,child" {
		t.Fatal("order lost")
	}
	if !bytes.HasSuffix(out, []byte("\n")) {
		t.Fatal("newline")
	}
}

func TestReplaceTextCount(t *testing.T) {
	root := &orderedObject{keys: []string{"a"}, values: map[string]any{"a": "hello"}}
	if err := (replaceText{Pointer: "/a", Old: "l", New: "L"}).apply(root); err == nil {
		t.Fatal("two matches")
	}
	if err := (replaceText{Pointer: "/missing", Old: "hello", New: "x"}).apply(root); err == nil {
		t.Fatal("missing pointer")
	}
	if err := (replaceAllText{Old: "l", New: "L", Count: 1}).apply(root); err == nil {
		t.Fatal("count")
	}
}
