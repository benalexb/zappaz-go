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
