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
INSERT INTO ai_connections (id, user_id, provider, base_url, encrypted_key, key_hint, model, translates, created_at, updated_at)
VALUES (sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(provider), sqlc.narg(base_url), sqlc.arg(encrypted_key),
  sqlc.arg(key_hint), sqlc.arg(model), sqlc.arg(translates), sqlc.arg(now), sqlc.arg(now))
RETURNING *;

-- name: ClearAITranslator :exec
UPDATE ai_connections
SET translates = false
WHERE user_id = sqlc.arg(user_id) AND translates;

-- name: UpdateAIConnection :one
UPDATE ai_connections
SET encrypted_key = sqlc.arg(encrypted_key),
    key_hint = sqlc.arg(key_hint),
    model = sqlc.arg(model),
    translates = sqlc.arg(translates),
    updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id)
RETURNING *;

-- name: DeleteAIConnection :execrows
DELETE FROM ai_connections
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);
