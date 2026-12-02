// Package logging is the process-wide slog setup. Every line goes through Redacting.
package logging

import (
	"bytes"
	"io"
	"log/slog"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/config"
)

// forwardWarn is false in production: whatsmeow warnings stay off there (§23.4).
var forwardWarn atomic.Bool

func init() {
	forwardWarn.Store(true)
}

// New builds the process logger. The caller installs it with slog.SetDefault.
// Production is JSON on stdout at info; development and test are text on stderr at debug.
func New(cfg *config.Config) *slog.Logger {
	opts := &slog.HandlerOptions{ReplaceAttr: replaceTime}
	var w io.Writer
	if cfg.IsProduction {
		opts.Level = slog.LevelInfo
		w = os.Stdout
		forwardWarn.Store(false)
	} else {
		opts.Level = slog.LevelDebug
		w = os.Stderr
		forwardWarn.Store(true)
	}
	var handler slog.Handler
	if cfg.IsProduction {
		handler = slog.NewJSONHandler(w, opts)
	} else {
		handler = slog.NewTextHandler(w, opts)
	}
	return slog.New(Redacting(handler))
}

func replaceTime(groups []string, a slog.Attr) slog.Attr {
	if len(groups) == 0 && a.Key == slog.TimeKey {
		t := a.Value.Time().UTC().Truncate(time.Millisecond)
		return slog.String(slog.TimeKey, t.Format("2006-01-02T15:04:05.000Z"))
	}
	return a
}

// Capture installs a redacting JSON logger on slog.Default until t ends.
// The test must not call Parallel.
func Capture(t testing.TB) *bytes.Buffer {
	t.Helper()
	buf := &bytes.Buffer{}
	prev := slog.Default()
	handler := Redacting(slog.NewJSONHandler(buf, &slog.HandlerOptions{
		Level:       slog.LevelDebug,
		ReplaceAttr: replaceTime,
	}))
	slog.SetDefault(slog.New(handler))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}
