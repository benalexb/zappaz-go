package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/benalexb/zappaz-go/internal/pgtext"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
)

// The chat tools answer a language model, so they return less than the web app reads: no thumbnails, revisions or
// paths. Lengths are in UTF-16 units, as everywhere in the API.
const (
	// maxPageChars is the size at which a page ends early. claude.ai cuts a result at about 150,000 characters.
	maxPageChars = 100_000
	maxText      = 65_536 // the longest text that WhatsApp sends
	maxShortText = 200    // a last message or a quote
	maxAbout     = 1_000  // a description, which can list many contacts or options
	maxName      = 100
	maxID        = 128 // the longest ID that a send takes in quoted
	maxEmoji     = 40
	maxReactions = 50
)

type mcpPage[T any] struct {
	Data       []T                     `json:"data"`
	Page       chat.PageInfo           `json:"page"`
	Boundaries *chat.MessageBoundaries `json:"boundaries,omitempty"`
}

type mcpConversation struct {
	ConversationID string      `json:"conversationId"`
	ContactID      string      `json:"contactId,omitempty"`
	Name           string      `json:"name"`
	PhoneNumber    string      `json:"phoneNumber,omitempty"`
	JID            string      `json:"jid"`
	IsGroup        bool        `json:"isGroup"`
	UnreadCount    int32       `json:"unreadCount"`
	LabelIDs       []string    `json:"labelIds,omitempty"`
	LastActivityAt *string     `json:"lastActivityAt"`
	LastMessage    *mcpMessage `json:"lastMessage"`
}

// mcpMessage leaves out what is empty. MessageID is the WhatsApp ID, the only one that other tools take.
type mcpMessage struct {
	MessageID   string        `json:"messageId"`
	Time        string        `json:"time"`
	FromMe      bool          `json:"fromMe"`
	SenderName  string        `json:"senderName,omitempty"`
	SenderJID   string        `json:"senderJid,omitempty"`
	Type        string        `json:"type"`
	Text        string        `json:"text,omitempty"`
	Description string        `json:"description,omitempty"`
	ReplyTo     *mcpReply     `json:"replyTo,omitempty"`
	Reactions   []mcpReaction `json:"reactions,omitempty"`
	Status      string        `json:"status,omitempty"`
	Edited      bool          `json:"edited,omitempty"`
	Deleted     bool          `json:"deleted,omitempty"`
}

type mcpReply struct {
	MessageID string `json:"messageId"`
	FromMe    *bool  `json:"fromMe,omitempty"`
	SenderJID string `json:"senderJid,omitempty"`
	Type      string `json:"type"`
	Text      string `json:"text,omitempty"`
}

type mcpReaction struct {
	Emoji     string `json:"emoji"`
	FromMe    bool   `json:"fromMe"`
	SenderJID string `json:"senderJid,omitempty"`
}

func (b *mcpBackend) ListConversations(ctx context.Context, sessionID, query, labelID string, limit int, cursor string) (any, error) {
	if labelID != "" {
		if err := chat.RequireUUID("labelId", labelID); err != nil {
			return nil, err
		}
	}
	list, err := mcpSearch(query, cursor, func(form string) (chat.ConversationList, bool, error) {
		list, err := b.chats.ListConversations(ctx, sessionID, b.secret, chat.ConversationQuery{Q: form, LabelID: labelID, Limit: limit, Cursor: cursor})
		return list, len(list.Data) > 0, err
	})
	if err != nil {
		return nil, err
	}
	out := mcpPage[mcpConversation]{
		Data: make([]mcpConversation, len(list.Data)),
		Page: chat.PageInfo{HasMore: list.HasMore, NextCursor: list.NextCursor},
	}
	for i, item := range list.Data {
		out.Data[i] = mcpConversationOf(item)
	}
	return out, nil
}

