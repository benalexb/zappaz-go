package app

import (
	"context"
	"errors"

	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/sessions"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
)

// engineSink is the WhatsApp engine's chat store. Logout cleanup stays on the session cleaner.
type engineSink struct {
	chat  *chat.Store
	clear *sessions.Cleaner
}

var _ wa.MessageSink = engineSink{}

// wa.rawPersister is unexported. Without PersistRaw, a media retry path is not written back.
var _ interface {
	PersistRaw(context.Context, string, normalize.Key, []byte) error
} = engineSink{}

func (s engineSink) ClearSessionMessages(ctx context.Context, sessionID string) error {
	if s.clear == nil {
		return nil
	}
	return s.clear.ClearSessionMessages(ctx, sessionID)
}

func (s engineSink) StoreMessage(ctx context.Context, sessionID string, env *normalize.Envelope, source events.Source, ownJID, clientRequestID string) (*wa.StoredRef, error) {
	if s.chat == nil {
		return nil, errors.New("chat store is not configured")
	}
	ref, err := s.chat.StoreMessage(ctx, sessionID, env, source, ownJID, clientRequestID)
	if err != nil || ref == nil {
		return nil, err
	}
	return &wa.StoredRef{ID: ref.ID, ConversationID: ref.ConversationID, MessageID: ref.MessageID, ContactID: ref.ContactID}, nil
}

func (s engineSink) UpdateMessage(ctx context.Context, sessionID string, key normalize.Key, update wa.MessageUpdate, ownJID string) error {
	if s.chat == nil {
		return errors.New("chat store is not configured")
	}
	return s.chat.UpdateMessage(ctx, sessionID, key, chat.MessageUpdate{
		Status: update.Status, Deleted: update.Deleted, Message: update.Message, MessageNil: update.MessageNil,
		PollUpdates: update.PollUpdates, FinalLiveLocation: update.FinalLiveLocation,
	}, ownJID)
}

func (s engineSink) DeleteChatMessages(ctx context.Context, sessionID, jid string) error {
	if s.chat == nil {
		return errors.New("chat store is not configured")
	}
	return s.chat.DeleteChatMessages(ctx, sessionID, jid)
}

func (s engineSink) StoreContacts(ctx context.Context, sessionID string, contacts []wa.ContactChange) (wa.BatchCounts, error) {
	if s.chat == nil {
		return wa.BatchCounts{}, errors.New("chat store is not configured")
	}
	in := make([]chat.ContactInput, len(contacts))
	for i, contact := range contacts {
		in[i] = chat.ContactInput{
			ID: contact.ID, Name: contact.Name, Notify: contact.Notify, ImgURL: contact.ImgURL, LID: contact.LID, Phone: contact.Phone,
		}
	}
	out, err := s.chat.StoreContacts(ctx, sessionID, in)
	return wa.BatchCounts{Processed: out.Processed, Conflicts: out.Conflicts}, err
}

func (s engineSink) StoreChatSummaries(ctx context.Context, sessionID string, chats []wa.ChatSummary) (wa.BatchCounts, error) {
	if s.chat == nil {
		return wa.BatchCounts{}, errors.New("chat store is not configured")
	}
	in := make([]chat.ChatSummary, len(chats))
	for i, summary := range chats {
		in[i] = chat.ChatSummary{ID: summary.ID, Name: summary.Name}
	}
	out, err := s.chat.StoreChatSummaries(ctx, sessionID, in)
	return wa.BatchCounts{Processed: out.Processed, Conflicts: out.Conflicts}, err
}

func (s engineSink) StoreGroupNames(ctx context.Context, sessionID string, names []wa.GroupName) error {
	if s.chat == nil {
		return errors.New("chat store is not configured")
	}
	in := make([]chat.GroupName, len(names))
	for i, group := range names {
		in[i] = chat.GroupName(group)
	}
	return s.chat.StoreGroupNames(ctx, sessionID, in)
}

func (s engineSink) EnrichContactPhones(ctx context.Context, sessionID string, lookup func(context.Context, string) (string, error), lids []string) error {
	if s.chat == nil {
		return nil
	}
	return s.chat.EnrichContactPhones(ctx, sessionID, lookup, lids)
}

func (s engineSink) PersistRaw(ctx context.Context, sessionID string, key normalize.Key, raw []byte) error {
	if s.chat == nil {
		return errors.New("chat store is not configured")
	}
	return s.chat.PersistRaw(ctx, sessionID, key, raw)
}

func (s engineSink) FindRawMessage(ctx context.Context, sessionID, waID, chatJID string) (*normalize.Envelope, error) {
	if s.chat == nil {
		return nil, nil
	}
	raw, err := s.chat.FindRawMessage(ctx, sessionID, waID, chatJID)
	if err != nil || raw == nil {
		return nil, err
	}
	return raw.Envelope, nil
}
