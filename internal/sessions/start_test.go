package sessions

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
)

// Until the engine has the sessions, no change of a session may reach the row or the engine.
func TestChangesWaitForStart(t *testing.T) {
	u := newUpdateFixture(t)
	started := make(chan struct{})
	u.svc.WaitFor(started)
	u.svc.startWait = 20 * time.Millisecond
	before := u.stored(t)
	for name, change := range map[string]func(context.Context) error{
		"create": func(ctx context.Context) error {
			_, err := u.svc.Create(ctx, u.admin(), map[string]any{"enabled": true, "config": map[string]any{}})
			return err
		},
		"update":  func(ctx context.Context) error { _, err := u.svc.Update(ctx, u.admin(), u.id, disable); return err },
		"connect": func(ctx context.Context) error { _, err := u.svc.Connect(ctx, u.id); return err },
		"logout":  func(ctx context.Context) error { return u.svc.Logout(ctx, u.id) },
		"archive": func(ctx context.Context) error { return u.svc.Archive(ctx, u.id) },
		"remove":  func(ctx context.Context) error { return u.svc.Remove(ctx, u.id) },
	} {
		var app *apperr.Error
		if err := change(t.Context()); !errors.As(err, &app) || app.Code != apperr.CodeServerStarting || app.Status != http.StatusServiceUnavailable {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if after := u.stored(t); after != before || len(u.opener.list()) != 0 {
		t.Fatalf("the row changed from %+v to %+v, %d clients", before, after, len(u.opener.list()))
	}

	// The shutdown does not wait for them either.
	u.svc.startWait = time.Minute
	serving, stop := context.WithCancel(t.Context())
	u.svc.StopWith(serving)
	waiting := u.start(t.Context(), rename("late"))
	stop()
	var app *apperr.Error
	if err := wait(t, "update", waiting); !errors.As(err, &app) || app.Code != apperr.CodeServerStarting {
		t.Fatalf("update during the shutdown: %v", err)
	}

	u.svc.StopWith(t.Context())
	waiting = u.start(t.Context(), disable)
	close(started)
	if err := wait(t, "update", waiting); err != nil {
		t.Fatal(err)
	}
	if u.stored(t).Enabled {
		t.Fatal("the update after the start is not stored")
	}
}