func (b *mcpBackend) ListMessages(ctx context.Context, sessionID, conversationID string, limit int, before, after string) (any, error) {
	for {
		list, err := b.chats.ListMessages(ctx, sessionID, conversationID, b.secret, chat.MessageQuery{Limit: limit, Before: before, After: after})
		if err != nil {
			return nil, err
		}
		out := mcpPage[mcpMessage]{
			Data:       make([]mcpMessage, len(list.Data)),
			Page:       chat.PageInfo{HasMore: list.HasMore, NextCursor: list.NextCursor},
			Boundaries: &chat.MessageBoundaries{First: list.First, Last: list.Last},
		}
		for i, item := range list.Data {
			out.Data[i] = mcpMessageOf(item, maxText)
		}
		fits, err := mcpFit(out.Data, after == "")
		if err != nil {
			return nil, err
		}
		if fits == len(out.Data) {
			return out, nil
		}
		// A shorter page has its cursors right, so the page is read again instead of cut. fits is below limit
		// and never 0, so this ends.
		limit = fits
	}
}

// mcpSearch runs a list with each way to write the query until one finds something.
func mcpSearch[T any](query, cursor string, list func(form string) (page T, found bool, err error)) (T, error) {
	var page T
	var found bool
	var err error
	for _, form := range mcpSearches(query) {
		page, found, err = list(form)
		if cursor != "" && err == nil {
			break // a cursor is valid only for the form that found its page
		}
		if cursor == "" && (err != nil || found) {
			break
		}
	}
	return page, err
}

// mcpFit counts the items that fit in one result, starting at the end where the page starts. It is at least 1.
func mcpFit[T any](items []T, fromEnd bool) (int, error) {
	size := 0
	for i := range items {
		at := i
		if fromEnd {
			at = len(items) - 1 - i
		}
		raw, err := encodeJSON(items[at])
		if err != nil {
			return 0, mcpInternal(err)
		}
		size += jsutil.LenUTF16(string(raw))
		if size > maxPageChars && i > 0 {
			return i, nil
		}
	}
	return len(items), nil
}

// mcpSearches returns the ways to search for what a caller wrote, to be tried in order until one finds something. The
// store has the digits of a phone number, in the form that WhatsApp knows, while people write +55 11 98888-7777.
func mcpSearches(query string) []string {
	query = pgtext.Clean(jsutil.Trim(query))
	searches := []string{query}
	digits := strings.Map(func(r rune) rune {
		if strings.ContainsRune("+-(). \u00a0", r) {
			return -1
		}
		return r
	}, strings.TrimSuffix(query, "@s.whatsapp.net"))
	if strings.Trim(digits, "0123456789") != "" || digits == "" {
		return searches
	}
	if digits != query {
		searches = append(searches, digits)
	}
	if other := jidutil.OtherForm(digits); other != "" {
		searches = append(searches, other)
	}
	return searches
}

func mcpConversationOf(item chat.ConversationDTO) mcpConversation {
	out := mcpConversation{
		ConversationID: item.ID, Name: mcpCut(item.DisplayName, maxName), JID: item.JID, IsGroup: item.IsGroup,
		UnreadCount: item.UnreadCount, LabelIDs: item.LabelIDs, LastActivityAt: item.LastActivityAt,
	}
	if item.Contact != nil {
		out.ContactID, out.PhoneNumber = item.Contact.ID, mcpText(item.Contact.PhoneNumber)
	}
	if item.LastMessage != nil {
		last := mcpMessageOf(*item.LastMessage, maxShortText)
		last.Description = mcpCut(last.Description, maxShortText)
		last.ReplyTo, last.Reactions = nil, nil
		out.LastMessage = &last
	}
	return out
}

