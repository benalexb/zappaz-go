package app

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/httpapi"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/benalexb/zappaz-go/internal/mcpserver"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/benalexb/zappaz-go/internal/pgtext"
)

// mcpFound is one message of a search, with its chat. Position is a cursor of list_messages.
type mcpFound struct {
	ConversationID string     `json:"conversationId"`
	Chat           string     `json:"chat"`
	JID            string     `json:"jid"`
	IsGroup        bool       `json:"isGroup"`
	Position       string     `json:"position"`
	Message        mcpMessage `json:"message"`
}

// mcpFile says what the file of a message is. Shown is false when its content is not in the result, and Note says why.
type mcpFile struct {
	MessageID   string `json:"messageId"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Pages       int    `json:"pages,omitempty"`
	Shown       bool   `json:"shown"`
	Note        string `json:"note,omitempty"`
	Content     string `json:"content,omitempty"`
}

func (b *mcpBackend) SearchMessages(ctx context.Context, sessionID string, args map[string]any) (any, error) {
	query, err := mcpSearchQuery(args)
	if err != nil {
		return nil, err
	}
	for {
		list, err := b.chats.SearchMessages(ctx, sessionID, b.secret, query)
		if err != nil {
			return nil, err
		}
		out := mcpPage[mcpFound]{
			Data: make([]mcpFound, len(list.Data)),
			Page: chat.PageInfo{HasMore: list.HasMore, NextCursor: list.NextCursor},
		}
		for i, hit := range list.Data {
			out.Data[i] = mcpFound{
				ConversationID: hit.Conversation.ID, Chat: mcpCut(hit.Conversation.DisplayName, maxName), JID: hit.JID,
				IsGroup: hit.Conversation.IsGroup, Position: hit.Position, Message: mcpMessageOf(hit.Message, maxText),
			}
		}
		fits, err := mcpFit(out.Data, false)
		if err != nil {
			return nil, err
		}
		if fits == len(out.Data) {
			return out, nil
		}
		query.Limit = fits // as in ListMessages
	}
}

// mcpSearchQuery reads arguments that the schema of the tool has checked. Only the times are not in it.
func mcpSearchQuery(args map[string]any) (chat.SearchQuery, error) {
	text := func(name string) string { value, _ := args[name].(string); return value }
	query := chat.SearchQuery{
		Text: pgtext.Clean(text("query")), ConversationID: text("conversationId"), Cursor: text("cursor"),
	}
	if limit, ok := args["limit"].(json.Number); ok {
		n, err := limit.Int64()
		if err != nil {
			return chat.SearchQuery{}, apperr.BadRequest("Invalid limit")
		}
		query.Limit = int(n)
	}
	if fromMe, ok := args["fromMe"].(bool); ok {
		query.FromMe = &fromMe
	}
	if query.ConversationID != "" {
		if err := chat.RequireUUID("conversationId", query.ConversationID); err != nil {
			return chat.SearchQuery{}, err
		}
	}
	var err error
	if query.Since, err = mcpTime("since", text("since")); err != nil {
		return chat.SearchQuery{}, err
	}
	query.Until, err = mcpTime("until", text("until"))
	return query, err
}

func mcpTime(name, value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	at, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, apperr.BadRequest(name + " needs a date, a time and a time zone, such as 2026-12-28T00:00:00-03:00")
	}
	return at, nil
}

// mcpDownload is a link to the file of a message. The sender chose the name and the type.
type mcpDownload struct {
	MessageID   string    `json:"messageId"`
	Type        string    `json:"type"`
	Description string    `json:"description"`
	FileName    string    `json:"fileName,omitempty"`
	MimeType    string    `json:"mimeType,omitempty"`
	URL         string    `json:"url"`
	ExpiresAt   time.Time `json:"expiresAt"`
	Downloads   int       `json:"downloads"`
}

// messageWithFile returns a message that has a file and was not deleted.
func (b *mcpBackend) messageWithFile(ctx context.Context, sessionID, conversationID, messageID string) (chat.MessageDTO, error) {
	item, err := b.chats.MessageByWhatsAppID(ctx, sessionID, conversationID, messageID)
	if err != nil {
		return chat.MessageDTO{}, err
	}
	if item.DeletedAt != nil {
		return chat.MessageDTO{}, apperr.NotFound("The message was deleted")
	}
	if item.Media == nil {
		return chat.MessageDTO{}, apperr.BadRequest("The message has no file")
	}
	return item, nil
}

// CreateMediaDownload makes a link to the file of a message, of any kind.
func (b *mcpBackend) CreateMediaDownload(ctx context.Context, sessionID, conversationID, messageID string) (any, error) {
	item, err := b.messageWithFile(ctx, sessionID, conversationID, messageID)
	if err != nil {
		return nil, err
	}
	link, err := b.files.CreateDownload(ctx, sessionID, conversationID, item.Media.ID)
	if err != nil {
		return nil, err
	}
	out := mcpDownload{
		MessageID: item.MessageID, Type: item.Type, Description: mcpCut(mcpMedia(item.Type, item.Media), maxAbout),
		FileName: mcpCut(mcpText(item.Media.FileName), maxAbout), MimeType: mcpCut(mcpText(item.Media.MimeType), maxName),
		URL: b.appURL + httpapi.DownloadPath + link.Token, ExpiresAt: link.ExpiresAt, Downloads: media.DownloadUses,
	}
	name := out.FileName
	if name == "" {
		name = item.Type
	}
	return mcpserver.LinkResult{URI: out.URL, Name: name, MimeType: out.MimeType, Info: out}, nil
}

// mcpTranscript is what a voice message says. An empty text means that nobody speaks.
type mcpTranscript struct {
	MessageID   string `json:"messageId"`
	Description string `json:"description"`
	Text        string `json:"text"`
	Note        string `json:"note,omitempty"`
}

// TranscribeVoiceMessage returns the text that the user has already, or asks the user's AI provider for it.
func (b *mcpBackend) TranscribeVoiceMessage(ctx context.Context, userID, sessionID, conversationID, messageID string) (any, error) {
	item, err := b.messageWithFile(ctx, sessionID, conversationID, messageID)
	if err != nil {
		return nil, err
	}
	if item.Type != "audio" {
		return nil, apperr.BadRequest("The message is not a voice message or an audio file")
	}
	heard, err := b.ai.Transcribe(ctx, userID, sessionID, conversationID, item.ID)
	if err != nil {
		return nil, err
	}
	out := mcpTranscript{
		MessageID: item.MessageID, Description: mcpCut(mcpMedia(item.Type, item.Media), maxAbout), Text: mcpCut(heard.Text, maxText),
	}
	switch {
	case heard.Text == "":
		out.Note = "Nobody speaks in the recording."
	case jsutil.LenUTF16(heard.Text) > maxText:
		out.Note = "The text is longer. This is its start."
	}
	return out, nil
}

// GetMessageMedia shows a photo, a sticker, a text file or the text of a PDF, and only describes any other file.
func (b *mcpBackend) GetMessageMedia(ctx context.Context, sessionID, conversationID, messageID string) (any, error) {
	item, err := b.messageWithFile(ctx, sessionID, conversationID, messageID)
	if err != nil {
		return nil, err
	}
	out := mcpFile{MessageID: item.MessageID, Type: item.Type, Description: mcpCut(mcpMedia(item.Type, item.Media), maxAbout)}
	if !media.CanView(item.Media.Kind, item.Media.MimeType) {
		out.Note = "This kind of file cannot be opened here. create_media_download gives a link to it."
		if item.Type == "audio" {
			out.Note += " transcribe_voice_message gives the text of what is said."
		}
		return out, nil
	}
	view, err := b.files.View(ctx, sessionID, conversationID, item.Media.ID, item.Media.Kind)
	if errors.Is(err, media.ErrNotViewable) {
		out.Note = "The content of the file cannot be shown here. It may be damaged, animated, too large, protected with a password, in an unusual text encoding, or of another type than its name says. create_media_download gives a link to it."
		return out, nil
	}
	if errors.Is(err, media.ErrPDFToolsMissing) {
		out.Note = "This server cannot read PDF files, because poppler-utils is not installed. create_media_download gives a link to the file."
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	out.Pages = view.Pages
	if view.PDF && view.Text == "" {
		out.Note = "The PDF has no text. It may be a scan. create_media_download gives a link to it."
		return out, nil
	}
	out.Shown = true
	if view.Image != nil {
		return mcpserver.ImageResult{Data: view.Image, MimeType: media.ViewMIME, Info: out}, nil
	}
	out.Content = mcpCut(view.Text, maxText)
	switch {
	case view.Truncated || jsutil.LenUTF16(view.Text) > maxText:
		out.Note = "The file is longer. This is its start."
	case view.Text == "":
		out.Note = "The file is empty."
	}
	return out, nil
}

func (b *mcpBackend) SendReaction(ctx context.Context, sessionID, conversationID, messageID, emoji string) (any, error) {
	emoji, err := chat.ParseReaction(map[string]any{"emoji": emoji})
	if err != nil {
		return nil, err
	}
	item, err := b.chats.MessageByWhatsAppID(ctx, sessionID, conversationID, messageID)
	if err != nil {
		return nil, err
	}
	editor, ok := b.messages.Sender.(chat.MessageEditor)
	if !ok {
		return nil, mcpInternal(errors.New("message editor is not configured"))
	}
	saved, err := b.chats.ReactToMessage(ctx, sessionID, conversationID, item.ID, emoji, editor)
	if err != nil {
		return nil, err
	}
	return mcpMessageOf(saved, maxText), nil
}
