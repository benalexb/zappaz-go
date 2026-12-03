package normalize

import "go.mau.fi/whatsmeow/proto/waE2E"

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
