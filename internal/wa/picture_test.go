package wa

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"go.mau.fi/whatsmeow"
)

func TestContactPicture(t *testing.T) {
	const jid = "5511999990050@s.whatsapp.net"
	const id = "contact-picture"
	lookup := func(t *testing.T, url *string, cause error, during func(*Runtime)) (*string, error) {
		t.Helper()
		eng, _, cli := openPictureRuntime(t, id, pictureJID, nil)
		rt := eng.runtime(id)
		contacts := &contactPicClient{picClient: cli, url: url, cause: cause}
		if during != nil {
			contacts.during = func() {
				rt.mu.Lock()
				defer rt.mu.Unlock()
				during(rt)
			}
		}
		rt.mu.Lock()
		rt.client = contacts
		rt.mu.Unlock()
		got, err := eng.ContactPicture(t.Context(), id, jid)
		if contacts.asked != jid {
			t.Fatalf("asked for %q", contacts.asked)
		}
		return got, err
	}

	t.Run("url", func(t *testing.T) {
		got, err := lookup(t, strPtr(pictureNew), nil, nil)
		if err != nil || got == nil || *got != pictureNew {
			t.Fatalf("%v %v", got, err)
		}
	})
	// whatsmeow returns the wrapped form when WhatsApp answers with an error code,
	// and ErrProfilePictureNotSet alone when it answers with status 204.
	for name, cause := range map[string]error{
		"not set":         whatsmeow.ErrProfilePictureNotSet,
		"not set wrapped": fmt.Errorf("%w: %w", whatsmeow.ErrProfilePictureNotSet, whatsmeow.ErrIQNotFound),
		"hidden wrapped":  fmt.Errorf("%w: %w", whatsmeow.ErrProfilePictureUnauthorized, whatsmeow.ErrIQNotAuthorized),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := lookup(t, nil, cause, nil)
			if err != nil || got != nil {
				t.Fatalf("%v %v", got, err)
			}
		})
	}
	for name, cause := range map[string]error{
		"rate limit":   whatsmeow.ErrIQRateOverLimit,
		"timeout":      whatsmeow.ErrIQTimedOut,
		"disconnected": whatsmeow.ErrNotConnected,
		"canceled":     context.Canceled,
	} {
		t.Run(name, func(t *testing.T) {
			got, err := lookup(t, nil, cause, nil)
			if !errors.Is(err, cause) || got != nil {
				t.Fatalf("%v %v", got, err)
			}
		})
	}
	for name, during := range map[string]func(*Runtime){
		"new connection":   func(rt *Runtime) { rt.gen++ },
		"replaced client":  func(rt *Runtime) { rt.client = newFake(true) },
		"being removed":    func(rt *Runtime) { rt.marked = true },
		"being logged out": func(rt *Runtime) { rt.logout = &logoutOp{done: make(chan struct{})} },
	} {
		t.Run("session changed: "+name, func(t *testing.T) {
			if got, err := lookup(t, strPtr(pictureNew), nil, during); err == nil || got != nil {
				t.Fatalf("%v %v", got, err)
			}
			if got, err := lookup(t, nil, whatsmeow.ErrProfilePictureUnauthorized, during); err == nil || got != nil {
				t.Fatalf("%v %v", got, err)
			}
		})
	}
	// whatsmeow answers a repeated query before Connected sets the status back to open.
	reconnecting := func(rt *Runtime) { rt.status = "connecting" }
	t.Run("url while reconnecting", func(t *testing.T) {
		got, err := lookup(t, strPtr(pictureNew), nil, reconnecting)
		if err != nil || got == nil || *got != pictureNew {
			t.Fatalf("%v %v", got, err)
		}
	})
	t.Run("no picture while reconnecting", func(t *testing.T) {
		got, err := lookup(t, nil, whatsmeow.ErrProfilePictureNotSet, reconnecting)
		if err == nil || got != nil {
			t.Fatalf("%v %v", got, err)
		}
	})
}

type contactPicClient struct {
	*picClient
	url    *string
	cause  error
	asked  string
	during func()
}

func (c *contactPicClient) ProfilePicture(_ context.Context, jid string) (*string, error) {
	c.asked = jid
	if c.during != nil {
		c.during()
	}
	return c.url, c.cause
}
