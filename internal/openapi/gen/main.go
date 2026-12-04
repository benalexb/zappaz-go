package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
)

func main() {
	in := flag.String("in", "", "baseline OpenAPI JSON")
	out := flag.String("out", "", "generated OpenAPI JSON")
	flag.Parse()
	if *in == "" || *out == "" {
		fmt.Fprintf(os.Stderr, "usage: gen -in baseline.json -out openapi.json\n")
		os.Exit(2)
	}
	if err := generate(*in, *out); err != nil {
		fmt.Fprintf(os.Stderr, "openapi gen: %v\n", err)
		os.Exit(1)
	}
}

func generate(in, out string) error {
	data, err := os.ReadFile(in) //nolint:gosec // path is the generator's -in flag
	if err != nil {
		return fmt.Errorf("read baseline: %w", err)
	}
	root, err := decodeOrdered(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("decode baseline: %w", err)
	}
	if err := applyEdits(root); err != nil {
		return err
	}
	body, err := marshalOrdered(root)
	if err != nil {
		return err
	}
	if err := os.WriteFile(out, body, 0o644); err != nil { //nolint:gosec // G306: generated OpenAPI document is source, not a secret
		return fmt.Errorf("write document: %w", err)
	}
	return nil
}

func applyEdits(root any) error {
	for i, step := range editList() {
		if err := step.edit.apply(root); err != nil {
			return fmt.Errorf("edit %d (%s): %w", i+1, step.name, err)
		}
	}
	return nil
}