func mcpMessageOf(item chat.MessageDTO, textLimit int) mcpMessage {
	out := mcpMessage{MessageID: item.MessageID, Time: item.OrderAt, FromMe: item.FromMe, Type: item.Type}
	if item.FromMe {
		out.Status = mcpText(item.Status)
	} else {
		out.SenderName = mcpCut(mcpText(item.Sender.Name), maxName)
		out.SenderJID = mcpText(item.Sender.JID)
	}
	if item.DeletedAt != nil {
		out.Deleted = true
		return out
	}
	out.Edited = item.EditedAt != nil
	if !mcpPlaceholder(item.Type) {
		out.Text = mcpCut(mcpText(item.Text), textLimit)
	}
	out.Description = mcpCut(mcpDescribe(item), maxAbout)
	for _, reaction := range item.Reactions {
		if reaction.Emoji == "" || len(out.Reactions) == maxReactions { // an empty one was taken back
			continue
		}
		out.Reactions = append(out.Reactions, mcpReaction{
			Emoji: mcpCut(reaction.Emoji, maxEmoji), FromMe: reaction.FromMe, SenderJID: mcpCut(reaction.SenderJID, maxID),
		})
	}
	// The sender of a reply writes the ID and the text of its quote. Nothing checks them, and no real ID is this long.
	if reply := item.ReplyTo; reply != nil && len(reply.MessageID) <= maxID && len(mcpText(reply.SenderJID)) <= maxID {
		out.ReplyTo = &mcpReply{
			MessageID: reply.MessageID, FromMe: reply.FromMe, SenderJID: mcpText(reply.SenderJID), Type: reply.Type,
		}
		if !mcpPlaceholder(reply.Type) {
			out.ReplyTo.Text = mcpCut(mcpText(reply.Text), maxShortText)
		}
	}
	return out
}

// mcpPlaceholder reports the types whose text the server made up. The description says the same from the fields.
func mcpPlaceholder(kind string) bool {
	return kind == "album" || kind == "system" || kind == "unavailable"
}

// mcpDescribe says in English what a message has besides its text. It is empty for a plain text.
func mcpDescribe(item chat.MessageDTO) string {
	parts := []string{mcpContent(item)}
	if item.Interactive != nil {
		parts = append(parts, mcpInteractive(*item.Interactive))
	}
	return mcpJoin(". ", parts...)
}

func mcpContent(item chat.MessageDTO) string {
	switch item.Type {
	case "text":
		return ""
	case "image", "video", "audio", "document", "sticker":
		return mcpMedia(item.Type, item.Media)
	case "location":
		return mcpLocation(item.Location)
	case "contact":
		return mcpContacts(item.Contacts)
	case "poll":
		return mcpPoll(item.Poll)
	case "album":
		if item.Album == nil {
			return "Album"
		}
		return fmt.Sprintf("Album, images: %d, videos: %d", item.Album.ExpectedImageCount, item.Album.ExpectedVideoCount)
	case "group_invite":
		return mcpInvite(item.GroupInvite)
	case "system":
		return mcpSystem(item.System)
	case "unavailable":
		if item.Unavailable != nil && item.Unavailable.Reason == "linked_device" {
			return "Not available on this linked device. The phone can show it"
		}
		return "Content not available"
	default:
		return "Content that Zappaz does not support. The phone can show it"
	}
}

func mcpMedia(kind string, media *chat.MediaDTO) string {
	name := strings.ToUpper(kind[:1]) + kind[1:]
	if media == nil {
		return name
	}
	if media.Voice {
		name = "Voice message"
	}
	var length, size, mime string
	if media.Duration != nil {
		length = strconv.FormatFloat(*media.Duration, 'f', 0, 64) + " s"
	}
	if media.Size != nil {
		size = mcpBytes(*media.Size)
	}
	if kind == "document" {
		mime = mcpQuote(mcpText(media.MimeType))
	}
	return mcpJoin(", ", name, mcpQuote(mcpText(media.FileName)), mime, length, size)
}

func mcpBytes(n float64) string {
	if n < 999_950 {
		return strconv.FormatFloat(n/1_000, 'f', 1, 64) + " kB"
	}
	return strconv.FormatFloat(n/1_000_000, 'f', 1, 64) + " MB"
}

func mcpLocation(location *chat.LocationDTO) string {
	if location == nil {
		return "Location"
	}
	name, point := "Location", ""
	if location.Ended {
		name = "Live location, ended"
	}
	if location.Latitude != nil && location.Longitude != nil {
		point = "latitude " + mcpNumber(*location.Latitude) + ", longitude " + mcpNumber(*location.Longitude)
	}
	return mcpJoin(", ", name, mcpQuote(mcpText(location.Name)), mcpQuote(mcpText(location.Address)), point)
}

