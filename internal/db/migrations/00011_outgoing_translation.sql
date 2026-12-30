-- +goose Up
ALTER TABLE ai_conversation_settings
  ADD COLUMN translate_outgoing boolean NOT NULL DEFAULT false,
  ADD COLUMN writing_language   text;             -- NULL: not chosen yet

-- What a user typed, for a message that was sent as a translation of it.
CREATE TABLE ai_originals (
  message_id      text NOT NULL REFERENCES wa_messages (id) ON DELETE CASCADE,
  user_id         text NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  conversation_id text NOT NULL REFERENCES wa_conversations (id) ON DELETE CASCADE, -- of the message
  text            text NOT NULL,
  created_at      timestamptz(3) NOT NULL DEFAULT now(),
  PRIMARY KEY (message_id, user_id)
);
CREATE INDEX ai_originals_user_id_idx ON ai_originals (user_id, conversation_id);
CREATE INDEX ai_originals_conversation_id_idx ON ai_originals (conversation_id);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION delete_old_ai_translations() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  DELETE FROM ai_translations WHERE message_id = NEW.id;
  DELETE FROM ai_originals WHERE message_id = NEW.id;
  RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION delete_old_ai_translations() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  DELETE FROM ai_translations WHERE message_id = NEW.id;
  RETURN NULL;
END;
$$;
-- +goose StatementEnd
DROP TABLE IF EXISTS ai_originals;
ALTER TABLE ai_conversation_settings DROP COLUMN IF EXISTS writing_language, DROP COLUMN IF EXISTS translate_outgoing;
