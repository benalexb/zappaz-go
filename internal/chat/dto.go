package chat

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
)

const dtoTime = "2006-01-02T15:04:05.000Z"

// Status names follow §13.4. normalize keeps the table private.
var dtoStatus = []string{"error", "pending", "sent", "delivered", "read", "played"}

// ContactDTO is one address-book row plus the name the UI shows.
type ContactDTO struct {
	ID              string  `json:"id"`
	SessionID       string  `json:"sessionId"`
	CreatedAt       string  `json:"createdAt"`
	UpdatedAt       string  `json:"updatedAt"`
	Revision        int32   `json:"revision"`
	JID             string  `json:"jid"`
	PhoneNumber     *string `json:"phoneNumber"`
	Lid             *string `json:"lid"`
	Name            *string `json:"name"`
	LocalName       *string `json:"localName"`
	IsSaved         bool    `json:"isSaved"`
	Email           *string `json:"email"`
	Annotations     *string `json:"annotations"`
	PushName        *string `json:"pushName"`
	DisplayName     string  `json:"displayName"`
	AvatarURL       *string `json:"avatarUrl"`
	AvatarCheckedAt *string `json:"avatarCheckedAt"`
}

// ThumbnailDTO is a JPEG preview. Width and height stay null when unknown.
type ThumbnailDTO struct {
	MimeType string `json:"mimeType"`
	Base64   string `json:"base64"`
	Width    *int   `json:"width"`
	Height   *int   `json:"height"`
}

// MediaDTO is one attachment row and the path that serves its bytes.
type MediaDTO struct {
	ID              string        `json:"id"`
	SessionID       string        `json:"sessionId"`
	CreatedAt       string        `json:"createdAt"`
	UpdatedAt       string        `json:"updatedAt"`
	Revision        int32         `json:"revision"`
	ConversationID  string        `json:"conversationId"`
	MessageRecordID string        `json:"messageRecordId"`
	Kind            string        `json:"kind"`
	MimeType        *string       `json:"mimeType"`
	FileName        *string       `json:"fileName"`
	Size            *float64      `json:"size"`
	Duration        *float64      `json:"duration"`
	Width           *int          `json:"width"`
	Height          *int          `json:"height"`
	Voice           bool          `json:"voice"`
	Thumbnail       *ThumbnailDTO `json:"thumbnail"`
	StorageStatus   string        `json:"storageStatus"`
	ContentPath     string        `json:"contentPath"`
}

// SenderDTO is the message author shown in the chat.
type SenderDTO struct {
	JID  *string `json:"jid"`
	Name *string `json:"name"`
}

// ReplyMediaDTO is the small preview kept on a quote.
type ReplyMediaDTO struct {
	MimeType  *string       `json:"mimeType"`
	FileName  *string       `json:"fileName"`
	Thumbnail *ThumbnailDTO `json:"thumbnail"`
}

// ReplyDTO is a quote. messageRecordId stays null: the UI only has the WhatsApp id.
type ReplyDTO struct {
	MessageRecordID *string                   `json:"messageRecordId"`
	MessageID       string                    `json:"messageId"`
	SenderJID       *string                   `json:"senderJid"`
	FromMe          *bool                     `json:"fromMe"`
	Type            string                    `json:"type"`
	Text            *string                   `json:"text"`
	Contacts        []normalize.SharedContact `json:"contacts"`
	Media           *ReplyMediaDTO            `json:"media"`
}

// LocationDTO is a pin, or the last position of a live share when Ended is true. Missing coordinates stay null, including a real 0 that was never sent.
type LocationDTO struct {
	Latitude  *float64      `json:"latitude"`
	Longitude *float64      `json:"longitude"`
	Name      *string       `json:"name"`
	Address   *string       `json:"address"`
	URL       *string       `json:"url"`
	Thumbnail *ThumbnailDTO `json:"thumbnail"`
	Ended     bool          `json:"ended"`
}

