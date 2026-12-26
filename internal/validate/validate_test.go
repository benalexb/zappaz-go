package validate

import (
	"encoding/json"
	"errors"
	"regexp"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/google/go-cmp/cmp"
)

func issues(t *testing.T, err error) []apperr.Issue {
	t.Helper()
	if err == nil {
		t.Fatal("expected error")
	}
	var app *apperr.Error
	if !errors.As(err, &app) || app.Code != apperr.CodeValidationError || app.Message != "Invalid request data" {
		t.Fatalf("%#v", err)
	}
	return app.Issues
}

func TestZodIssueShapes(t *testing.T) {
	t.Parallel()
	v := New(map[string]any{"n": json.Number("1.5"), "flag": "yes"})
	v.String("name").Required()
	v.String("n").Required()
	v.Int("delay").Required()
	v.Int("n").Required()
	v.Bool("flag").Required()
	got := issues(t, v.Err())
	want := []apperr.Issue{
		{Path: "name", Code: "invalid_type", Message: "Invalid input: expected string, received undefined"},
		{Path: "n", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
		{Path: "delay", Code: "invalid_type", Message: "Invalid input: expected number, received undefined"},
		{Path: "n", Code: "invalid_type", Message: "Invalid input: expected int, received number"},
		{Path: "flag", Code: "invalid_type", Message: "Invalid input: expected boolean, received string"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
}

func TestStringBoundsEnumAndPattern(t *testing.T) {
	t.Parallel()
	v := New(map[string]any{"name": "😀", "kind": "nope", "code": "x"})
	v.String("name").Required().Max(1)
	v.String("kind").Required().Enum("a", "b")
	v.String("code").Required().Pattern(regexp.MustCompile(`^[0-9]+$`), "")
	v.String("nick").Optional().Min(1)
	got := issues(t, v.Err())
	want := []apperr.Issue{
		{Path: "name", Code: "too_big", Message: "Too big: expected string to have <=1 characters"},
		{Path: "kind", Code: "invalid_value", Message: `Invalid option: expected one of "a"|"b"`},
		{Path: "code", Code: "invalid_format", Message: "Invalid string: must match pattern /^[0-9]+$/"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
	ok := New(map[string]any{"name": "ab", "n": json.Number("3"), "items": []any{"a"}})
	ok.String("name").Required().Min(2).Max(2)
	ok.Int("n").Required().Min(0).Max(10)
	ok.Array("items").Required().Min(1).Max(2)
	if err := ok.Err(); err != nil {
		t.Fatal(err)
	}
	if s, present := ok.String("name").Required().Value(); !present || s != "ab" {
		t.Fatalf("%q %v", s, present)
	}
}

func TestNullIsNotMissing(t *testing.T) {
	t.Parallel()
	v := New(map[string]any{"name": nil})
	v.String("name").Optional()
	got := issues(t, v.Err())
	if len(got) != 1 || got[0].Message != "Invalid input: expected string, received null" {
		t.Fatalf("%#v", got)
	}
}

func TestStrictSortsUnknownKeys(t *testing.T) {
	t.Parallel()
	v := New(map[string]any{"a": 1, "z": 2, "m": true})
	v.Strict("a")
	got := issues(t, v.Err())
	if len(got) != 1 || got[0].Path != "" || got[0].Code != "unrecognized_keys" || got[0].Message != `Unrecognized keys: "m", "z"` {
		t.Fatalf("%#v", got)
	}
	one := New(map[string]any{"a": 1, "x": 2})
	one.Strict("a")
	got = issues(t, one.Err())
	if got[0].Message != `Unrecognized key: "x"` {
		t.Fatal(got[0].Message)
	}
}

func TestArrayBounds(t *testing.T) {
	t.Parallel()
	v := New(map[string]any{"items": []any{}})
	v.Array("items").Required().Min(1)
	v.Array("extra").Required().Max(2)
	got := issues(t, v.Err())
	want := []apperr.Issue{
		{Path: "items", Code: "too_small", Message: "Too small: expected array to have >=1 items"},
		{Path: "extra", Code: "invalid_type", Message: "Invalid input: expected array, received undefined"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
	big := New(map[string]any{"items": []any{1, 2, 3}})
	big.Array("items").Required().Max(2)
	got = issues(t, big.Err())
	if got[0].Message != "Too big: expected array to have <=2 items" {
		t.Fatal(got[0].Message)
	}
}

func TestStrings(t *testing.T) {
	t.Parallel()
	v := New(map[string]any{"list": []any{"a", ""}, "none": []any{}, "null": nil, "text": "a", "bad": []any{1, "ok", "long", nil}, "many": []any{1, "ok", "long", nil, "a"}})
	if got := v.Strings("list", 2, 2); !cmp.Equal(got, []string{"a", ""}) {
		t.Fatalf("%#v", got)
	}
	if got := v.Strings("none", 2, 2); got == nil || len(got) != 0 {
		t.Fatalf("an empty list has to differ from a missing one: %#v", got)
	}
	if got := v.Strings("missing", 2, 2); got != nil || v.Err() != nil {
		t.Fatalf("%#v %v", got, v.Err())
	}
	for _, key := range []string{"null", "text", "bad", "many"} {
		if got := v.Strings(key, 2, 4); got != nil {
			t.Fatalf("%s: %#v", key, got)
		}
	}
	want := []apperr.Issue{
		{Path: "null", Code: "invalid_type", Message: "Invalid input: expected array, received null"},
		{Path: "text", Code: "invalid_type", Message: "Invalid input: expected array, received string"},
		{Path: "bad.0", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
		{Path: "bad.2", Code: "too_big", Message: "Too big: expected string to have <=2 characters"},
		{Path: "bad.3", Code: "invalid_type", Message: "Invalid input: expected string, received null"},
		{Path: "many", Code: "too_big", Message: "Too big: expected array to have <=4 items"},
	}
	if diff := cmp.Diff(want, issues(t, v.Err())); diff != "" {
		t.Fatal(diff)
	}
}
