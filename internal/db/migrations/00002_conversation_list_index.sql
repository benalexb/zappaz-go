-- +goose Up
DROP INDEX IF EXISTS wa_conversations_list_idx;
CREATE INDEX wa_conversations_list_idx ON wa_conversations (session_id, is_group, last_activity_at DESC NULLS LAST, id DESC);

-- +goose Down
DROP INDEX IF EXISTS wa_conversations_list_idx;
CREATE INDEX wa_conversations_list_idx ON wa_conversations (session_id, is_group, last_activity_at, id);