// MessageDTO is one stored message. A deleted row keeps its identity and clears the body.
type MessageDTO struct {
	ID              string                    `json:"id"`
	SessionID       string                    `json:"sessionId"`
	CreatedAt       string                    `json:"createdAt"`
	UpdatedAt       string                    `json:"updatedAt"`
	Revision        int32                     `json:"revision"`
	ConversationID  string                    `json:"conversationId"`
	MessageID       string                    `json:"messageId"`
	ClientRequestID *string                   `json:"clientRequestId"`
	FromMe          bool                      `json:"fromMe"`
	Sender          SenderDTO                 `json:"sender"`
	Type            string                    `json:"type"`
	Text            *string                   `json:"text"`
	LinkPreview     *normalize.LinkPreview    `json:"linkPreview"`
	HasLink         bool                      `json:"hasLink"`
	Interactive     *normalize.Interactive    `json:"interactive"`
	Poll            *normalize.Poll           `json:"poll"`
	Album           *normalize.Album          `json:"album"`
	GroupInvite     *normalize.GroupInvite    `json:"groupInvite"`
	System          *normalize.System         `json:"system"`
	Unavailable     *normalize.Unavailable    `json:"unavailable"`
	Selection       *normalize.Selection      `json:"selection"`
	Status          *string                   `json:"status"`
	SentAt          *string                   `json:"sentAt"`
	OrderAt         string                    `json:"orderAt"`
	EditedAt        *string                   `json:"editedAt"`
	DeletedAt       *string                   `json:"deletedAt"`
	Media           *MediaDTO                 `json:"media"`
	ReplyTo         *ReplyDTO                 `json:"replyTo"`
	Location        *LocationDTO              `json:"location"`
	Contacts        []normalize.SharedContact `json:"contacts"`
	Mentions        []string                  `json:"mentions"`
	Ad              *normalize.Ad             `json:"ad,omitempty"`
	Reactions       []normalize.Reaction      `json:"reactions"`
}

// ConversationDTO is a private chat or a group. contact and avatarUrl are null for a group.
type ConversationDTO struct {
	LabelIDs                []string    `json:"labelIds"`
	ID                      string      `json:"id"`
	SessionID               string      `json:"sessionId"`
	CreatedAt               string      `json:"createdAt"`
	UpdatedAt               string      `json:"updatedAt"`
	Revision                int32       `json:"revision"`
	JID                     string      `json:"jid"`
	ContactID               *string     `json:"contactId"`
	Contact                 *ContactDTO `json:"contact"`
	DisplayName             string      `json:"displayName"`
	AvatarURL               *string     `json:"avatarUrl"`
	IsGroup                 bool        `json:"isGroup"`
	LastMessage             *MessageDTO `json:"lastMessage"`
	LastActivityAt          *string     `json:"lastActivityAt"`
	UnreadCount             int32       `json:"unreadCount"`
	LastReadMessageRecordID *string     `json:"lastReadMessageRecordId"`
}

// LibraryConversationDTO is the chat header a library row needs.
type LibraryConversationDTO struct {
	ID          string  `json:"id"`
	SessionID   string  `json:"sessionId"`
	DisplayName string  `json:"displayName"`
	AvatarURL   *string `json:"avatarUrl"`
	IsGroup     bool    `json:"isGroup"`
}

// LibraryEntryDTO pairs a message with that header.
type LibraryEntryDTO struct {
	Message      MessageDTO             `json:"message"`
	Conversation LibraryConversationDTO `json:"conversation"`
}

type contentDoc struct {
	LinkPreview *normalize.LinkPreview    `json:"linkPreview"`
	Interactive *normalize.Interactive    `json:"interactive"`
	Poll        *normalize.Poll           `json:"poll"`
	Album       *normalize.Album          `json:"album"`
	GroupInvite *normalize.GroupInvite    `json:"groupInvite"`
	System      *normalize.System         `json:"system"`
	Unavailable *normalize.Unavailable    `json:"unavailable"`
	Selection   *normalize.Selection      `json:"selection"`
	ReplyTo     *replyDoc                 `json:"replyTo"`
	Location    *locationDoc              `json:"location"`
	Contacts    []normalize.SharedContact `json:"contacts"`
	Mentions    []string                  `json:"mentions"`
	Ad          *normalize.Ad             `json:"ad"`
	Reactions   []normalize.Reaction      `json:"reactions"`
}

