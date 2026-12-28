package normalize

import (
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// NormalizeContent unwraps the same wrappers Baileys unwraps, at most five
// times. The first present wrapper in the list wins for that pass.
func NormalizeContent(msg *waE2E.Message) *waE2E.Message {
	for range 5 {
		if msg == nil {
			return nil
		}
		next := unwrapOnce(msg)
		if next == msg {
			return msg
		}
		msg = next
	}
	return msg
}

func unwrapOnce(msg *waE2E.Message) *waE2E.Message {
	switch {
	case msg.EphemeralMessage != nil:
		return msg.EphemeralMessage.GetMessage()
	case msg.ViewOnceMessage != nil:
		return msg.ViewOnceMessage.GetMessage()
	case msg.DocumentWithCaptionMessage != nil:
		return msg.DocumentWithCaptionMessage.GetMessage()
	case msg.ViewOnceMessageV2 != nil:
		return msg.ViewOnceMessageV2.GetMessage()
	case msg.ViewOnceMessageV2Extension != nil:
		return msg.ViewOnceMessageV2Extension.GetMessage()
	case msg.EditedMessage != nil:
		return msg.EditedMessage.GetMessage()
	case msg.AssociatedChildMessage != nil:
		return msg.AssociatedChildMessage.GetMessage()
	case msg.GroupStatusMessage != nil:
		return msg.GroupStatusMessage.GetMessage()
	case msg.GroupStatusMessageV2 != nil:
		return msg.GroupStatusMessageV2.GetMessage()
	default:
		return msg
	}
}

// OnlySenderKey reports a message that brings the key of its sender for the group and no content. A group
// message can have one next to the content: the first of a device always does, and some apps send it each time. whatsmeow
// sends an event for each of the two, both with the ID of the message.
// A field that whatsmeow does not know can be content.
func OnlySenderKey(msg *waE2E.Message) bool {
	if msg.GetSenderKeyDistributionMessage() == nil && msg.GetFastRatchetKeySenderKeyDistributionMessage() == nil {
		return false
	}
	fields := msg.ProtoReflect()
	only := len(fields.GetUnknown()) == 0
	fields.Range(func(field protoreflect.FieldDescriptor, _ protoreflect.Value) bool {
		switch field.Name() {
		case "senderKeyDistributionMessage", "fastRatchetKeySenderKeyDistributionMessage", "messageContextInfo":
		default:
			only = false
		}
		return only
	})
	return only
}
