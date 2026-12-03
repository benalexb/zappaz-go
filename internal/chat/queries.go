package chat

import (
	"strings"
	"time"
)

// likeContains escapes a user search for LIKE / ILIKE. An empty query is not
// a filter: it would match every conversation jid.
func likeContains(q string) string {
	var b strings.Builder
	b.Grow(len(q) + 2)
	b.WriteByte('%')
	for i := 0; i < len(q); i++ {
		switch q[i] {
		case '\\', '%', '_':
			b.WriteByte('\\')
		}
		b.WriteByte(q[i])
	}
	b.WriteByte('%')
	return b.String()
}

func conversationListSQL(sessionID string, query ConversationQuery, cursorID string, cursorAt *time.Time) (string, []any) {
	args := &sqlArgs{}
	where := []string{
		"c.session_id = " + args.add(sessionID),
		"c.is_group = false",
		"EXISTS (SELECT 1 FROM wa_messages m WHERE m.session_id = c.session_id AND m.conversation_id = c.id)",
	}
	if query.LabelID != "" {
		where = append(where, "EXISTS (SELECT 1 FROM wa_conversation_label_links l WHERE l.session_id = c.session_id AND l.conversation_id = c.id AND l.label_id = "+args.add(query.LabelID)+")")
	}
	if query.Q != "" {
		pat := args.add(likeContains(query.Q))
		where = append(where, "(c.jid ILIKE "+pat+" ESCAPE '\\' OR EXISTS ("+
			"SELECT 1 FROM wa_contacts ct WHERE ct.session_id = c.session_id AND ct.id = c.contact_id AND ("+
			"ct.local_name ILIKE "+pat+" ESCAPE '\\' OR ct.name ILIKE "+pat+" ESCAPE '\\' OR ct.push_name ILIKE "+pat+" ESCAPE '\\' OR "+
			"ct.phone_number LIKE "+pat+" ESCAPE '\\' OR ct.lid LIKE "+pat+" ESCAPE '\\')))")
	}
	switch {
	case cursorID != "" && cursorAt != nil:
		at := args.add(*cursorAt)
		id := args.add(cursorID)
		where = append(where, "(c.last_activity_at < "+at+" OR (c.last_activity_at = "+at+" AND c.id < "+id+") OR c.last_activity_at IS NULL)")
	case cursorID != "":
		where = append(where, "c.last_activity_at IS NULL AND c.id < "+args.add(cursorID))
	}
	sql := `SELECT c.id, c.session_id, c.contact_id, c.jid, c.is_group, c.last_message_id, c.last_activity_at,
		c.unread_count, c.last_read_message_id, c.last_read_order_at, c.revision, c.created_at, c.updated_at
		FROM wa_conversations c WHERE ` + strings.Join(where, " AND ") +
		` ORDER BY c.last_activity_at DESC NULLS LAST, c.id DESC LIMIT ` + args.add(query.Limit+1)
	return sql, args.values
}
