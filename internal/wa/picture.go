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
func (e *Engine) ContactPicture(ctx context.Context, sessionID, jid string) (*string, error) {
	rt := e.runtime(sessionID)
	if rt == nil {
		return nil, fmt.Errorf("session is not open")
	}
	rt.mu.Lock()
	cli := rt.client
	open := rt.status == "open"
	rt.mu.Unlock()
	if !open || cli == nil {
		return nil, fmt.Errorf("session is not open")
	}
	pictures, ok := cli.(interface {
		ProfilePicture(context.Context, string) (*string, error)
	})
	if !ok {
		return nil, fmt.Errorf("profile picture lookup is unavailable")
	}
	return pictures.ProfilePicture(ctx, jid)
}
