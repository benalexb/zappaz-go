package capture

import (
	"encoding/json"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestCompareScalars(t *testing.T) {
	t.Parallel()
	got, err := Compare(
		[]byte(`{"a/b":{"title":"Um","n":1.0},"list":[true,null,"x"]}`),
		[]byte(`{"a/b":{"title":"One","n":1},"list":[true,"y","x"]}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []Difference{
		{Pointer: "/a~1b/title", Captured: "Um", Document: "One"},
		{Pointer: "/a~1b/n", Captured: json.Number("1.0"), Document: json.Number("1")},
		{Pointer: "/list/1", Captured: nil, Document: "y"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
}

func TestCompareRejectsShape(t *testing.T) {
	t.Parallel()
	for name, pair := range map[string][2]string{
		"missing key":    {`{"a":1,"b":2}`, `{"a":1}`},
		"extra key":      {`{"a":1}`, `{"a":1,"b":2}`},
		"renamed key":    {`{"a":1}`, `{"b":1}`},
		"key order":      {`{"a":1,"b":2}`, `{"b":2,"a":1}`},
		"shorter array":  {`[1,2]`, `[1]`},
		"longer array":   {`[1]`, `[1,2]`},
		"container kind": {`{"a":{}}`, `{"a":[]}`},
		"scalar":         {`{"a":{}}`, `{"a":"x"}`},
		"container":      {`{"a":"x"}`, `{"a":{}}`},
		"trailing data":  {`{}`, `{}{}`},
		"invalid":        {`{}`, `{`},
	} {
		if got, err := Compare([]byte(pair[0]), []byte(pair[1])); err == nil {
			t.Errorf("%s: no error, differences %v", name, got)
		}
	}
}

func TestIsText(t *testing.T) {
	t.Parallel()
	for pointer, want := range map[string]bool{
		"/info/title":                    true,
		"/paths/~1a/get/summary":         true,
		"/0/inputSchema/description":     true,
		"/components/x/name":             false,
		"/properties/title/type":         false,
		"/properties/description/enum/0": false,
	} {
		if IsText(pointer) != want {
			t.Errorf("%s: want %v", pointer, want)
		}
	}
}

func TestPortuguese(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"Sessões", "Lista de grupos", "mensagem", "sessao-123", "Apaga para todos", "Tente novamente", "Etiqueta nao encontrada", "Conta bloqueada", "Item inexistente", "Dados invalidos", "Nao autorizado", "Horario fora do intervalo"} {
		if Portuguese([]byte(text)) == "" {
			t.Errorf("%q was not found", text)
		}
	}
	for _, text := range []string{"Lists groups in the session.", "Google São Paulo", "https://example.com/media", "Invalid value: internal limit reached"} {
		if got := Portuguese([]byte(text)); got != "" {
			t.Errorf("%q reported %q", text, got)
		}
	}
}
