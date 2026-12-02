package config

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

// parseDotEnv reads KEY=VALUE lines. '#' starts a comment, and a value may be
// wrapped in single or double quotes. There is no interpolation.
// An optional "export " prefix is accepted because that is how shells write env files.
func parseDotEnv(text string) (map[string]string, error) {
	out := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "export "); ok {
			line = strings.TrimSpace(rest)
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		val = strings.TrimSpace(val)
		if len(val) >= 2 {
			quote := val[0]
			if (quote == '"' || quote == '\'') && val[len(val)-1] == quote {
				val = val[1 : len(val)-1]
			}
		}
		out[key] = val
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("parse .env: %w", err)
	}
	return out, nil
}

func readDotEnvFile() (map[string]string, error) {
	b, err := os.ReadFile(".env")
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read .env: %w", err)
	}
	return parseDotEnv(string(b))
}
