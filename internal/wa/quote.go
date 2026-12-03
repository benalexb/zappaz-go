package wa

import (
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Quote attaches one unwrapped content field from env as msg's reply context.
// The bool is false when env has nothing to quote: msg is unchanged and the send continues.
// Message bodies are not logged.
func Quote(msg *waE2E.Message, env *normalize.Envelope, to, ownJID string) (*waE2E.Message, bool) {
	if msg == nil || env == nil || env.Info == nil || env.Info.Message == nil {
		return msg, false
	}
	quoted, ok := quotedContent(env.Info.Message)
	if !ok {
		return msg, false
	}
	key := env.Key()
	if !applyQuote(msg, quoted, quoteParticipant(env, ownJID), key.ID, key.RemoteJID, to) {
		return msg, false
	}
	return msg, true
}

func quoteParticipant(env *normalize.Envelope, ownJID string) string {
	raw := ownJID
	if !env.Key().FromMe {
		raw = firstNonEmpty(env.Info.GetParticipant(), env.Key().Participant, env.Key().RemoteJID)
	}
	return jidutil.NormalizedUser(raw)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func quotedContent(raw *waE2E.Message) (*waE2E.Message, bool) {
	content := normalize.NormalizeContent(raw)
	if content == nil {
		return nil, false
	}
	fd := lowestContentField(content.ProtoReflect())
	if fd == nil {
		return nil, false
	}
	out := &waE2E.Message{}
	val := content.ProtoReflect().Get(fd)
	dst := out.ProtoReflect()
	if fd.Message() == nil {
		dst.Set(fd, detachedValue(fd, val))
		return out, true
	}
	cloned := proto.Clone(val.Message().Interface())
	clearNamedField(cloned, "contextInfo")
	dst.Set(fd, protoreflect.ValueOfMessage(cloned.ProtoReflect()))
	return out, true
}

func applyQuote(msg *waE2E.Message, quoted *waE2E.Message, participant, stanzaID, remote, to string) bool {
	parent := msg.ProtoReflect()
	fd := lowestContentField(parent)
	if fd == nil || fd.Message() == nil || !parent.Has(fd) {
		return false
	}
	sub := parent.Mutable(fd).Message()
	ciFD := sub.Descriptor().Fields().ByName("contextInfo")
	if ciFD == nil || ciFD.Message() == nil {
		return false
	}
	var info *waE2E.ContextInfo
	attached := false
	if sub.Has(ciFD) {
		current, ok := sub.Get(ciFD).Message().Interface().(*waE2E.ContextInfo)
		if !ok {
			return false
		}
		info = current
		attached = true
	} else {
		info = &waE2E.ContextInfo{}
	}
	info.Participant = proto.String(participant)
	info.StanzaID = proto.String(stanzaID)
	info.QuotedMessage = quoted
	if remote != to {
		info.RemoteJID = proto.String(remote)
	}
	// Fill before Set. Set may store a copy, and a later write would miss it.
	if !attached {
		sub.Set(ciFD, protoreflect.ValueOfMessage(info.ProtoReflect()))
	}
	return true
}

// lowestContentField is the populated field Baileys would quote.
// messageContextInfo and senderKeyDistributionMessage are envelope metadata.
// Several real fields: the lowest field number, which is the stable proto order.
func lowestContentField(m protoreflect.Message) protoreflect.FieldDescriptor {
	if m == nil {
		return nil
	}
	var best protoreflect.FieldDescriptor
	m.Range(func(fd protoreflect.FieldDescriptor, _ protoreflect.Value) bool {
		if fd.Name() == "messageContextInfo" || fd.Name() == "senderKeyDistributionMessage" {
			return true
		}
		if best == nil || fd.Number() < best.Number() {
			best = fd
		}
		return true
	})
	return best
}

func clearNamedField(m proto.Message, name protoreflect.Name) {
	if m == nil {
		return
	}
	r := m.ProtoReflect()
	fd := r.Descriptor().Fields().ByName(name)
	if fd == nil {
		return
	}
	r.Clear(fd)
}

func detachedValue(fd protoreflect.FieldDescriptor, v protoreflect.Value) protoreflect.Value {
	if fd.Kind() == protoreflect.BytesKind && !fd.IsList() {
		return protoreflect.ValueOfBytes(append([]byte(nil), v.Bytes()...))
	}
	return v
}
