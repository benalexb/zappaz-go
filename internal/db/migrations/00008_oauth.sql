-- +goose Up
-- An app, such as Claude or ChatGPT, that a user connected to one WhatsApp session. Its codes and tokens are stored
-- as SHA-256 hashes.
CREATE TABLE oauth_connections (
  id           text PRIMARY KEY,
  user_id      text NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  session_id   text NOT NULL REFERENCES wa_sessions (id) ON DELETE CASCADE,
  client_id    text NOT NULL,
  resource     text NOT NULL,                    -- the MCP address that the tokens are for
  created_at   timestamptz(3) NOT NULL DEFAULT now(),
  last_used_at timestamptz(3) NOT NULL DEFAULT now()
);
CREATE INDEX oauth_connections_user_id_idx ON oauth_connections (user_id);
CREATE INDEX oauth_connections_session_id_idx ON oauth_connections (session_id);

CREATE TABLE oauth_codes (
  code_hash      bytea PRIMARY KEY,
  user_id        text NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  session_id     text NOT NULL REFERENCES wa_sessions (id) ON DELETE CASCADE,
  client_id      text NOT NULL,
  redirect_uri   text NOT NULL,
  code_challenge text NOT NULL,                  -- PKCE, S256
  resource       text NOT NULL,
  expires_at     timestamptz(3) NOT NULL,
  connection_id  text REFERENCES oauth_connections (id) ON DELETE CASCADE -- set when the code was used
);
CREATE INDEX oauth_codes_user_id_idx ON oauth_codes (user_id);
CREATE INDEX oauth_codes_session_id_idx ON oauth_codes (session_id);
CREATE INDEX oauth_codes_connection_id_idx ON oauth_codes (connection_id);

CREATE TABLE oauth_tokens (
  token_hash    bytea PRIMARY KEY,
  connection_id text NOT NULL REFERENCES oauth_connections (id) ON DELETE CASCADE,
  kind          text NOT NULL CHECK (kind IN ('access', 'refresh')),
  expires_at    timestamptz(3) NOT NULL,
  replaced_at   timestamptz(3)                   -- when a refresh token was first exchanged for a new one
);
CREATE INDEX oauth_tokens_connection_id_idx ON oauth_tokens (connection_id);
CREATE INDEX oauth_tokens_expires_at_idx ON oauth_tokens (expires_at);

-- +goose Down
DROP TABLE IF EXISTS oauth_tokens;
DROP TABLE IF EXISTS oauth_codes;
DROP TABLE IF EXISTS oauth_connections;
