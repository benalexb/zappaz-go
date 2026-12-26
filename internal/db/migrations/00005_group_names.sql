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

-- +goose Down
DROP INDEX IF EXISTS wa_conversations_list_idx;
CREATE INDEX wa_conversations_list_idx ON wa_conversations (session_id, is_group, last_activity_at DESC NULLS LAST, id DESC);
DROP TABLE IF EXISTS wa_groups;
