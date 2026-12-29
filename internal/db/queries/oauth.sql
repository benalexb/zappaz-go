-- name: LockUserShared :one
SELECT id FROM users
WHERE id = sqlc.arg(id)
FOR SHARE;

-- name: InsertOAuthCode :exec
INSERT INTO oauth_codes (code_hash, user_id, session_id, client_id, redirect_uri, code_challenge, resource, expires_at)
VALUES (sqlc.arg(code_hash), sqlc.arg(user_id), sqlc.arg(session_id), sqlc.arg(client_id), sqlc.arg(redirect_uri),
  sqlc.arg(code_challenge), sqlc.arg(resource), sqlc.arg(expires_at));

-- name: LockOAuthCode :one
SELECT * FROM oauth_codes
WHERE code_hash = sqlc.arg(code_hash)
FOR UPDATE;

-- name: UseOAuthCode :exec
UPDATE oauth_codes
SET connection_id = sqlc.arg(connection_id)
WHERE code_hash = sqlc.arg(code_hash);

-- name: InsertOAuthConnection :exec
INSERT INTO oauth_connections (id, user_id, session_id, client_id, resource, created_at, last_used_at)
VALUES (sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(session_id), sqlc.arg(client_id), sqlc.arg(resource), sqlc.arg(now), sqlc.arg(now));

-- name: InsertOAuthToken :exec
INSERT INTO oauth_tokens (token_hash, connection_id, kind, expires_at)
VALUES (sqlc.arg(token_hash), sqlc.arg(connection_id), sqlc.arg(kind), sqlc.arg(expires_at));

-- name: GetOAuthToken :one
SELECT sqlc.embed(t), sqlc.embed(c)
FROM oauth_tokens t
JOIN oauth_connections c ON c.id = t.connection_id
WHERE t.token_hash = sqlc.arg(token_hash) AND t.kind = sqlc.arg(kind);

-- name: LockOAuthRefresh :one
-- The lock puts two refreshes, or a refresh and a revocation, one after the other. A revocation locks the connection
-- before its tokens, so locking the token here as well could end in a deadlock.
SELECT sqlc.embed(t), sqlc.embed(c)
FROM oauth_tokens t
JOIN oauth_connections c ON c.id = t.connection_id
WHERE t.token_hash = sqlc.arg(token_hash) AND t.kind = 'refresh'
FOR UPDATE OF c;

-- name: ReplaceOAuthRefresh :exec
UPDATE oauth_tokens
SET replaced_at = sqlc.arg(now)
WHERE token_hash = sqlc.arg(token_hash) AND replaced_at IS NULL;

-- name: TouchOAuthConnection :exec
UPDATE oauth_connections
SET last_used_at = sqlc.arg(now)
WHERE id = sqlc.arg(id);

-- name: DeleteOAuthConnection :exec
DELETE FROM oauth_connections
WHERE id = sqlc.arg(id);

-- name: DeleteUserOAuthCodes :exec
DELETE FROM oauth_codes
WHERE user_id = sqlc.arg(user_id);

-- name: DeleteSessionOAuthCodes :exec
DELETE FROM oauth_codes
WHERE session_id = sqlc.arg(session_id);

-- name: DeleteUserOAuthConnections :exec
DELETE FROM oauth_connections
WHERE user_id = sqlc.arg(user_id);

-- name: DeleteExpiredOAuthCodes :execrows
DELETE FROM oauth_codes
WHERE expires_at <= sqlc.arg(cutoff);

-- name: DeleteExpiredOAuthTokens :execrows
DELETE FROM oauth_tokens
WHERE expires_at <= sqlc.arg(cutoff);

-- name: DeleteDeadOAuthConnections :execrows
-- Without a refresh token that still works, nothing can use the connection for longer than an access token lives.
DELETE FROM oauth_connections c
WHERE NOT EXISTS (
  SELECT 1 FROM oauth_tokens t
  WHERE t.connection_id = c.id AND t.kind = 'refresh' AND t.expires_at > sqlc.arg(cutoff)
);

-- name: ListOAuthSessions :many
SELECT id, display_name, jid
FROM wa_sessions
WHERE user_id = sqlc.arg(user_id)::text AND archived = false
ORDER BY display_name NULLS LAST, id;

-- name: LockOAuthSession :one
-- A session that is being deleted is waited for, and then not found.
SELECT id FROM wa_sessions
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id)::text AND archived = false
FOR KEY SHARE;

-- name: ListOAuthConnections :many
-- The connections of a former APP_URL no longer work.
SELECT sqlc.embed(c), s.display_name, s.jid
FROM oauth_connections c
JOIN wa_sessions s ON s.id = c.session_id
WHERE c.user_id = sqlc.arg(user_id) AND c.resource = sqlc.arg(resource)
ORDER BY c.created_at DESC, c.id DESC;

-- name: DeleteOAuthConnectionForUser :execrows
DELETE FROM oauth_connections
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);
