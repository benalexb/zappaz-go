-- name: InsertAPIKey :exec
INSERT INTO api_keys (
  id, user_id, name, start, prefix, key_hash, scope, scope_session_id, created_at, updated_at
) VALUES (
  sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(name), sqlc.arg(start), sqlc.arg(prefix),
  sqlc.arg(key_hash), sqlc.arg(scope), sqlc.narg(scope_session_id), sqlc.arg(now), sqlc.arg(now)
);
