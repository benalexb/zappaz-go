-- +goose Up
ALTER TABLE ai_connections
  ADD COLUMN transcribes         boolean NOT NULL DEFAULT false, -- the one that the user chose for voice messages
  ADD COLUMN transcription_model text,                           -- NULL: this connection cannot be chosen for them
  ADD CONSTRAINT ai_connections_transcribes_check CHECK (NOT transcribes OR transcription_model IS NOT NULL),
  ADD CONSTRAINT ai_connections_transcription_model_check CHECK (provider <> 'anthropic' OR transcription_model IS NULL);
CREATE UNIQUE INDEX ai_connections_transcribes_key ON ai_connections (user_id) WHERE transcribes;

UPDATE ai_connections
SET transcription_model = CASE provider WHEN 'openrouter' THEN 'openai/gpt-transcribe' ELSE 'gpt-transcribe' END
WHERE provider IN ('openrouter', 'openai');
-- The one that translates already gets the messages of the user.
UPDATE ai_connections c
SET transcribes = true
WHERE c.id = (
  SELECT o.id FROM ai_connections o
  WHERE o.user_id = c.user_id AND o.transcription_model IS NOT NULL
  ORDER BY o.translates DESC, o.created_at, o.id
  LIMIT 1
);

-- What the provider of a user heard in a voice message. Each user pays with their own key, as for ai_translations.
CREATE TABLE ai_transcripts (
  message_id      text NOT NULL REFERENCES wa_messages (id) ON DELETE CASCADE,
  user_id         text NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  conversation_id text NOT NULL REFERENCES wa_conversations (id) ON DELETE CASCADE, -- of the message
  text            text NOT NULL,                  -- empty: nobody speaks
  created_at      timestamptz(3) NOT NULL DEFAULT now(),
  PRIMARY KEY (message_id, user_id)
);
CREATE INDEX ai_transcripts_user_id_idx ON ai_transcripts (user_id, conversation_id);
CREATE INDEX ai_transcripts_conversation_id_idx ON ai_transcripts (conversation_id);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION delete_old_ai_translations() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  DELETE FROM ai_translations WHERE message_id = NEW.id;
  DELETE FROM ai_originals WHERE message_id = NEW.id;
  DELETE FROM ai_transcripts WHERE message_id = NEW.id;
  RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION delete_old_ai_translations() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  DELETE FROM ai_translations WHERE message_id = NEW.id;
  DELETE FROM ai_originals WHERE message_id = NEW.id;
  RETURN NULL;
END;
$$;
-- +goose StatementEnd
DROP TABLE IF EXISTS ai_transcripts;
ALTER TABLE ai_connections DROP COLUMN IF EXISTS transcription_model, DROP COLUMN IF EXISTS transcribes;
