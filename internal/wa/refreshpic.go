package wa

import (
	"context"
	"errors"
	"fmt"

	"github.com/benalexb/zappaz-go/internal/events"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

// errSessionNotFound is returned when the hourly job asks for a session with no runtime.
// RefreshProfilePicture does not log it; the job does.
var errSessionNotFound = errors.New("Session not found") //nolint:staticcheck // ST1005: hourly job matches this sentence.

// profilePictureLookup is sessionActions.GetProfilePictureInfo on its own.
// Connect-only fakes do not implement the rest of sessionActions.
type profilePictureLookup interface {
	GetProfilePictureInfo(ctx context.Context, jid types.JID, params *whatsmeow.GetProfilePictureParams) (*types.ProfilePictureInfo, error)
}

var _ profilePictureLookup = (*meowClient)(nil)

// RefreshProfilePicture stores this account's full-size CDN picture URL.
// No runtime is "Session not found" and is not logged here.
// A closed, unidentified, deleted, or logging-out runtime returns nil without a write.
func (e *Engine) RefreshProfilePicture(ctx context.Context, sessionID string) error {
	rt := e.runtime(sessionID)
	if rt == nil {
		return errSessionNotFound
	}
	rt.mu.Lock()
	cli := rt.client
	jid := rt.jid
	gen := rt.gen
	userID := rt.userID
	skip := cli == nil || jid == "" || rt.status != "open" || rt.marked || rt.logout != nil
	rt.mu.Unlock()
	if skip {
		return nil
	}
	lookup, ok := cli.(profilePictureLookup)
	if !ok {
		return errors.New("profile picture lookup is unavailable")
	}
	parsed, err := types.ParseJID(jid)
	if err != nil {
		return fmt.Errorf("parse profile picture jid: %w", err)
	}
	info, err := lookup.GetProfilePictureInfo(ctx, parsed, &whatsmeow.GetProfilePictureParams{Preview: false})
	if err != nil && !profilePictureMissing(err) {
		return err
	}
	var url *string
	if err == nil && info != nil && info.URL != "" {
		u := info.URL
		url = &u
	}
	rt.mu.Lock()
	stale := rt.gen != gen || rt.client != cli || rt.jid != jid || rt.status != "open" || rt.marked || rt.logout != nil
	rt.mu.Unlock()
	if stale {
		return nil
	}
	if e.store == nil {
		return errors.New("session store is not configured")
	}
	changed, err := e.store.UpdatePicture(ctx, sessionID, url)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	rt.mu.Lock()
	rt.picture = ""
	if url != nil {
		rt.picture = *url
	}
	rt.mu.Unlock()
	// Origin stays empty: this write is the socket or the hourly job, not an HTTP request.
	events.PublishApp(context.Background(), events.AppInvalidation{
		Resource: events.ResourceSessions, SessionID: sessionID, OwnerID: userID,
	})
	return nil
}

func profilePictureMissing(err error) bool {
	return errors.Is(err, whatsmeow.ErrProfilePictureNotSet) || errors.Is(err, whatsmeow.ErrProfilePictureUnauthorized)
}
