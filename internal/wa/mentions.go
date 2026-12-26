package wa

import "go.mau.fi/whatsmeow/proto/waE2E"

// MentionContext marks jids as mentioned. Without any it is nil, so the message stays without context info.
func MentionContext(jids []string) *waE2E.ContextInfo {
	if len(jids) == 0 {
		return nil
	}
	return &waE2E.ContextInfo{MentionedJID: jids}
}
