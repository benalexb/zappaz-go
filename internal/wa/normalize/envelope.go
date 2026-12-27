package normalize

import (
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// Envelope is the one message shape shared by the normalizer, the chat store
// and raw_content. Alt JIDs live here because the proto key has no such fields.
type Envelope struct {
	Info           *waWeb.WebMessageInfo
	RemoteJIDAlt   string
	ParticipantAlt string
	AddressingMode string
	// ByGroupAdmin is set on a live message whose sender is an admin of the group. It is not stored.
	ByGroupAdmin bool
	// OldNumber is set on a sent message when WhatsApp knows the recipient by another form of the number that the
	// caller gave. It is the JID with the number of the caller, whose chat then takes the new one. It is not stored.
	OldNumber string
}

// Key returns the Baileys key. Proto fields come from Info.Key; alt fields
// come from the envelope. History names the author of a group message only
// beside the key.
func (e *Envelope) Key() Key {
	if e == nil {
		return Key{}
	}
	out := Key{
		RemoteJIDAlt:   e.RemoteJIDAlt,
		ParticipantAlt: e.ParticipantAlt,
		AddressingMode: e.AddressingMode,
	}
	if e.Info == nil || e.Info.Key == nil {
		return out
	}
	k := e.Info.Key
	out.RemoteJID = deref(k.RemoteJID)
	out.ID = deref(k.ID)
	// A message that the phone sends again can name the device of its author.
	out.Participant = jidutil.NormalizedUser(deref(k.Participant))
	out.FromMe = k.GetFromMe()
	if out.Participant == "" && !out.FromMe && jidutil.IsGroup(out.RemoteJID) {
		out.Participant = jidutil.NormalizedUser(e.Info.GetParticipant())
	}
	return out
}

// FromLive builds an envelope from a live event. A history redelivery
// (SourceWebMsg) is kept as-is. Otherwise only DeviceSentMessage is unwrapped.
func FromLive(evt *events.Message) *Envelope {
	if evt == nil {
		return nil
	}
	remoteAlt, participantAlt := liveAlts(evt.Info)
	if evt.SourceWebMsg != nil {
		return &Envelope{
			Info:           evt.SourceWebMsg,
			RemoteJIDAlt:   remoteAlt,
			ParticipantAlt: participantAlt,
			AddressingMode: string(evt.Info.AddressingMode),
		}
	}
	msg := unwrapDeviceSent(evt.RawMessage)
	chat := evt.Info.Chat.ToNonAD().String()
	info := &waWeb.WebMessageInfo{
		Key: &waCommon.MessageKey{
			RemoteJID: proto.String(chat),
			FromMe:    proto.Bool(evt.Info.IsFromMe),
			ID:        proto.String(evt.Info.ID),
		},
		Message: msg,
	}
	if unix := evt.Info.Timestamp.Unix(); unix >= 0 {
		ts := uint64(unix)
		info.MessageTimestamp = &ts
	}
	if evt.Info.IsGroup && !evt.Info.Sender.IsEmpty() {
		// Without the device: one person can write from several.
		info.Key.Participant = proto.String(evt.Info.Sender.ToNonAD().String())
	}
	if evt.Info.PushName != "" {
		info.PushName = proto.String(evt.Info.PushName)
	}
	return &Envelope{
		Info:           info,
		RemoteJIDAlt:   remoteAlt,
		ParticipantAlt: participantAlt,
		AddressingMode: string(evt.Info.AddressingMode),
	}
}

// FromHistory uses the history proto as-is and fills RemoteJIDAlt from the
// conversation: the phone JID when the chat is a LID, the LID when it is a phone.
func FromHistory(msg *waWeb.WebMessageInfo, conv *waHistorySync.Conversation) *Envelope {
	env := &Envelope{Info: msg}
	if msg == nil || msg.Key == nil || conv == nil {
		return env
	}
	chat := deref(msg.Key.RemoteJID)
	parsed, err := types.ParseJID(chat)
	if err != nil {
		return env
	}
	switch parsed.Server {
	case types.HiddenUserServer, types.HostedLIDServer:
		env.RemoteJIDAlt = conv.GetPnJID()
	case types.DefaultUserServer, types.LegacyUserServer:
		env.RemoteJIDAlt = conv.GetLidJID()
	}
	return env
}

func liveAlts(info types.MessageInfo) (remoteAlt, participantAlt string) {
	if info.IsGroup {
		if !info.SenderAlt.IsEmpty() {
			participantAlt = info.SenderAlt.ToNonAD().String()
		}
		return "", participantAlt
	}
	alt := info.SenderAlt
	if info.IsFromMe {
		alt = info.RecipientAlt
	}
	if !alt.IsEmpty() {
		remoteAlt = alt.ToNonAD().String()
	}
	return remoteAlt, ""
}

func unwrapDeviceSent(raw *waE2E.Message) *waE2E.Message {
	if inner := raw.GetDeviceSentMessage().GetMessage(); inner != nil {
		return inner
	}
	return raw
}

type rawDoc struct {
	V     int     `json:"v,omitempty"`
	Key   *rawKey `json:"key,omitempty"`
	Proto string  `json:"proto,omitempty"`
}

type rawKey struct {
	RemoteJID      string `json:"remoteJid,omitempty"`
	RemoteJIDAlt   string `json:"remoteJidAlt,omitempty"`
	FromMe         *bool  `json:"fromMe,omitempty"`
	ID             string `json:"id,omitempty"`
	Participant    string `json:"participant,omitempty"`
	ParticipantAlt string `json:"participantAlt,omitempty"`
	AddressingMode string `json:"addressingMode,omitempty"`
}

// EncodeRaw writes versioned raw_content. A nil envelope is the cleared-chat
// document {}. Proto is omitted when there is no message (a tombstone).
func EncodeRaw(env *Envelope) (json.RawMessage, error) {
	if env == nil {
		return json.RawMessage("{}"), nil
	}
	doc := rawDoc{V: 1}
	key := env.Key()
	if key.present() {
		fromMe := key.FromMe
		doc.Key = &rawKey{
			RemoteJID:      key.RemoteJID,
			RemoteJIDAlt:   key.RemoteJIDAlt,
			FromMe:         &fromMe,
			ID:             key.ID,
			Participant:    key.Participant,
			ParticipantAlt: key.ParticipantAlt,
			AddressingMode: key.AddressingMode,
		}
	}
	if env.Info != nil && env.Info.Message != nil {
		blob, err := proto.Marshal(env.Info)
		if err != nil {
			return nil, fmt.Errorf("marshal message envelope: %w", err)
		}
		doc.Proto = base64.StdEncoding.EncodeToString(blob)
	}
	if doc.Key == nil && doc.Proto == "" {
		return json.RawMessage("{}"), nil
	}
	out, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("encode message envelope: %w", err)
	}
	return out, nil
}

