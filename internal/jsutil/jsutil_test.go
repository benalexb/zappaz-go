package jsutil

import (
	"encoding/json"
	"os"
	"testing"
)

// Fixtures were produced by Bun: UTF-16 length, a surrogate-safe prefix cut,
// JavaScript trim (the \s class), and encodeURIComponent.
func TestFixtures(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/jsutil.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Len []struct {
			In  string `json:"in"`
			Out int    `json:"out"`
		} `json:"len"`
		Truncate []struct {
			In  string `json:"in"`
			N   int    `json:"n"`
			Out string `json:"out"`
		} `json:"truncate"`
		Trim []struct {
			In  string `json:"in"`
			Out string `json:"out"`
		} `json:"trim"`
		Encode []struct {
			In  string `json:"in"`
			Out string `json:"out"`
		} `json:"encode"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, c := range doc.Len {
		if got := LenUTF16(c.In); got != c.Out {
			t.Errorf("LenUTF16(%q) = %d, want %d", c.In, got, c.Out)
		}
	}
	for _, c := range doc.Truncate {
		if got := TruncateUTF16(c.In, c.N); got != c.Out {
			t.Errorf("TruncateUTF16(%q, %d) = %q, want %q", c.In, c.N, got, c.Out)
		}
	}
	for _, c := range doc.Trim {
		if got := Trim(c.In); got != c.Out {
			t.Errorf("Trim(%q) = %q, want %q", c.In, got, c.Out)
		}
	}
	for _, c := range doc.Encode {
		if got := EncodeURIComponent(c.In); got != c.Out {
			t.Errorf("EncodeURIComponent(%q) = %q, want %q", c.In, got, c.Out)
		}
	}
}
