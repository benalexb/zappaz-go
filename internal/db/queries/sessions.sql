-- name: InsertSession :exec
INSERT INTO wa_sessions (id, user_id, display_name, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.narg(user_id), sqlc.narg(display_name), sqlc.arg(now), sqlc.arg(now));

-- name: GetWASession :one
SELECT id, user_id, enabled
FROM wa_sessions
WHERE id = sqlc.arg(id);

-- name: ListUserWASessionIDs :many
SELECT id
FROM wa_sessions
WHERE user_id = sqlc.arg(user_id)
ORDER BY id;

-- name: DeleteWASession :exec
DELETE FROM wa_sessions
WHERE id = sqlc.arg(id);

-- name: CountUserSessions :one
SELECT count(*)::bigint AS count
FROM wa_sessions
WHERE user_id = sqlc.arg(user_id);

-- name: InsertWASession :exec
INSERT INTO wa_sessions (
  id, user_id, status, enabled, archived, display_name, created_at, updated_at
) VALUES (
  sqlc.arg(id), sqlc.arg(user_id), 'close', sqlc.arg(enabled), false,
  sqlc.narg(display_name), sqlc.arg(now), sqlc.arg(now)
);

-- name: InsertWAConfig :exec
INSERT INTO wa_configs (
  session_id, sync_full_history, mark_online_on_connect, ignore_groups,
  client_connection_name, reject_calls, message_on_call, signature_enabled, signature_name,
  created_at, updated_at
) VALUES (
  sqlc.arg(session_id), sqlc.arg(sync_full_history), sqlc.arg(mark_online_on_connect),
  sqlc.arg(ignore_groups), sqlc.narg(client_connection_name), sqlc.arg(reject_calls),
  sqlc.narg(message_on_call), sqlc.arg(signature_enabled), sqlc.arg(signature_name),
  sqlc.arg(now), sqlc.arg(now)
);

-- name: UpdateWASessionFields :exec
UPDATE wa_sessions SET
  enabled = CASE WHEN sqlc.arg(set_enabled)::boolean THEN sqlc.arg(enabled) ELSE enabled END,
  display_name = CASE WHEN sqlc.arg(set_display_name)::boolean THEN sqlc.narg(display_name) ELSE display_name END,
  archived = CASE WHEN sqlc.arg(set_archived)::boolean THEN sqlc.arg(archived) ELSE archived END,
  status = CASE WHEN sqlc.arg(set_status)::boolean THEN sqlc.narg(status) ELSE status END,
  updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id);

-- name: UpdateWAConfig :exec
UPDATE wa_configs SET
  sync_full_history = sqlc.arg(sync_full_history),
  mark_online_on_connect = sqlc.arg(mark_online_on_connect),
  ignore_groups = sqlc.arg(ignore_groups),
  client_connection_name = sqlc.narg(client_connection_name),
  reject_calls = sqlc.arg(reject_calls),
  message_on_call = sqlc.narg(message_on_call),
  signature_enabled = sqlc.arg(signature_enabled),
  signature_name = sqlc.arg(signature_name),
  updated_at = sqlc.arg(now)
WHERE session_id = sqlc.arg(session_id);

-- name: PersistWASession :exec
-- The history batches of a login go with its device_jid.
WITH ended AS (
  DELETE FROM wa_history_batches b
  WHERE b.session_id = sqlc.arg(id)
    AND b.device_jid IS DISTINCT FROM sqlc.narg(device_jid)
)
UPDATE wa_sessions SET
  status = sqlc.narg(status),
  jid = sqlc.narg(jid),
  device_jid = sqlc.narg(device_jid),
  profile_picture_url = sqlc.narg(profile_picture_url),
  connected_at = sqlc.narg(connected_at),
  disconnected_at = sqlc.narg(disconnected_at),
  updated_at = sqlc.arg(now)
WHERE wa_sessions.id = sqlc.arg(id);

-- name: MarkSessionsConnecting :exec
UPDATE wa_sessions SET
  status = 'connecting',
  updated_at = sqlc.arg(now)
WHERE enabled = true
  AND archived = false;