type replyDoc struct {
	ID       string                    `json:"id"`
	SenderID *string                   `json:"senderId"`
	FromMe   *bool                     `json:"fromMe"`
	Type     string                    `json:"type"`
	Text     *string                   `json:"text"`
	Contacts []normalize.SharedContact `json:"contacts"`
	Media    *replyMediaDoc            `json:"media"`
}

type replyMediaDoc struct {
	MimeType  *string              `json:"mimeType"`
	FileName  *string              `json:"fileName"`
	Thumbnail *normalize.Thumbnail `json:"thumbnail"`
}

type locationDoc struct {
	Latitude  *float64             `json:"latitude"`
	Longitude *float64             `json:"longitude"`
	Name      *string              `json:"name"`
	Address   *string              `json:"address"`
	URL       *string              `json:"url"`
	Thumbnail *normalize.Thumbnail `json:"thumbnail"`
	Ended     bool                 `json:"ended"`
}

// ContactDTOOf maps a contact row. displayName is the first filled name, then the phone, then the JID.
func ContactDTOOf(row dbq.WaContact) ContactDTO {
	return ContactDTO{
		ID: row.ID, SessionID: row.SessionID, CreatedAt: isoTime(row.CreatedAt), UpdatedAt: isoTime(row.UpdatedAt),
		Revision: row.Revision, JID: row.Jid, PhoneNumber: row.PhoneNumber, Lid: row.Lid, Name: row.Name,
		LocalName: row.LocalName, IsSaved: row.IsSaved, Email: row.Email, Annotations: row.Annotations,
		PushName: row.PushName, DisplayName: contactDisplay(row), AvatarURL: row.AvatarUrl,
		AvatarCheckedAt: isoTimePtr(row.AvatarCheckedAt),
	}
}

// MediaDTOOf maps an attachment. The thumbnail is only the stored JPEG.
func MediaDTOOf(row dbq.WaMessageMedium) MediaDTO {
	return MediaDTO{
		ID: row.ID, SessionID: row.SessionID, CreatedAt: isoTime(row.CreatedAt), UpdatedAt: isoTime(row.UpdatedAt),
		Revision: row.Revision, ConversationID: row.ConversationID, MessageRecordID: row.MessageID,
		Kind: row.Kind, MimeType: row.MimeType, FileName: row.FileName, Size: row.Size, Duration: row.Duration,
		Width: intPtr(row.Width), Height: intPtr(row.Height), Voice: row.Voice,
		Thumbnail: mediaThumbnail(row), StorageStatus: row.StorageStatus,
		ContentPath: fmt.Sprintf("/api/v1/session/%s/conversations/%s/media/%s/content",
			jsutil.EncodeURIComponent(row.SessionID), row.ConversationID, row.ID),
	}
}

