-- +goose Up
-- The ids of the messages that a logout deleted. A history import that brings a message back gives it the same ids, so
-- that links and references to it work again. The row has no content. It goes when it is used, with the conversation,
-- or with the message retention.
CREATE TABLE wa_message_ids (
  session_id      text NOT NULL,
  conversation_id text NOT NULL,
  message_id      text NOT NULL,                 -- WhatsApp message id
  id              text NOT NULL,                 -- wa_messages.id
  revision        integer NOT NULL,
  media_id        text,                          -- wa_message_media.id
  media_revision  integer,
  cleared_at      timestamptz(3) NOT NULL,
  PRIMARY KEY (session_id, conversation_id, message_id),
  FOREIGN KEY (session_id, conversation_id) REFERENCES wa_conversations (session_id, id) ON DELETE CASCADE
);
CREATE INDEX wa_message_ids_cleared_idx ON wa_message_ids (cleared_at);

-- +goose Down
DROP TABLE IF EXISTS wa_message_ids;
