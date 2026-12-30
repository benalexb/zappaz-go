-- name: LockUserForAI :one
-- Puts two changes to the connections of one user one after the other, for the limit and for the one that translates.
SELECT id FROM users
WHERE id = sqlc.arg(id)
FOR NO KEY UPDATE;

-- name: ListAIConnections :many
SELECT * FROM ai_connections
WHERE user_id = sqlc.arg(user_id)
ORDER BY created_at, id;

-- name: GetAIConnection :one
SELECT * FROM ai_connections
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);

-- name: CountAIConnections :one
SELECT count(*) FROM ai_connections
WHERE user_id = sqlc.arg(user_id);

-- name: InsertAIConnection :one
INSERT INTO ai_connections (id, user_id, provider, base_url, encrypted_key, key_hint, model, translates,
  transcription_model, transcribes, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(provider), sqlc.narg(base_url), sqlc.arg(encrypted_key),
  sqlc.arg(key_hint), sqlc.arg(model), sqlc.arg(translates), sqlc.narg(transcription_model), sqlc.arg(transcribes),
  sqlc.arg(now), sqlc.arg(now))
RETURNING *;

-- name: ClearAITranslator :exec
UPDATE ai_connections
SET translates = false
WHERE user_id = sqlc.arg(user_id) AND translates;

-- name: ClearAITranscriber :exec
UPDATE ai_connections
SET transcribes = false
WHERE user_id = sqlc.arg(user_id) AND transcribes;

-- name: HasAITranscriptionModel :one
SELECT EXISTS (
  SELECT 1 FROM ai_connections
  WHERE user_id = sqlc.arg(user_id) AND transcription_model IS NOT NULL
);

-- name: UpdateAIConnection :one
UPDATE ai_connections
SET encrypted_key = sqlc.arg(encrypted_key),
    key_hint = sqlc.arg(key_hint),
    model = sqlc.arg(model),
    translates = sqlc.arg(translates),
    transcription_model = sqlc.narg(transcription_model),
    transcribes = sqlc.arg(transcribes),
    updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id)
RETURNING *;

-- name: DeleteAIConnection :execrows
DELETE FROM ai_connections
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);

-- name: GetAITranslator :one
SELECT * FROM ai_connections
WHERE user_id = sqlc.arg(user_id) AND translates;

-- name: GetAITranscriber :one
SELECT * FROM ai_connections
WHERE user_id = sqlc.arg(user_id) AND transcribes;

-- name: GetAIConversationSettings :one
SELECT coalesce(s.translate_incoming, false)::boolean AS translate_incoming, s.reading_language,
  coalesce(s.translate_outgoing, false)::boolean AS translate_outgoing, s.writing_language,
  EXISTS (
    SELECT 1 FROM ai_originals o
    WHERE o.user_id = sqlc.arg(user_id) AND o.conversation_id = sqlc.arg(conversation_id)
  )::boolean AS has_originals,
  EXISTS (
    SELECT 1 FROM ai_transcripts r
    WHERE r.user_id = sqlc.arg(user_id) AND r.conversation_id = sqlc.arg(conversation_id)
  )::boolean AS has_transcripts
FROM (SELECT 1) one
LEFT JOIN ai_conversation_settings s ON s.conversation_id = sqlc.arg(conversation_id) AND s.user_id = sqlc.arg(user_id);

-- name: UpdateAIConversationSettings :exec
-- An argument that is NULL, or a set_ argument that is false, keeps what is stored.
INSERT INTO ai_conversation_settings AS s (conversation_id, user_id, translate_incoming, reading_language,
  translate_outgoing, writing_language, created_at, updated_at)
VALUES (sqlc.arg(conversation_id), sqlc.arg(user_id), coalesce(sqlc.narg(translate_incoming)::boolean, false),
  sqlc.narg(reading_language), coalesce(sqlc.narg(translate_outgoing)::boolean, false), sqlc.narg(writing_language),
  sqlc.arg(now), sqlc.arg(now))
ON CONFLICT (conversation_id, user_id) DO UPDATE SET
  translate_incoming = coalesce(sqlc.narg(translate_incoming)::boolean, s.translate_incoming),
  reading_language = CASE WHEN sqlc.arg(set_reading_language)::boolean THEN EXCLUDED.reading_language ELSE s.reading_language END,
  translate_outgoing = coalesce(sqlc.narg(translate_outgoing)::boolean, s.translate_outgoing),
  writing_language = CASE WHEN sqlc.arg(set_writing_language)::boolean THEN EXCLUDED.writing_language ELSE s.writing_language END,
  updated_at = EXCLUDED.updated_at;

-- name: ListMessagesToTranslate :many
-- Only received text messages, and voice messages that the user has as text, with the translation that the user has
-- already. The rest of the ids is left out.
SELECT m.id, m.sender_jid, coalesce(r.text, m.text)::text AS source, (t.message_id IS NOT NULL)::boolean AS done, t.text AS translation
FROM wa_messages m
LEFT JOIN ai_translations t ON t.message_id = m.id AND t.user_id = sqlc.arg(user_id) AND t.language = sqlc.arg(language)
LEFT JOIN ai_transcripts r ON r.message_id = m.id AND r.user_id = sqlc.arg(user_id)
WHERE m.session_id = sqlc.arg(session_id) AND m.conversation_id = sqlc.arg(conversation_id) AND m.id = ANY(sqlc.arg(ids)::text[])
  AND m.deleted_at IS NULL AND m.content ->> 'interactive' IS NULL
  AND (r.text <> '' OR NOT m.from_me AND m.type = 'text' AND m.text IS NOT NULL)