func mcpContacts(contacts []normalize.SharedContact) string {
	cards := make([]string, 0, len(contacts))
	for _, contact := range contacts {
		card := []string{mcpText(contact.Name)}
		if contact.Parsed != nil {
			for _, phone := range contact.Parsed.Phones {
				card = append(card, phone.Number)
			}
		}
		cards = append(cards, mcpQuote(mcpJoin(", ", card...)))
	}
	return mcpJoin(": ", "Contact", mcpJoin("; ", cards...))
}

func mcpPoll(poll *normalize.Poll) string {
	if poll == nil {
		return "Poll"
	}
	options := make([]string, len(poll.Options))
	for i, option := range poll.Options {
		options[i] = fmt.Sprintf("%s %d", mcpQuote(option.Name), option.Votes)
	}
	return mcpJoin(": ", "Poll, votes", mcpJoin(", ", options...))
}

func mcpInvite(invite *normalize.GroupInvite) string {
	if invite == nil {
		return "Group invite"
	}
	expires := mcpText(invite.ExpiresAt)
	if expires != "" {
		expires = "expires " + expires
	}
	return mcpJoin(", ", "Group invite", mcpQuote(mcpText(invite.Name)), mcpQuote(mcpText(invite.URL)), expires)
}

func mcpSystem(system *normalize.System) string {
	switch {
	case system == nil:
		return "Chat notice"
	case system.Kind == "disappearing_mode" && system.Duration == nil:
		return "Disappearing messages setting changed"
	case system.Kind == "disappearing_mode" && *system.Duration == 0:
		return "Disappearing messages turned off"
	case system.Kind == "disappearing_mode":
		return fmt.Sprintf("Messages now disappear after %d seconds", *system.Duration)
	case system.Kind == "block_contact" && system.Blocked == nil:
		return "Block setting changed"
	case system.Kind == "block_contact" && *system.Blocked:
		return "Contact blocked"
	case system.Kind == "block_contact":
		return "Contact unblocked"
	default:
		return "Chat notice"
	}
}

func mcpInteractive(item normalize.Interactive) string {
	var buttons, rows []string
	for _, button := range item.Buttons {
		buttons = append(buttons, mcpJoin(" ", mcpQuote(mcpText(button.Text)), mcpQuote(mcpText(button.URL))))
	}
	if item.List != nil {
		for _, section := range item.List.Sections {
			for _, row := range section.Rows {
				rows = append(rows, mcpQuote(row.Title))
			}
		}
	}
	out := []string{}
	for _, part := range []struct{ name, text string }{
		{"Title", mcpQuote(mcpText(item.Title))}, {"Footer", mcpQuote(mcpText(item.Footer))},
		{"Buttons", mcpJoin(", ", buttons...)}, {"List", mcpJoin(", ", rows...)},
	} {
		if part.text != "" {
			out = append(out, part.name+": "+part.text)
		}
	}
	if pay := item.Payment; pay != nil {
		out = append(out, fmt.Sprintf("Payment request: %s %s, PIX code %s", pay.Currency,
			mcpNumber(float64(pay.TotalAmount.Value)/float64(max(pay.TotalAmount.Offset, 1))), mcpQuote(pay.PixCode)))
	}
	return mcpJoin(". ", out...)
}

// mcpJoin joins what is not empty.
func mcpJoin(sep string, parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, sep)
}

// mcpNumber writes a number without an exponent.
func mcpNumber(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) }

// mcpQuote marks what the sender wrote. A quotation mark in it would let the sender write the rest of the description.
func mcpQuote(text string) string {
	if text == "" {
		return ""
	}
	return `"` + strings.ReplaceAll(text, `"`, "'") + `"`
}

func mcpText(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

// mcpCut limits a text that a sender chose. A control character takes six characters in JSON and says nothing, so it
// becomes a space.
func mcpCut(text string, limit int) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !strings.ContainsRune("\n\r\t", r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, text)
	if cut := jsutil.TruncateUTF16(text, limit); cut != text {
		return cut + "…"
	}
	return text
}