// MessageDTOOf maps a message. Bad content JSON is treated as an empty body, matching the UI.
func MessageDTOOf(row dbq.WaMessage, media *dbq.WaMessageMedium) MessageDTO {
	doc := messageContent(row.Content)
	out := MessageDTO{
		ID: row.ID, SessionID: row.SessionID, CreatedAt: isoTime(row.CreatedAt), UpdatedAt: isoTime(row.UpdatedAt),
		Revision: row.Revision, ConversationID: row.ConversationID, MessageID: row.MessageID,
		ClientRequestID: row.ClientRequestID, FromMe: row.FromMe,
		Sender: SenderDTO{JID: row.SenderJid, Name: row.SenderName}, Type: row.Type,
		Status: dtoStatusName(row.Status), SentAt: isoTimePtr(row.SentAt), OrderAt: isoTime(row.OrderAt),
		EditedAt: isoTimePtr(row.EditedAt), DeletedAt: isoTimePtr(row.DeletedAt),
		Contacts: []normalize.SharedContact{}, Mentions: []string{}, Reactions: []normalize.Reaction{},
	}
	if row.DeletedAt != nil {
		return out
	}
	out.Text = row.Text
	out.HasLink = row.HasLink
	out.LinkPreview = readablePreview(doc.LinkPreview)
	out.Interactive = readableInteractive(doc.Interactive)
	out.Poll = fillPoll(doc.Poll)
	out.Album = doc.Album
	out.GroupInvite = readableInvite(doc.GroupInvite)
	out.System = readableSystem(doc.System)
	out.Unavailable = doc.Unavailable
	out.Selection = doc.Selection
	if media != nil {
		mapped := MediaDTOOf(*media)
		out.Media = &mapped
	}
	out.ReplyTo = replyDTO(doc.ReplyTo)
	out.Location = locationDTO(doc.Location)
	if row.Type == "contact" {
		out.Contacts = orContacts(doc.Contacts)
	}
	out.Mentions = orStrings(doc.Mentions)
	out.Ad = doc.Ad
	out.Reactions = orReactions(doc.Reactions)
	return out
}

// ConversationDTOOf maps a private chat or a group. groupName is empty for a private chat and for a group
// WhatsApp has not named yet. last is nil when the caller does not want the preview.
func ConversationDTOOf(row dbq.WaConversation, contact *dbq.WaContact, groupName string, labelIDs []string, last *MessageDTO) ConversationDTO {
	out := ConversationDTO{
		LabelIDs: orStrings(labelIDs), ID: row.ID, SessionID: row.SessionID,
		CreatedAt: isoTime(row.CreatedAt), UpdatedAt: isoTime(row.UpdatedAt), Revision: row.Revision,
		JID: row.Jid, IsGroup: row.IsGroup, ContactID: row.ContactID, DisplayName: row.Jid, LastMessage: last,
		LastActivityAt: isoTimePtr(row.LastActivityAt), UnreadCount: row.UnreadCount,
		LastReadMessageRecordID: row.LastReadMessageID,
	}
	if groupName != "" {
		out.DisplayName = groupName
	}
	if contact == nil {
		return out
	}
	mapped := ContactDTOOf(*contact)
	out.Contact = &mapped
	out.DisplayName = mapped.DisplayName
	out.AvatarURL = mapped.AvatarURL
	return out
}

// LibraryEntryOf pairs a message with the chat header.
func LibraryEntryOf(message MessageDTO, conversation LibraryConversationDTO) LibraryEntryDTO {
	return LibraryEntryDTO{Message: message, Conversation: conversation}
}

func contactDisplay(row dbq.WaContact) string {
	for _, part := range []*string{row.LocalName, row.Name, row.PushName, row.PhoneNumber} {
		if part != nil && *part != "" {
			return *part
		}
	}
	return row.Jid
}

func mediaThumbnail(row dbq.WaMessageMedium) *ThumbnailDTO {
	if row.ThumbnailBase64 == nil || *row.ThumbnailBase64 == "" || row.ThumbnailMimeType == nil || *row.ThumbnailMimeType != "image/jpeg" {
		return nil
	}
	return &ThumbnailDTO{MimeType: "image/jpeg", Base64: *row.ThumbnailBase64, Width: intPtr(row.ThumbnailWidth), Height: intPtr(row.ThumbnailHeight)}
}

func dtoStatusName(code *int32) *string {
	if code == nil || *code < 0 || int(*code) >= len(dtoStatus) {
		return nil
	}
	name := dtoStatus[*code]
	return &name
}

