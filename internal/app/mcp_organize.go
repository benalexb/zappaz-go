package app

import (
	"context"
	"maps"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/pgtext"
)

// The tools that keep the chats of a session tidy. Contacts, labels and the read state exist only in Zappaz.

type mcpContact struct {
	ContactID   string `json:"contactId"`
	Name        string `json:"name"`
	PhoneNumber string `json:"phoneNumber,omitempty"`
	JID         string `json:"jid"`
	Email       string `json:"email,omitempty"`
	Annotations string `json:"annotations,omitempty"`
}

type mcpLabel struct {
	LabelID     string `json:"labelId"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

func (b *mcpBackend) FetchOlderMessages(ctx context.Context, sessionID, conversationID string) (any, error) {
	return b.chats.FetchOlderMessages(ctx, sessionID, conversationID, b.older)
}

func (b *mcpBackend) MarkConversation(ctx context.Context, sessionID, conversationID string, read bool) (any, error) {
	if err := chat.RequireUUID("conversationId", conversationID); err != nil {
		return nil, err
	}
	if err := b.chats.SetReadState(ctx, sessionID, conversationID, read); err != nil {
		return nil, err
	}
	item, err := b.chats.GetConversation(ctx, sessionID, conversationID)
	if err != nil {
		return nil, err
	}
	return mcpConversationOf(item), nil
}

func (b *mcpBackend) ListLabels(ctx context.Context, sessionID string) (any, error) {
	labels, err := b.chats.ListLabels(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	out := make([]mcpLabel, len(labels))
	for i, label := range labels {
		out[i] = mcpLabel{LabelID: label.ID, Name: label.Name, Description: label.Description}
	}
	return map[string][]mcpLabel{"data": out}, nil
}

func (b *mcpBackend) SetConversationLabels(ctx context.Context, sessionID, conversationID string, labelIDs []string) (any, error) {
	if err := chat.RequireUUID("conversationId", conversationID); err != nil {
		return nil, err
	}
	raw := make([]any, len(labelIDs))
	for i, id := range labelIDs {
		raw[i] = id
	}
	ids, err := chat.ParseLabelIDs(map[string]any{"labelIds": raw})
	if err != nil {
		return nil, err
	}
	item, err := b.chats.SetConversationLabels(ctx, sessionID, conversationID, ids)
	if err != nil {
		return nil, err
	}
	return mcpConversationOf(item), nil
}

func (b *mcpBackend) ListContacts(ctx context.Context, sessionID, query string, limit int, cursor string) (any, error) {
	for {
		list, err := mcpSearch(query, cursor, func(form string) (chat.ContactList, bool, error) {
			list, err := b.chats.ListContacts(ctx, sessionID, b.secret, chat.ContactQuery{Q: form, Limit: limit, Cursor: cursor})
			return list, len(list.Data) > 0, err
		})
		if err != nil {
			return nil, err
		}
		out := mcpPage[mcpContact]{
			Data: make([]mcpContact, len(list.Data)),
			Page: chat.PageInfo{HasMore: list.HasMore, NextCursor: list.NextCursor},
		}
		for i, item := range list.Data {
			out.Data[i] = mcpContactOf(item)
		}
		fits, err := mcpFit(out.Data, false)
		if err != nil {
			return nil, err
		}
		if fits == len(out.Data) {
			return out, nil
		}
		limit = fits // as in ListMessages
	}
}

// SaveContact saves any contact by its ID, or a new one by its phone number. The two are apart because an agent that
// only knows a number would otherwise overwrite the name and the notes of a saved contact without seeing them.
func (b *mcpBackend) SaveContact(ctx context.Context, sessionID string, data map[string]any) (any, error) {
	data = maps.Clone(data)
	for key, value := range data {
		if text, ok := value.(string); ok {
			data[key] = pgtext.Clean(text)
		}
	}
	id, byID := data["contactId"].(string)
	if _, byPhone := data["phoneNumber"]; byID == byPhone {
		return nil, apperr.BadRequest("Send either contactId or phoneNumber")
	}
	if !byID {
		input, err := chat.ParseSaveContact(data)
		if err != nil {
			return nil, err
		}
		saved, err := b.chats.SaveContact(ctx, sessionID, input)
		if err != nil {
			return nil, err
		}
		return mcpContactOf(saved), nil
	}
	if err := chat.RequireUUID("contactId", id); err != nil {
		return nil, err
	}
	delete(data, "contactId")
	input, err := chat.ParseUpdateContact(data)
	if err != nil {
		return nil, err
	}
	saved, err := b.chats.SaveExistingContact(ctx, sessionID, id, input)
	if err != nil {
		return nil, err
	}
	return mcpContactOf(saved), nil
}

func mcpContactOf(item chat.ContactDTO) mcpContact {
	return mcpContact{
		ContactID: item.ID, Name: item.DisplayName, PhoneNumber: mcpText(item.PhoneNumber), JID: item.JID,
		Email: mcpText(item.Email), Annotations: mcpText(item.Annotations),
	}
}
