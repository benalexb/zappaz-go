-- +goose Up
-- The name of each group WhatsApp has named to the session. It is not a column of wa_conversations, because a name
-- can arrive before the first message of the group, and it has to outlive a conversation that is deleted here.
CREATE TABLE wa_groups (
  session_id text NOT NULL REFERENCES wa_sessions (id) ON DELETE CASCADE,
  jid        text NOT NULL,
  name       text NOT NULL,
  updated_at timestamptz(3) NOT NULL DEFAULT now(),
  PRIMARY KEY (session_id, jid)
);

-- The conversation list now mixes private chats and groups, so is_group can no longer lead its order.
DROP INDEX IF EXISTS wa_conversations_list_idx;
CREATE INDEX wa_conversations_list_idx ON wa_conversations (session_id, last_activity_at DESC NULLS LAST, id DESC);

-- The web app did not show groups, so nobody could mark them as read. Without a marker, the first cleanup of old
-- messages would count all the others as unread.
UPDATE wa_conversations c SET last_read_message_id = m.id, last_read_order_at = m.order_at, unread_count = 0
FROM wa_messages m
WHERE c.is_group AND c.last_read_order_at IS NULL AND m.session_id = c.session_id AND m.id = c.last_message_id;

-- +goose Down
DROP INDEX IF EXISTS wa_conversations_list_idx;
CREATE INDEX wa_conversations_list_idx ON wa_conversations (session_id, is_group, last_activity_at DESC NULLS LAST, id DESC);
DROP TABLE IF EXISTS wa_groups;
