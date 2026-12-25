package wa

import (
	"context"
	"fmt"

	"go.mau.fi/whatsmeow/types"
)

func (m *meowClient) ProfilePicture(ctx context.Context, jid string) (*string, error) {
	parsed, err := types.ParseJID(jid)
	if err != nil {
		return nil, fmt.Errorf("parse picture jid: %w", err)
	}
	info, err := m.cli.GetProfilePictureInfo(ctx, parsed, nil)
	if err != nil {
		return nil, err
	}
	if info == nil || info.URL == "" {
		return nil, nil
	}
	url := info.URL
	return &url, nil
}

// ContactPicture asks the open session for a contact's picture URL.
// It returns nil when the contact has no picture or hides it from this account.
func (e *Engine) ContactPicture(ctx context.Context, sessionID, jid string) (*string, error) {
	rt := e.runtime(sessionID)
	if rt == nil {
		return nil, fmt.Errorf("session is not open")
	}
	rt.mu.Lock()
	cli := rt.client
	gen := rt.gen
	open := cli != nil && rt.status == "open" && !rt.marked && rt.logout == nil
	rt.mu.Unlock()
	if !open {
		return nil, fmt.Errorf("session is not open")
	}
	pictures, ok := cli.(interface {
		ProfilePicture(context.Context, string) (*string, error)
	})
	if !ok {
		return nil, fmt.Errorf("profile picture lookup is unavailable")
	}
	url, err := pictures.ProfilePicture(ctx, jid)
	if err != nil && !profilePictureMissing(err) {
		return nil, err
	}
	// Who may see a picture depends on the account that asks, so an answer for a login
	// that has ended is not used. whatsmeow also repeats the query on its own reconnect,
	// before the status is open again. A URL is good then, but "no picture" clears the
	// stored one, so it waits for a login that is known to be complete.
	rt.mu.Lock()
	changed := rt.gen != gen || rt.client != cli || rt.marked || rt.logout != nil ||
		(url == nil && rt.status != "open")
	rt.mu.Unlock()
	if changed {
		return nil, fmt.Errorf("session changed during the profile picture lookup")
	}
	return url, nil
}
