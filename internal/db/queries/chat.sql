-- name: InsertConversation :exec
INSERT INTO wa_conversations (id, session_id, jid, is_group, created_at, updated_at)
VALUES (
  sqlc.arg(id), sqlc.arg(session_id), sqlc.arg(jid), sqlc.arg(is_group), sqlc.arg(now), sqlc.arg(now)
);

-- name: InsertMessage :exec
INSERT INTO wa_messages (
  id, session_id, conversation_id, message_id, from_me, type, raw_content, created_at, updated_at
) VALUES (
  sqlc.arg(id), sqlc.arg(session_id), sqlc.arg(conversation_id), sqlc.arg(message_id),
  sqlc.arg(from_me), sqlc.arg(type), sqlc.arg(raw_content), sqlc.arg(now), sqlc.arg(now)
);
