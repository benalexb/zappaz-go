package webhooks

import "encoding/json"

// EventNames is the webhook event list in TypeScript schema order.
// The last three are accepted in configuration and never emitted.
var EventNames = []string{
	"call",
	"blocklist.set",
	"blocklist.update",
	"chats.delete",
	"chats.phoneNumberShare",
	"chats.update",
	"chats.upsert",
	"connection.update",
	"contacts.update",
	"contacts.upsert",
	"group-participants.update",
	"group.join-request",
	"groups.update",
	"groups.upsert",
	"labels.association",
	"labels.edit",
	"message-receipt.update",
	"messages.delete",
	"messages.media-update",
	"messages.reaction",
	"messages.send",
	"messages.update",
	"messaging-history.set",
	"presence.update",
	"inbound-message.upsert",
	"outbound-message.upsert",
}

// KnownEvent reports whether name is one of the 26 configured events.
func KnownEvent(name string) bool {
	for _, event := range EventNames {
		if event == name {
			return true
		}
	}
	return false
}

// NormalizeEvents keeps the 26 known keys. Unknown keys are dropped.
// A missing key is false. A value that is not a JSON boolean is an error.
func NormalizeEvents(raw json.RawMessage) (map[string]bool, error) {
	out := make(map[string]bool, len(EventNames))
	for _, name := range EventNames {
		out[name] = false
	}
	if len(raw) == 0 || string(raw) == "null" {
		return out, nil
	}
	var incoming map[string]json.RawMessage
	if err := json.Unmarshal(raw, &incoming); err != nil {
		return nil, err
	}
	for key, value := range incoming {
		if !KnownEvent(key) {
			continue
		}
		if string(value) != "true" && string(value) != "false" {
			return nil, errEventBool
		}
		out[key] = string(value) == "true"
	}
	return out, nil
}

// EncodeEvents writes every known event in schema order.
func EncodeEvents(events map[string]bool) json.RawMessage {
	buf := []byte{'{'}
	for i, name := range EventNames {
		if i > 0 {
			buf = append(buf, ',')
		}
		key, _ := json.Marshal(name)
		buf = append(buf, key...)
		buf = append(buf, ':')
		if events[name] {
			buf = append(buf, "true"...)
		} else {
			buf = append(buf, "false"...)
		}
	}
	buf = append(buf, '}')
	return buf
}