ORDER BY m.order_at, m.id;

-- name: InsertAITranslation :exec
-- FOR SHARE waits for an edit or a deletion that is under way, and then the condition no longer holds. An edit that
-- comes later waits for this insert, and the trigger removes the row.
INSERT INTO ai_translations (message_id, user_id, language, text, created_at)
SELECT m.id, sqlc.arg(user_id), sqlc.arg(language), sqlc.narg(translation)::text, sqlc.arg(now)
FROM wa_messages m
WHERE m.id = sqlc.arg(message_id) AND m.deleted_at IS NULL
  AND (m.text = sqlc.arg(source)::text OR EXISTS (
    SELECT 1 FROM ai_transcripts r
    WHERE r.message_id = m.id AND r.user_id = sqlc.arg(user_id) AND r.text = sqlc.arg(source)::text
  ))
FOR SHARE OF m
ON CONFLICT (message_id, user_id, language) DO UPDATE SET text = EXCLUDED.text, created_at = EXCLUDED.created_at;

-- name: ListLatestReceivedTexts :many
-- The newest first.
SELECT m.text::text AS text
FROM wa_messages m
WHERE m.session_id = sqlc.arg(session_id) AND m.conversation_id = sqlc.arg(conversation_id)
  AND NOT m.from_me AND m.type = 'text' AND m.deleted_at IS NULL AND m.text IS NOT NULL AND m.content ->> 'interactive' IS NULL
ORDER BY m.order_at DESC, m.id DESC
LIMIT sqlc.arg(max_rows);

-- name: InsertAIOriginal :one
-- FOR SHARE, as in InsertAITranslation. An edit that comes later removes the row, and after an edit the message has
-- another text than the one that the user means.
WITH sent AS (
  SELECT m.id, m.text::text AS text FROM wa_messages m
  WHERE m.id = sqlc.arg(message_id) AND m.session_id = sqlc.arg(session_id) AND m.conversation_id = sqlc.arg(conversation_id)
    AND m.from_me AND m.type = 'text' AND m.deleted_at IS NULL AND m.edited_at IS NULL AND m.text IS NOT NULL
  FOR SHARE OF m
), stored AS (
  INSERT INTO ai_originals (message_id, user_id, conversation_id, text, created_at)
  SELECT sent.id, sqlc.arg(user_id), sqlc.arg(conversation_id), sqlc.arg(text), sqlc.arg(now) FROM sent
  ON CONFLICT (message_id, user_id) DO UPDATE SET text = EXCLUDED.text
)
SELECT sent.text::text AS sent FROM sent;

-- name: ListAIOriginals :many
SELECT m.id AS message_id, m.text::text AS sent, o.text
FROM ai_originals o
JOIN wa_messages m ON m.id = o.message_id
WHERE o.user_id = sqlc.arg(user_id) AND m.session_id = sqlc.arg(session_id) AND m.conversation_id = sqlc.arg(conversation_id)
  AND o.message_id = ANY(sqlc.arg(ids)::text[]);

-- name: GetMessageToTranscribe :one
-- A message with a recording, and with the text that the user has already. The work can begin long after the request,
-- so the user and the session are checked here too, as auth.canAccess does.
SELECT m.id, f.id AS media_id, r.text AS transcript
FROM wa_messages m
JOIN wa_message_media f ON f.message_id = m.id
JOIN wa_sessions s ON s.id = m.session_id
JOIN users u ON u.id = sqlc.arg(user_id) AND NOT u.banned AND (u.role = 'ADMIN' OR s.user_id = u.id)
LEFT JOIN ai_transcripts r ON r.message_id = m.id AND r.user_id = sqlc.arg(user_id)
WHERE m.id = sqlc.arg(message_id) AND m.session_id = sqlc.arg(session_id) AND m.conversation_id = sqlc.arg(conversation_id)
  AND m.type = 'audio' AND m.deleted_at IS NULL;

-- name: InsertAITranscript :execrows
-- FOR SHARE, as in InsertAITranslation.
INSERT INTO ai_transcripts (message_id, user_id, conversation_id, text, created_at)
SELECT m.id, sqlc.arg(user_id), sqlc.arg(conversation_id), sqlc.arg(text), sqlc.arg(now)
FROM wa_messages m
WHERE m.id = sqlc.arg(message_id) AND m.session_id = sqlc.arg(session_id) AND m.conversation_id = sqlc.arg(conversation_id)
  AND m.deleted_at IS NULL
FOR SHARE OF m
ON CONFLICT (message_id, user_id) DO UPDATE SET text = EXCLUDED.text;

-- name: ListAITranscripts :many
SELECT r.message_id, r.text
FROM ai_transcripts r
JOIN wa_messages m ON m.id = r.message_id
WHERE r.user_id = sqlc.arg(user_id) AND m.session_id = sqlc.arg(session_id) AND m.conversation_id = sqlc.arg(conversation_id)
  AND r.message_id = ANY(sqlc.arg(ids)::text[]);