-- name: UpdateWASessionPicture :execrows
-- Same value, including NULL, matches nothing. A different URL, NULL to a URL, or a URL to NULL does.
UPDATE wa_sessions SET
  profile_picture_url = sqlc.narg(profile_picture_url),
  updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
  AND status = 'open'
  AND enabled = true
  AND archived = false
  AND profile_picture_url IS DISTINCT FROM sqlc.narg(profile_picture_url);

-- name: ListDeviceJIDs :many
SELECT device_jid
FROM wa_sessions
WHERE device_jid IS NOT NULL;

-- name: CountFilteredSessions :one
SELECT count(*)::bigint AS count
FROM wa_sessions
WHERE archived = sqlc.arg(archived)
  AND (NOT sqlc.arg(filter_user)::boolean OR user_id = sqlc.arg(user_id))
  AND (NOT sqlc.arg(filter_id)::boolean OR id = sqlc.arg(id));

-- name: ListFilteredSessions :many
SELECT
  s.id, s.user_id, s.status, s.jid, s.enabled, s.archived, s.display_name,
  s.profile_picture_url, s.connected_at, s.disconnected_at,
  (c.session_id IS NOT NULL)::boolean AS has_config,
  COALESCE(c.sync_full_history, false) AS sync_full_history,
  COALESCE(c.mark_online_on_connect, false) AS mark_online_on_connect,
  COALESCE(c.ignore_groups, false) AS ignore_groups,
  c.client_connection_name,
  COALESCE(c.reject_calls, false) AS reject_calls,
  c.message_on_call,
  COALESCE(c.signature_enabled, false) AS signature_enabled,
  COALESCE(c.signature_name, '') AS signature_name
FROM wa_sessions s
LEFT JOIN wa_configs c ON c.session_id = s.id
WHERE s.archived = sqlc.arg(archived)
  AND (NOT sqlc.arg(filter_user)::boolean OR s.user_id = sqlc.arg(user_id))
  AND (NOT sqlc.arg(filter_id)::boolean OR s.id = sqlc.arg(id))
ORDER BY s.display_name ASC, s.id ASC
LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- name: GetPublicSession :one
SELECT
  s.id, s.user_id, s.status, s.jid, s.enabled, s.archived, s.display_name,
  s.profile_picture_url, s.connected_at, s.disconnected_at,
  (c.session_id IS NOT NULL)::boolean AS has_config,
  COALESCE(c.sync_full_history, false) AS sync_full_history,
  COALESCE(c.mark_online_on_connect, false) AS mark_online_on_connect,
  COALESCE(c.ignore_groups, false) AS ignore_groups,
  c.client_connection_name,
  COALESCE(c.reject_calls, false) AS reject_calls,
  c.message_on_call,
  COALESCE(c.signature_enabled, false) AS signature_enabled,
  COALESCE(c.signature_name, '') AS signature_name
FROM wa_sessions s
LEFT JOIN wa_configs c ON c.session_id = s.id
WHERE s.id = sqlc.arg(id);

-- name: GetRuntimeSession :one
SELECT
  s.id, s.user_id, s.enabled, s.display_name, s.jid, s.device_jid, s.status,
  COALESCE(c.sync_full_history, false) AS sync_full_history,
  COALESCE(c.mark_online_on_connect, false) AS mark_online_on_connect,
  COALESCE(c.ignore_groups, false) AS ignore_groups,
  c.client_connection_name,
  COALESCE(c.reject_calls, false) AS reject_calls,
  c.message_on_call,
  COALESCE(c.signature_enabled, false) AS signature_enabled,
  COALESCE(c.signature_name, '') AS signature_name
FROM wa_sessions s
LEFT JOIN wa_configs c ON c.session_id = s.id
WHERE s.id = sqlc.arg(id);

-- name: LockWASessionShared :exec
-- Waits for a transaction that is changing the row. A read in the same statement would still see the old config.
SELECT id
FROM wa_sessions
WHERE id = sqlc.arg(id)
FOR SHARE;

