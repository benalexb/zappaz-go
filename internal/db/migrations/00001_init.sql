-- +goose Up
CREATE TABLE users (
  id            text PRIMARY KEY,
  email         text NOT NULL,                       -- always lower-case
  first_name    text NOT NULL,
  last_name     text NOT NULL,
  phone         text,
  role          text NOT NULL DEFAULT 'USER' CHECK (role IN ('ADMIN', 'USER')),
  banned        boolean NOT NULL DEFAULT false,
  password_hash text NOT NULL,                       -- PHC-format argon2id (§9.2)
  created_at    timestamptz(3) NOT NULL DEFAULT now(),
  updated_at    timestamptz(3) NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX users_email_key ON users (email);
CREATE INDEX users_role_idx ON users (role);

CREATE TABLE auth_sessions (
  id          text PRIMARY KEY,
  token_hash  bytea NOT NULL,                        -- sha256(raw token)
  user_id     text NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  expires_at  timestamptz(3) NOT NULL,
  ip_address  text,
  user_agent  text,
  created_at  timestamptz(3) NOT NULL DEFAULT now(),
  updated_at  timestamptz(3) NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX auth_sessions_token_hash_key ON auth_sessions (token_hash);
CREATE INDEX auth_sessions_user_id_idx ON auth_sessions (user_id);
CREATE INDEX auth_sessions_expires_at_idx ON auth_sessions (expires_at);

CREATE TABLE api_keys (
  id                   text PRIMARY KEY,
  user_id              text NOT NULL REFERENCES users (id) ON DELETE CASCADE,
  name                 text NOT NULL,
  start                text NOT NULL,                -- first 12 characters of the plaintext key
  prefix               text NOT NULL DEFAULT 'zappaz_',
  key_hash             text NOT NULL,                -- base64url(sha256(plaintext)), no padding
  enabled              boolean NOT NULL DEFAULT true,
  scope                text NOT NULL CHECK (scope IN ('global', 'session')),
  scope_session_id     text,                         -- no FK: a key outlives its session (UI shows "Sessão indisponível")
  rate_limit_window_ms integer NOT NULL DEFAULT 60000,
  rate_limit_max       integer NOT NULL DEFAULT 120,
  request_count        integer NOT NULL DEFAULT 0,
  last_request         timestamptz(3),
  expires_at           timestamptz(3),
  created_at           timestamptz(3) NOT NULL DEFAULT now(),
  updated_at           timestamptz(3) NOT NULL DEFAULT now(),
  CHECK ((scope = 'session') = (scope_session_id IS NOT NULL))
);
CREATE UNIQUE INDEX api_keys_key_hash_key ON api_keys (key_hash);
CREATE INDEX api_keys_user_id_idx ON api_keys (user_id);

CREATE TABLE wa_sessions (
  id                  text PRIMARY KEY,
  user_id             text REFERENCES users (id) ON DELETE RESTRICT,
  status              text,                          -- 'connecting' | 'open' | 'close' | NULL
  jid                 text,                          -- normalized user JID, e.g. 5511999999999@s.whatsapp.net
  device_jid          text,                          -- full AD JID used to load the whatsmeow device; never exposed
  enabled             boolean NOT NULL DEFAULT true,
  archived            boolean NOT NULL DEFAULT false,
  display_name        text,
  profile_picture_url text,
  connected_at        timestamptz(3),
  disconnected_at     timestamptz(3),
  created_at          timestamptz(3) NOT NULL DEFAULT now(),
  updated_at          timestamptz(3) NOT NULL DEFAULT now()
);
CREATE INDEX wa_sessions_user_id_idx ON wa_sessions (user_id);
CREATE INDEX wa_sessions_user_archived_name_idx ON wa_sessions (user_id, archived, display_name);
CREATE INDEX wa_sessions_archived_name_idx ON wa_sessions (archived, display_name);
CREATE INDEX wa_sessions_status_idx ON wa_sessions (status, archived, enabled, connected_at);
CREATE UNIQUE INDEX wa_sessions_device_jid_key ON wa_sessions (device_jid) WHERE device_jid IS NOT NULL;

CREATE TABLE wa_configs (
  session_id             text PRIMARY KEY REFERENCES wa_sessions (id) ON DELETE CASCADE,
  sync_full_history      boolean NOT NULL DEFAULT false,
  mark_online_on_connect boolean NOT NULL DEFAULT false,
  ignore_groups          boolean NOT NULL DEFAULT false,
  client_connection_name text,
  reject_calls           boolean NOT NULL DEFAULT false,
  message_on_call        text,
  signature_enabled      boolean NOT NULL DEFAULT false,
  signature_name         text NOT NULL DEFAULT '',
  created_at             timestamptz(3) NOT NULL DEFAULT now(),
  updated_at             timestamptz(3) NOT NULL DEFAULT now()
);

CREATE TABLE wa_send_message_history (
  id            text PRIMARY KEY,
  session_id    text NOT NULL REFERENCES wa_sessions (id) ON DELETE CASCADE,
  recipient_jid text NOT NULL,
  type          text CHECK (type IN ('text','image','video','audio','document','location','contact')),
  created_at    timestamptz(3) NOT NULL DEFAULT now(),
  updated_at    timestamptz(3) NOT NULL DEFAULT now()
);
CREATE INDEX wa_send_history_session_created_idx ON wa_send_message_history (session_id, created_at DESC);

CREATE TABLE wa_contacts (
  id                text PRIMARY KEY,
  session_id        text NOT NULL REFERENCES wa_sessions (id) ON DELETE CASCADE,
  jid               text NOT NULL,
  phone_number      text,
  lid               text,
  name              text,
  push_name         text,
  local_name        text,
  is_saved          boolean NOT NULL DEFAULT false,
  email             text,
  annotations       text,
  avatar_url        text,
  avatar_checked_at timestamptz(3),
  revision          integer NOT NULL DEFAULT 1,
  created_at        timestamptz(3) NOT NULL DEFAULT now(),
  updated_at        timestamptz(3) NOT NULL DEFAULT now(),
  UNIQUE (session_id, jid),
  UNIQUE (session_id, phone_number),
  UNIQUE (session_id, lid),
  UNIQUE (session_id, id)
);
CREATE INDEX wa_contacts_session_name_idx ON wa_contacts (session_id, name, id);
CREATE INDEX wa_contacts_session_saved_local_idx ON wa_contacts (session_id, is_saved, local_name, id);

CREATE TABLE wa_conversations (
  id                   text PRIMARY KEY,
  session_id           text NOT NULL REFERENCES wa_sessions (id) ON DELETE CASCADE,
  contact_id           text,
  jid                  text NOT NULL,
  is_group             boolean NOT NULL DEFAULT false,
  last_message_id      text,
  last_activity_at     timestamptz(3),
  unread_count         integer NOT NULL DEFAULT 0,
  last_read_message_id text,
  last_read_order_at   timestamptz(3),
  revision             integer NOT NULL DEFAULT 1,
  created_at           timestamptz(3) NOT NULL DEFAULT now(),
  updated_at           timestamptz(3) NOT NULL DEFAULT now(),
  UNIQUE (session_id, jid),
  UNIQUE (session_id, id),
  FOREIGN KEY (session_id, contact_id) REFERENCES wa_contacts (session_id, id) ON DELETE NO ACTION
);
CREATE INDEX wa_conversations_list_idx ON wa_conversations (session_id, is_group, last_activity_at DESC NULLS LAST, id DESC);
CREATE INDEX wa_conversations_contact_idx ON wa_conversations (session_id, contact_id);

CREATE TABLE wa_messages (
  id                text PRIMARY KEY,
  session_id        text NOT NULL REFERENCES wa_sessions (id) ON DELETE CASCADE,
  conversation_id   text NOT NULL,
  message_id        text NOT NULL,                   -- WhatsApp message id
  from_me           boolean NOT NULL DEFAULT false,
  sender_jid        text,
  sender_name       text,
  type              text NOT NULL DEFAULT 'unknown',
  text              text,
  has_link          boolean NOT NULL DEFAULT false,
  sent_at           timestamptz(3),
  order_at          timestamptz(3) NOT NULL DEFAULT now(),
  revision          integer NOT NULL DEFAULT 1,
  edited_at         timestamptz(3),
  deleted_at        timestamptz(3),
  client_request_id text,
  status            integer,
  content           jsonb NOT NULL DEFAULT '{}',
  raw_content       jsonb NOT NULL,
  created_at        timestamptz(3) NOT NULL DEFAULT now(),
  updated_at        timestamptz(3) NOT NULL DEFAULT now(),
  UNIQUE (session_id, conversation_id, message_id),
  UNIQUE (session_id, conversation_id, id),
  FOREIGN KEY (session_id, conversation_id) REFERENCES wa_conversations (session_id, id) ON DELETE CASCADE
);
CREATE INDEX wa_messages_session_message_idx ON wa_messages (session_id, message_id);
CREATE INDEX wa_messages_session_order_idx ON wa_messages (session_id, order_at, id);
CREATE INDEX wa_messages_conversation_order_idx ON wa_messages (session_id, conversation_id, order_at, id);
CREATE INDEX wa_messages_link_order_idx ON wa_messages (session_id, has_link, order_at, id);
CREATE INDEX wa_messages_type_order_idx ON wa_messages (session_id, type, order_at, id);
CREATE INDEX wa_messages_created_idx ON wa_messages (created_at);

CREATE TABLE wa_message_media (
  id                  text PRIMARY KEY,
  session_id          text NOT NULL,
  conversation_id     text NOT NULL,
  message_id          text NOT NULL,                 -- wa_messages.id (row id, not the WhatsApp id)
  kind                text NOT NULL,
  mime_type           text,
  file_name           text,
  size                double precision,
  duration            double precision,
  width               integer,
  height              integer,
  voice               boolean NOT NULL DEFAULT false,
  thumbnail_base64    text,
  thumbnail_mime_type text,
  thumbnail_width     integer,
  thumbnail_height    integer,
  storage             text,                          -- 'local' | 's3' | NULL
  key                 text,
  persisted_at        timestamptz(3),
  storage_status      text NOT NULL DEFAULT 'not_saved',
  revision            integer NOT NULL DEFAULT 1,
  created_at          timestamptz(3) NOT NULL DEFAULT now(),
  updated_at          timestamptz(3) NOT NULL DEFAULT now(),
  UNIQUE (message_id),
  UNIQUE (storage, key),
  UNIQUE (session_id, conversation_id, message_id),
  FOREIGN KEY (session_id, conversation_id, message_id)
    REFERENCES wa_messages (session_id, conversation_id, id) ON DELETE CASCADE,
  FOREIGN KEY (session_id, conversation_id)
    REFERENCES wa_conversations (session_id, id) ON DELETE CASCADE
);
CREATE INDEX wa_message_media_conversation_idx ON wa_message_media (session_id, conversation_id, created_at, id);

CREATE TABLE wa_conversation_deletions (            -- content-free receipt; no FK on purpose
  conversation_id  text PRIMARY KEY,
  session_id       text NOT NULL,
  jid              text NOT NULL,
  deleted_at       timestamptz(3) NOT NULL DEFAULT now(),
  history_before   timestamptz(3) NOT NULL,
  storages         text[] NOT NULL DEFAULT '{}',
  files_deleted_at timestamptz(3)
);
CREATE INDEX wa_conversation_deletions_session_idx ON wa_conversation_deletions (session_id, jid, deleted_at);
CREATE INDEX wa_conversation_deletions_files_idx ON wa_conversation_deletions (files_deleted_at);

CREATE TABLE wa_quick_messages (
  id         text PRIMARY KEY,
  session_id text NOT NULL REFERENCES wa_sessions (id) ON DELETE CASCADE,
  name       text NOT NULL,
  command    text NOT NULL,
  message    text NOT NULL,
  created_at timestamptz(3) NOT NULL DEFAULT now(),
  updated_at timestamptz(3) NOT NULL DEFAULT now(),
  UNIQUE (session_id, command)
);

CREATE TABLE wa_conversation_labels (
  id          text PRIMARY KEY,
  session_id  text NOT NULL REFERENCES wa_sessions (id) ON DELETE CASCADE,
  name        text NOT NULL,
  description text NOT NULL,
  color       text NOT NULL,
  UNIQUE (session_id, name),
  UNIQUE (session_id, id)
);

CREATE TABLE wa_conversation_label_links (
  session_id      text NOT NULL,
  conversation_id text NOT NULL,
  label_id        text NOT NULL,
  PRIMARY KEY (session_id, conversation_id, label_id),
  FOREIGN KEY (session_id, conversation_id) REFERENCES wa_conversations (session_id, id) ON DELETE CASCADE,
  FOREIGN KEY (session_id, label_id) REFERENCES wa_conversation_labels (session_id, id) ON DELETE CASCADE
);
CREATE INDEX wa_label_links_label_idx ON wa_conversation_label_links (session_id, label_id, conversation_id);

CREATE TABLE webhooks (
  id            text PRIMARY KEY,
  wa_session_id text NOT NULL REFERENCES wa_sessions (id) ON DELETE CASCADE,
  url           text NOT NULL,
  display_name  text,
  enabled       boolean NOT NULL,
  events        jsonb NOT NULL,                      -- {"<event>": bool, ...} with all 26 keys
  headers       jsonb NOT NULL,                      -- includes X-Zappaz-Webhook-Secret when set
  created_at    timestamptz(3) NOT NULL DEFAULT now()
);
CREATE INDEX webhooks_session_idx ON webhooks (wa_session_id);

CREATE TABLE webhook_logs (
  id                   text PRIMARY KEY,
  webhook_id           text NOT NULL REFERENCES webhooks (id) ON DELETE CASCADE,
  parent_log_id        text REFERENCES webhook_logs (id) ON DELETE SET NULL,
  session_id           text,
  event                text,
  url                  text,
  webhook_display_name text,
  response             jsonb NOT NULL,              -- {"status": int|null, "data": null, "headers": {...}|null}
  payload              jsonb,
  message_id           text,
  created_at           timestamptz(3) NOT NULL DEFAULT now()
);
CREATE INDEX webhook_logs_webhook_event_idx ON webhook_logs (webhook_id, event, created_at DESC);
CREATE INDEX webhook_logs_webhook_created_idx ON webhook_logs (webhook_id, created_at DESC);
CREATE INDEX webhook_logs_session_idx ON webhook_logs (session_id);
CREATE INDEX webhook_logs_created_idx ON webhook_logs (created_at);
CREATE INDEX webhook_logs_parent_idx ON webhook_logs (parent_log_id);

CREATE TABLE global_webhooks (
  id         text PRIMARY KEY,
  url        text NOT NULL,
  enabled    boolean NOT NULL,
  events     jsonb NOT NULL,
  headers    jsonb NOT NULL,
  created_at timestamptz(3) NOT NULL DEFAULT now()
);

-- Serialize removal/demotion of administrators. Copied from TS with renamed table/columns.
-- +goose StatementBegin
CREATE FUNCTION protect_last_admin() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.role <> 'ADMIN' OR OLD.banned THEN
    IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
    RETURN NEW;
  END IF;
  IF TG_OP = 'UPDATE' AND NEW.role = 'ADMIN' AND NOT NEW.banned THEN
    RETURN NEW;
  END IF;
  PERFORM pg_advisory_xact_lock(hashtextextended('zappaz:last-admin', 0));
  IF NOT EXISTS (SELECT 1 FROM users WHERE role = 'ADMIN' AND NOT banned AND id <> OLD.id) THEN
    RAISE EXCEPTION 'Cannot remove the last administrator'
      USING ERRCODE = '23514', CONSTRAINT = 'users_last_admin';
  END IF;
  IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
  RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER users_protect_last_admin
BEFORE UPDATE OF role, banned OR DELETE ON users
FOR EACH ROW EXECUTE FUNCTION protect_last_admin();

-- +goose Down
DROP TRIGGER IF EXISTS users_protect_last_admin ON users;
DROP FUNCTION IF EXISTS protect_last_admin();
DROP TABLE IF EXISTS webhook_logs;
DROP TABLE IF EXISTS webhooks;
DROP TABLE IF EXISTS global_webhooks;
DROP TABLE IF EXISTS wa_conversation_label_links;
DROP TABLE IF EXISTS wa_conversation_labels;
DROP TABLE IF EXISTS wa_quick_messages;
DROP TABLE IF EXISTS wa_conversation_deletions;
DROP TABLE IF EXISTS wa_message_media;
DROP TABLE IF EXISTS wa_messages;
DROP TABLE IF EXISTS wa_conversations;
DROP TABLE IF EXISTS wa_contacts;
DROP TABLE IF EXISTS wa_send_message_history;
DROP TABLE IF EXISTS wa_configs;
DROP TABLE IF EXISTS wa_sessions;
DROP TABLE IF EXISTS api_keys;
DROP TABLE IF EXISTS auth_sessions;
DROP TABLE IF EXISTS users;
