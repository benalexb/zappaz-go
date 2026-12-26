-- +goose Up
-- History batches that WhatsApp has announced to a login (device_jid). WhatsApp may not announce one again, so the row
-- is stored at once. notification is a HistorySyncNotification protobuf with the media key. It is NULL once the batch
-- is done; the row stays, because WhatsApp can deliver the message twice.
CREATE TABLE wa_history_batches (
  id           text PRIMARY KEY,                    -- UUID v7: the order of arrival
  session_id   text NOT NULL REFERENCES wa_sessions (id) ON DELETE CASCADE,
  device_jid   text NOT NULL,
  message_id   text NOT NULL,
  notification bytea,
  attempts     integer NOT NULL DEFAULT 0,
  created_at   timestamptz(3) NOT NULL DEFAULT now(),
  updated_at   timestamptz(3) NOT NULL DEFAULT now(),
  UNIQUE (session_id, device_jid, message_id)
);

-- +goose Down
DROP TABLE IF EXISTS wa_history_batches;