-- name: ListUnarchivedSessions :many
SELECT
  s.id, s.user_id, s.enabled, s.display_name, s.jid, s.device_jid, s.status,
  COALESCE(c.sync_full_history, false) AS sync_full_history,
  COALESCE(c.mark_online_on_connect, false) AS mark_online_on_connect,
  COALESCE(c.ignore_groups, false) AS ignore_groups,
  c.client_connection_name,
  COALESCE(c.reject_calls, false) AS reject_calls,
  c.message_on_call,
  COALESCE(c.signature_enabled, false) AS signature_enabled,
  COALESCE(c.signature_name, '') AS signature_name
FROM wa_sessions s
LEFT JOIN wa_configs c ON c.session_id = s.id
WHERE s.archived = false
ORDER BY s.id;

-- name: ListMediaStorages :many
SELECT DISTINCT storage
FROM wa_message_media
WHERE session_id = sqlc.arg(session_id) AND storage IS NOT NULL;

-- name: ListDeletionStorages :many
SELECT storages
FROM wa_conversation_deletions
WHERE session_id = sqlc.arg(session_id);

-- name: DeleteWebhookLogsBySession :exec
DELETE FROM webhook_logs
WHERE session_id = sqlc.arg(session_id);

-- name: KeepMessageIDs :exec
-- Call it before DeleteMessagesBySession. insertMessage takes the ids back.
INSERT INTO wa_message_ids (session_id, conversation_id, message_id, id, revision, media_id, media_revision, cleared_at)
SELECT m.session_id, m.conversation_id, m.message_id, m.id, m.revision, a.id, a.revision, sqlc.arg(now)
FROM wa_messages m
LEFT JOIN wa_message_media a ON a.message_id = m.id
WHERE m.session_id = sqlc.arg(session_id)
ON CONFLICT (session_id, conversation_id, message_id) DO UPDATE SET
  id = EXCLUDED.id, revision = EXCLUDED.revision, media_id = EXCLUDED.media_id,
  media_revision = EXCLUDED.media_revision, cleared_at = EXCLUDED.cleared_at;

-- name: DeleteMessagesBySession :exec
DELETE FROM wa_messages
WHERE session_id = sqlc.arg(session_id);

-- name: ResetConversations :exec
UPDATE wa_conversations SET
  last_message_id = NULL,
  last_activity_at = NULL,
  last_read_message_id = NULL,
  last_read_order_at = NULL,
  unread_count = 0,
  revision = revision + 1,
  updated_at = sqlc.arg(now)
WHERE session_id = sqlc.arg(session_id);

-- name: DeleteConversationDeletions :exec
DELETE FROM wa_conversation_deletions
WHERE session_id = sqlc.arg(session_id);

-- name: ListConversationIDs :many
SELECT id
FROM wa_conversations
WHERE session_id = sqlc.arg(session_id);

-- name: GetConversationMeta :one
SELECT jid, is_group
FROM wa_conversations
WHERE session_id = sqlc.arg(session_id) AND id = sqlc.arg(id);

-- name: FindPrivateConversation :one
SELECT c.id
FROM wa_conversations c
LEFT JOIN wa_contacts ct ON ct.session_id = c.session_id AND ct.id = c.contact_id
WHERE c.session_id = sqlc.arg(session_id)
  AND c.is_group = false
  AND (
    c.jid = sqlc.arg(jid)
    OR ct.jid = sqlc.arg(jid)
    OR (sqlc.arg(phone)::text <> '' AND ct.phone_number = sqlc.arg(phone))
    OR (sqlc.arg(lid)::text <> '' AND ct.lid = sqlc.arg(lid))
  )
  AND EXISTS (
    SELECT 1 FROM wa_messages m
    WHERE m.session_id = c.session_id
      AND m.conversation_id = c.id
  )
LIMIT 1;

-- name: ListSendHistory :many
SELECT id, session_id, recipient_jid, type, created_at, updated_at
FROM wa_send_message_history
WHERE session_id = sqlc.arg(session_id)
  AND created_at >= sqlc.arg(start_at)
  AND created_at <= sqlc.arg(end_at)
ORDER BY created_at DESC;

-- name: InsertSendHistory :exec
INSERT INTO wa_send_message_history (id, session_id, recipient_jid, type)
VALUES ($1, $2, $3, $4);
