-- +goose Up
-- The account of a user at an AI provider. The key is encrypted with a key that is derived from CLIENT_SECRET, because
-- the server has to read it again for each request.
CREATE TABLE ai_connections (
  id            text PRIMARY KEY,
  user_id       text NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  provider      text NOT NULL CHECK (provider IN ('openrouter', 'openai', 'anthropic', 'compatible')),
  base_url      text,                             -- only for 'compatible'; the others have a fixed address
  encrypted_key bytea NOT NULL,
  key_hint      text NOT NULL,                    -- the last characters of the key, to tell two keys apart
  model         text NOT NULL,
  translates    boolean NOT NULL DEFAULT false,   -- the one that the user chose for translation
  created_at    timestamptz(3) NOT NULL DEFAULT now(),
  updated_at    timestamptz(3) NOT NULL DEFAULT now(),
  CHECK ((provider = 'compatible') = (base_url IS NOT NULL))
);
CREATE INDEX ai_connections_user_id_idx ON ai_connections (user_id);
CREATE UNIQUE INDEX ai_connections_translates_key ON ai_connections (user_id) WHERE translates;

-- +goose Down
DROP TABLE IF EXISTS ai_connections;