// DecodeRaw reads raw_content. A missing proto yields an envelope whose
// message is nil.
func DecodeRaw(raw json.RawMessage) (*Envelope, error) {
	if len(raw) == 0 || string(raw) == "{}" {
		return &Envelope{}, nil
	}
	var doc rawDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("decode message envelope: %w", err)
	}
	env := &Envelope{}
	if doc.Key != nil {
		env.RemoteJIDAlt = doc.Key.RemoteJIDAlt
		env.ParticipantAlt = doc.Key.ParticipantAlt
		env.AddressingMode = doc.Key.AddressingMode
	}
	if doc.Proto == "" {
		env.Info = &waWeb.WebMessageInfo{}
		applyKey(env, doc.Key)
		return env, nil
	}
	blob, err := base64.StdEncoding.DecodeString(doc.Proto)
	if err != nil {
		return nil, fmt.Errorf("decode message envelope proto: %w", err)
	}
	info := &waWeb.WebMessageInfo{}
	if err := proto.Unmarshal(blob, info); err != nil {
		return nil, fmt.Errorf("decode message envelope proto: %w", err)
	}
	env.Info = info
	applyKey(env, doc.Key)
	return env, nil
}

func applyKey(env *Envelope, key *rawKey) {
	if key == nil || env.Info == nil {
		return
	}
	if env.Info.Key == nil {
		env.Info.Key = &waCommon.MessageKey{}
	}
	env.Info.Key.RemoteJID = strPtr(key.RemoteJID)
	env.Info.Key.ID = strPtr(key.ID)
	env.Info.Key.Participant = strPtr(key.Participant)
	fromMe := false
	if key.FromMe != nil {
		fromMe = *key.FromMe
	}
	env.Info.Key.FromMe = proto.Bool(fromMe)
}

func (k Key) present() bool {
	return k.FromMe || k.RemoteJID != "" || k.RemoteJIDAlt != "" || k.ID != "" || k.Participant != "" || k.ParticipantAlt != "" || k.AddressingMode != ""
}

func deref(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

func strPtr(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}
