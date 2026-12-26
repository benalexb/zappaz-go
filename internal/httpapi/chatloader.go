package httpapi

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/realtime"
)

// chatLoader gives the socket hub the chat rows that a change names.
type chatLoader struct{ store *chat.Store }

func (l chatLoader) Load(ctx context.Context, change events.ChatChange) (realtime.ChatSnapshot, error) {
	found, err := l.store.LoadChange(ctx, change)
	if err != nil {
		return realtime.ChatSnapshot{}, err
	}
	var out realtime.ChatSnapshot
	if out.Conversation, err = snapshotJSON(found.Conversation); err != nil {
		return realtime.ChatSnapshot{}, err
	}
	if out.Contact, err = snapshotJSON(found.Contact); err != nil {
		return realtime.ChatSnapshot{}, err
	}
	if out.Message, err = snapshotJSON(found.Message); err != nil {
		return realtime.ChatSnapshot{}, err
	}
	if found.Message != nil {
		if out.Media, err = snapshotJSON(found.Message.Media); err != nil {
			return realtime.ChatSnapshot{}, err
		}
	}
	return out, nil
}

// snapshotJSON leaves a missing row empty, which the hub does not send.
func snapshotJSON[T any](row *T) (json.RawMessage, error) {
	if row == nil {
		return nil, nil
	}
	body, err := json.Marshal(row)
	if err != nil {
		return nil, fmt.Errorf("encode chat snapshot: %w", err)
	}
	return body, nil
}
