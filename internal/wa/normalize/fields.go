package normalize

import (
	"math"
	"regexp"

	"github.com/benalexb/zappaz-go/internal/jsutil"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

var inviteCode = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// ContentFields classifies one unwrapped message. An interactive container is
// described and then the header is classified again.
func ContentFields(sessionID, messageID string, m *waE2E.Message) Content {
	if m == nil {
		m = &waE2E.Message{}
	}
	if interactive, text := NormalizeInteractive(m); interactive != nil {
		inner := ContentFields(sessionID, messageID, InteractiveContent(m))
		inner.Interactive = interactive
		if text != nil {
			inner.Text = text
		}
		return inner
	}
	out := Content{Type: "unknown"}
	switch {
	case m.ButtonsResponseMessage != nil || m.ListResponseMessage != nil:
		out.Type = "text"
		out.Text = proto.String(selectionText(m))
		out.Selection = selectionOf(m)
	case NormalizePoll(m) != nil:
		poll := NormalizePoll(m)
		out.Type = "poll"
		out.Text = proto.String(poll.Name)
		out.Poll = poll
	case m.AlbumMessage != nil:
		out.Type = "album"
		out.Text = proto.String("Media album")
		out.Album = &Album{}
		if m.AlbumMessage.ExpectedImageCount != nil {
			out.Album.ExpectedImageCount = *m.AlbumMessage.ExpectedImageCount
		}
		if m.AlbumMessage.ExpectedVideoCount != nil {
			out.Album.ExpectedVideoCount = *m.AlbumMessage.ExpectedVideoCount
		}
	case m.GroupInviteMessage != nil:
		out.Type = "group_invite"
		out.Text = m.GroupInviteMessage.Caption
		out.GroupInvite = inviteOf(m.GroupInviteMessage)
	case linkedDevice(m):
		out.Type = "unavailable"
		out.Unavailable = &Unavailable{Reason: "linked_device"}
		out.Text = proto.String("Message unavailable on this linked device")
	case m.TemplateButtonReplyMessage != nil:
		reply := m.TemplateButtonReplyMessage
		out.Type = "text"
		out.Text = proto.String(deref(reply.SelectedDisplayText))
		out.TemplateReply = &TemplateReply{SelectedID: reply.SelectedID}
		if reply.SelectedIndex != nil && *reply.SelectedIndex <= 1<<31-1 {
			index := int32(*reply.SelectedIndex)
			out.TemplateReply.SelectedIndex = &index
		}
	case m.Conversation != nil || m.ExtendedTextMessage != nil:
		out.Type = "text"
		out.Text = proto.String(conversationText(m))
	case m.ImageMessage != nil:
		out = mediaContent("image", sessionID, messageID, m.ImageMessage.Mimetype, m.ImageMessage.FileLength, nil, nil, nil, m.ImageMessage.Caption)
	case m.VideoMessage != nil:
		out = mediaContent("video", sessionID, messageID, m.VideoMessage.Mimetype, m.VideoMessage.FileLength, nil, m.VideoMessage.Seconds, nil, m.VideoMessage.Caption)
	case m.AudioMessage != nil:
		voice := false
		if m.AudioMessage.PTT != nil {
			voice = *m.AudioMessage.PTT
		}
		out = mediaContent("audio", sessionID, messageID, m.AudioMessage.Mimetype, m.AudioMessage.FileLength, nil, m.AudioMessage.Seconds, &voice, nil)
	case m.DocumentMessage != nil:
		out = mediaContent("document", sessionID, messageID, m.DocumentMessage.Mimetype, m.DocumentMessage.FileLength, m.DocumentMessage.FileName, nil, nil, m.DocumentMessage.Caption)
	case m.StickerMessage != nil:
		out = mediaContent("sticker", sessionID, messageID, m.StickerMessage.Mimetype, m.StickerMessage.FileLength, nil, nil, nil, nil)
	case m.LocationMessage != nil || m.LiveLocationMessage != nil:
		out.Type = "location"
		out.Location = locationOf(m)
	case m.ContactMessage != nil || m.ContactsArrayMessage != nil:
		out.Type = "contact"
		out.Contacts = contactsOf(m)
	case m.ReactionMessage != nil:
		out.Type = "reaction"
		out.Reaction = &ReactionContent{Emoji: deref(m.ReactionMessage.Text)}
		if m.ReactionMessage.Key != nil {
			out.Reaction.MessageID = m.ReactionMessage.Key.ID
		}
	}
	return out
}

func selectionText(m *waE2E.Message) string {
	if button := m.ButtonsResponseMessage; button != nil {
		if _, ok := button.Response.(*waE2E.ButtonsResponseMessage_SelectedDisplayText); ok {
			return button.GetSelectedDisplayText()
		}
	}
	if m.ListResponseMessage != nil && m.ListResponseMessage.Title != nil {
		return *m.ListResponseMessage.Title
	}
	return ""
}

func selectionOf(m *waE2E.Message) *Selection {
	selection := &Selection{Kind: "list"}
	if m.ButtonsResponseMessage != nil {
		selection.Kind = "button"
		selection.ID = m.ButtonsResponseMessage.SelectedButtonID
		return selection
	}
	if m.ListResponseMessage != nil && m.ListResponseMessage.SingleSelectReply != nil {
		selection.ID = m.ListResponseMessage.SingleSelectReply.SelectedRowID
	}
	return selection
}

func conversationText(m *waE2E.Message) string {
	if m.Conversation != nil {
		return *m.Conversation
	}
	if m.ExtendedTextMessage != nil {
		return deref(m.ExtendedTextMessage.Text)
	}
	return ""
}

func mediaContent(kind, sessionID, messageID string, mime *string, size *uint64, fileName *string, seconds *uint32, voice *bool, caption *string) Content {
	out := Content{Type: kind, Media: &Media{}}
	if mime != nil && *mime != "" {
		out.Media.MimeType = mime
	}
	if size != nil {
		out.Media.Size = size
	}
	if fileName != nil {
		out.Media.FileName = fileName
	}
	if seconds != nil {
		out.Media.Duration = seconds
	}
	if voice != nil {
		out.Media.Voice = voice
	}
	if caption != nil {
		out.Text = caption
	}
	if messageID != "" {
		path := "/api/v1/session/" + jsutil.EncodeURIComponent(sessionID) + "/message/" + jsutil.EncodeURIComponent(messageID) + "/media/base64"
		out.Media.DownloadPath = &path
	}
	return out
}

func locationOf(m *waE2E.Message) *Location {
	if m.LocationMessage != nil {
		return pinLocation(m.LocationMessage.DegreesLatitude, m.LocationMessage.DegreesLongitude, m.LocationMessage.Name, m.LocationMessage.Address, m.LocationMessage.URL)
	}
	live := m.LiveLocationMessage
	return pinLocation(live.DegreesLatitude, live.DegreesLongitude, nil, nil, nil)
}

func pinLocation(latitude, longitude *float64, name, address, rawURL *string) *Location {
	out := &Location{Latitude: finite(latitude), Longitude: finite(longitude)}
	if name != nil && *name != "" {
		out.Name = name
	}
	if address != nil && *address != "" {
		out.Address = address
	}
	if rawURL != nil && *rawURL != "" {
		out.URL = rawURL
	}
	return out
}

// finite leaves out a number that JSON does not have. One of them would refuse the whole message.
func finite(value *float64) *float64 {
	if value == nil || math.IsNaN(*value) || math.IsInf(*value, 0) {
		return nil
	}
	return value
}

func contactsOf(m *waE2E.Message) []SharedContact {
	if m.ContactMessage != nil {
		return []SharedContact{NormalizeVCardContact(m.ContactMessage.DisplayName, m.ContactMessage.Vcard)}
	}
	contacts := make([]SharedContact, 0, len(m.ContactsArrayMessage.GetContacts()))
	for _, contact := range m.ContactsArrayMessage.GetContacts() {
		if contact == nil {
			contacts = append(contacts, NormalizeVCardContact(nil, nil))
			continue
		}
		contacts = append(contacts, NormalizeVCardContact(contact.DisplayName, contact.Vcard))
	}
	return contacts
}

func inviteOf(invite *waE2E.GroupInviteMessage) *GroupInvite {
	out := &GroupInvite{GroupJID: invite.GroupJID, Name: invite.GroupName}
	if invite.InviteExpiration != nil {
		out.ExpiresAt = formatUnixInt(*invite.InviteExpiration)
	}
	if invite.InviteCode != nil && inviteCode.MatchString(*invite.InviteCode) {
		link := "https://chat.whatsapp.com/" + *invite.InviteCode
		out.URL = &link
	}
	return out
}

func linkedDevice(m *waE2E.Message) bool {
	placeholder := m.PlaceholderMessage
	return placeholder != nil && placeholder.Type != nil && *placeholder.Type == waE2E.PlaceholderMessage_MASK_LINKED_DEVICES
}
