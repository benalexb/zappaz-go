package chat

import (
	"strings"
	"time"

	"github.com/benalexb/zappaz-go/internal/db"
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
		db.ListedChat,
		"EXISTS (SELECT 1 FROM wa_messages m WHERE m.session_id = c.session_id AND m.conversation_id = c.id)",
	}
	if query.LabelID != "" {
		where = append(where, "EXISTS (SELECT 1 FROM wa_conversation_label_links l WHERE l.session_id = c.session_id AND l.conversation_id = c.id AND l.label_id = "+args.add(query.LabelID)+")")
	}
	if query.Q != "" {
		pat := args.add(likeContains(query.Q))
		where = append(where, "(c.jid ILIKE "+pat+" ESCAPE '\\' OR EXISTS ("+
			"SELECT 1 FROM wa_groups g WHERE g.session_id = c.session_id AND g.jid = c.jid AND g.name ILIKE "+pat+" ESCAPE '\\') OR EXISTS ("+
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

const conversationColumns = `id, session_id, contact_id, jid, is_group, last_message_id, last_activity_at, unread_count, last_read_message_id, last_read_order_at, revision, created_at, updated_at`

const messageColumns = `id, session_id, conversation_id, message_id, from_me, sender_jid, sender_name, type, text, has_link, sent_at, order_at, revision, edited_at, deleted_at, client_request_id, status, content, raw_content, created_at, updated_at`

func messageListSQL(sessionID, conversationID string, limit int, cursorID string, cursorAt *time.Time, forward bool) (string, []any) {
	args := &sqlArgs{}
	where := []string{
		"m.session_id = " + args.add(sessionID),
		"m.conversation_id = " + args.add(conversationID),
	}
	op := "<"
	dir := "DESC"
	if forward {
		op = ">"
		dir = "ASC"
	}
	if cursorID != "" && cursorAt != nil {
		at := args.add(*cursorAt)
		id := args.add(cursorID)
		where = append(where, "(m.order_at "+op+" "+at+" OR (m.order_at = "+at+" AND m.id "+op+" "+id+"))")
	}
	sql := `SELECT ` + messageColumns + ` FROM wa_messages m WHERE ` + strings.Join(where, " AND ") +
		` ORDER BY m.order_at ` + dir + `, m.id ` + dir + ` LIMIT ` + args.add(limit)
	return sql, args.values
}

const mediumColumns = `id, session_id, conversation_id, message_id, kind, mime_type, file_name, size, duration, width, height, voice, thumbnail_base64, thumbnail_mime_type, thumbnail_width, thumbnail_height, storage_status, revision, created_at, updated_at`

// mediaFilterSQL is the media page filter. gallery is newest first. Every other kind is oldest first.
func mediaFilterSQL(sessionID, conversationID, kind, cursorID string, cursorAt *time.Time) (string, []any, string) {
	args := &sqlArgs{}
	where := []string{
		"m.session_id = " + args.add(sessionID),
		"m.conversation_id = " + args.add(conversationID),
		"m.deleted_at IS NULL",
		db.ListedChat,
	}
	switch kind {
	case "gallery":
		where = append(where, "md.kind IN ('image', 'video', 'audio', 'document')")
	case "":
	default:
		where = append(where, "md.kind = "+args.add(kind))
	}
	dir := "ASC"
	op := ">"
	if kind == "gallery" {
		dir = "DESC"
		op = "<"
	}
	if cursorID != "" && cursorAt != nil {
		at := args.add(*cursorAt)
		id := args.add(cursorID)
		where = append(where, "(m.order_at "+op+" "+at+" OR (m.order_at = "+at+" AND m.id "+op+" "+id+"))")
	}
	return strings.Join(where, " AND "), args.values, dir
}
