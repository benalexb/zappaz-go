-- +goose Up
-- What a user chose for the translation of one chat. Each user pays with their own key, so two users of a session can
-- choose differently.
CREATE TABLE ai_conversation_settings (
  conversation_id    text NOT NULL REFERENCES wa_conversations (id) ON DELETE CASCADE,
  user_id            text NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  translate_incoming boolean NOT NULL DEFAULT false,
  reading_language   text,                        -- NULL: the language of the interface
  created_at         timestamptz(3) NOT NULL DEFAULT now(),
  updated_at         timestamptz(3) NOT NULL DEFAULT now(),
  PRIMARY KEY (conversation_id, user_id)
);
CREATE INDEX ai_conversation_settings_user_id_idx ON ai_conversation_settings (user_id);

-- What the provider of a user made of a message. A row always belongs to the text that the message has now: the
-- trigger below removes it when the text changes, and InsertAITranslation does not add one for an older text.
CREATE TABLE ai_translations (
  message_id text NOT NULL REFERENCES wa_messages (id) ON DELETE CASCADE,
  user_id    text NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  language   text NOT NULL,
  text       text,                                -- NULL: the message is in this language already
  created_at timestamptz(3) NOT NULL DEFAULT now(),
  PRIMARY KEY (message_id, user_id, language)
);
CREATE INDEX ai_translations_user_id_idx ON ai_translations (user_id);

-- +goose StatementBegin
CREATE FUNCTION delete_old_ai_translations() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  DELETE FROM ai_translations WHERE message_id = NEW.id;
  RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER wa_messages_delete_old_ai_translations
AFTER UPDATE OF text, deleted_at ON wa_messages
FOR EACH ROW
WHEN (OLD.text IS DISTINCT FROM NEW.text OR OLD.deleted_at IS DISTINCT FROM NEW.deleted_at)
EXECUTE FUNCTION delete_old_ai_translations();

-- +goose Down
DROP TRIGGER IF EXISTS wa_messages_delete_old_ai_translations ON wa_messages;
DROP FUNCTION IF EXISTS delete_old_ai_translations();
DROP TABLE IF EXISTS ai_translations;
DROP TABLE IF EXISTS ai_conversation_settings;
