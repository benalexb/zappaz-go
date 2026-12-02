-- name: InsertSession :exec
INSERT INTO wa_sessions (id, user_id, display_name, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.narg(user_id), sqlc.narg(display_name), sqlc.arg(now), sqlc.arg(now));
