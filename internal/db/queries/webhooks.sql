-- name: WebhookBelongsToSession :one
SELECT id
FROM webhooks
WHERE id = sqlc.arg(id) AND wa_session_id = sqlc.arg(session_id);