func messageContent(raw json.RawMessage) contentDoc {
	if len(raw) == 0 || !json.Valid(raw) {
		return contentDoc{}
	}
	var probe any
	if json.Unmarshal(raw, &probe) != nil {
		return contentDoc{}
	}
	if _, ok := probe.(map[string]any); !ok {
		return contentDoc{}
	}
	var doc contentDoc
	if json.Unmarshal(raw, &doc) != nil {
		return contentDoc{}
	}
	return doc
}

func replyDTO(reply *replyDoc) *ReplyDTO {
	if reply == nil {
		return nil
	}
	contacts := []normalize.SharedContact{}
	if reply.Type == "contact" {
		contacts = orContacts(reply.Contacts)
	}
	var media *ReplyMediaDTO
	if reply.Media != nil {
		media = &ReplyMediaDTO{MimeType: reply.Media.MimeType, FileName: reply.Media.FileName, Thumbnail: thumbnailDTO(reply.Media.Thumbnail)}
	}
	kind := reply.Type
	if kind == "" || kind == "reaction" {
		kind = "unknown"
	}
	return &ReplyDTO{
		MessageID: reply.ID, SenderJID: reply.SenderID, FromMe: reply.FromMe, Type: kind,
		Text: reply.Text, Contacts: contacts, Media: media,
	}
}

func locationDTO(loc *locationDoc) *LocationDTO {
	if loc == nil {
		return nil
	}
	return &LocationDTO{
		Latitude: readableDegrees(loc.Latitude, 90), Longitude: readableDegrees(loc.Longitude, 180), Name: loc.Name, Address: loc.Address,
		URL: loc.URL, Thumbnail: thumbnailDTO(loc.Thumbnail), Ended: loc.Ended,
	}
}

func thumbnailDTO(thumb *normalize.Thumbnail) *ThumbnailDTO {
	thumb = readableThumbnail(thumb)
	if thumb == nil {
		return nil
	}
	width, height := thumb.Width, thumb.Height
	return &ThumbnailDTO{MimeType: thumb.MimeType, Base64: thumb.Base64, Width: &width, Height: &height}
}

func fillPoll(poll *normalize.Poll) *normalize.Poll {
	if poll == nil {
		return nil
	}
	if poll.Options == nil {
		poll.Options = []normalize.PollOption{}
	}
	if poll.Votes == nil {
		poll.Votes = []normalize.PollVote{}
	}
	for i := range poll.Votes {
		poll.Votes[i].Timestamp = readableTime(poll.Votes[i].Timestamp)
		if poll.Votes[i].SelectedOptions == nil {
			poll.Votes[i].SelectedOptions = []string{}
		}
	}
	return poll
}

func orContacts(in []normalize.SharedContact) []normalize.SharedContact {
	if in == nil {
		return []normalize.SharedContact{}
	}
	for i := range in {
		if in[i].Parsed == nil {
			continue
		}
		if in[i].Parsed.Phones == nil {
			in[i].Parsed.Phones = []normalize.VCardPhone{}
		}
		for j := range in[i].Parsed.Phones {
			if in[i].Parsed.Phones[j].Types == nil {
				in[i].Parsed.Phones[j].Types = []string{}
			}
		}
		if in[i].Parsed.Emails == nil {
			in[i].Parsed.Emails = []string{}
		}
	}
	return in
}

func orStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func orReactions(in []normalize.Reaction) []normalize.Reaction {
	if in == nil {
		return []normalize.Reaction{}
	}
	for i := range in {
		in[i].Timestamp = readableTime(in[i].Timestamp)
	}
	return in
}

func intPtr(v *int32) *int {
	if v == nil {
		return nil
	}
	n := int(*v)
	return &n
}

// lastTime is the last one that the web app can read.
var lastTime = time.Date(9999, 12, 31, 23, 59, 59, 999e6, time.UTC)

func isoTime(t time.Time) string {
	if t.After(lastTime) {
		t = lastTime
	}
	return t.UTC().Format(dtoTime)
}

func isoTimePtr(t *time.Time) *string {
	if t == nil || t.After(lastTime) {
		return nil
	}
	s := isoTime(*t)
	return &s
}
