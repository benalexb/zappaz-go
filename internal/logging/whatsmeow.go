package logging

import (
	"context"
	"fmt"
	"log/slog"

	waLog "go.mau.fi/whatsmeow/util/log"
)

// WhatsmeowLogger adapts slog.Default to whatsmeow.
// Info and debug are dropped in every mode; production also drops warnings.
// The level is checked before formatting so a dropped call does not stringify its arguments.
func WhatsmeowLogger(sessionID string) waLog.Logger {
	return &waLogger{sessionID: sessionID, forwardWarn: forwardWarn.Load()}
}

type waLogger struct {
	sessionID   string
	module      string
	forwardWarn bool
}

func (l *waLogger) Errorf(msg string, args ...any) { l.log(slog.LevelError, msg, args) }
func (l *waLogger) Warnf(msg string, args ...any) {
	if !l.forwardWarn {
		return
	}
	l.log(slog.LevelWarn, msg, args)
}
func (l *waLogger) Infof(string, ...any)  {}
func (l *waLogger) Debugf(string, ...any) {}

func (l *waLogger) Sub(module string) waLog.Logger {
	next := module
	if l.module != "" && module != "" {
		next = l.module + "." + module
	} else if module == "" {
		next = l.module
	}
	return &waLogger{sessionID: l.sessionID, module: next, forwardWarn: l.forwardWarn}
}

func (l *waLogger) log(level slog.Level, msg string, args []any) {
	text := fmt.Sprintf(msg, args...)
	attrs := []any{"source", "whatsmeow"}
	if l.module != "" {
		attrs = append(attrs, "module", l.module)
	}
	if l.sessionID != "" {
		attrs = append(attrs, "sessionId", l.sessionID)
	}
	slog.Default().Log(context.Background(), level, text, attrs...)
}

var _ waLog.Logger = (*waLogger)(nil)
