-- name: CountUsersFiltered :one
SELECT count(*)::bigint
FROM users
WHERE sqlc.narg(role)::text IS NULL OR role = sqlc.narg(role);

-- name: CountActiveAdmins :one
SELECT count(*)::bigint
FROM users
WHERE role = 'ADMIN' AND banned = false;

-- name: ListUsers :many
SELECT id, email, first_name, last_name, phone, role, banned, created_at, updated_at
FROM users
WHERE sqlc.narg(role)::text IS NULL OR role = sqlc.narg(role)
ORDER BY created_at, id
LIMIT sqlc.arg(lim) OFFSET sqlc.arg(off);

-- name: GetUserByEmail :one
SELECT id, email, first_name, last_name, phone, role, banned, password_hash, created_at, updated_at
FROM users
WHERE email = sqlc.arg(email);

-- name: GetUserByID :one
SELECT id, email, first_name, last_name, phone, role, banned, password_hash, created_at, updated_at
FROM users
WHERE id = sqlc.arg(id);

-- name: InsertAuthUser :exec
INSERT INTO users (
  id, email, first_name, last_name, phone, password_hash, role, banned, created_at, updated_at
) VALUES (
  sqlc.arg(id), sqlc.arg(email), sqlc.arg(first_name), sqlc.arg(last_name), sqlc.narg(phone),
  sqlc.arg(password_hash), sqlc.arg(role), false, sqlc.arg(now), sqlc.arg(now)
);

-- name: UpdateUserProfile :exec
UPDATE users
SET first_name = sqlc.arg(first_name),
    last_name = sqlc.arg(last_name),
    phone = sqlc.narg(phone),
    email = sqlc.arg(email),
    updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id);

-- name: UpdateUserPassword :exec
UPDATE users
SET password_hash = sqlc.arg(password_hash),
    updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id);

-- name: UpdateUserRole :exec
UPDATE users
SET role = sqlc.arg(role),
    updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id);

-- name: BanUser :exec
UPDATE users
SET banned = true,
    updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id);

-- name: InsertAuthSession :exec
INSERT INTO auth_sessions (
  id, token_hash, user_id, expires_at, ip_address, user_agent, created_at, updated_at
) VALUES (
  sqlc.arg(id), sqlc.arg(token_hash), sqlc.arg(user_id), sqlc.arg(expires_at),
  sqlc.narg(ip_address), sqlc.narg(user_agent), sqlc.arg(now), sqlc.arg(now)
);

-- name: GetAuthSessionByHash :one
SELECT id, user_id, expires_at, ip_address, user_agent, created_at, updated_at
FROM auth_sessions
WHERE token_hash = sqlc.arg(token_hash);

-- name: DeleteAuthSession :exec
DELETE FROM auth_sessions
WHERE id = sqlc.arg(id);

-- name: DeleteUserAuthSessions :exec
DELETE FROM auth_sessions
WHERE user_id = sqlc.arg(user_id);

-- name: InsertAuthAPIKey :exec
INSERT INTO api_keys (
  id, user_id, name, start, prefix, key_hash, scope, scope_session_id, expires_at, created_at, updated_at
) VALUES (
  sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(name), sqlc.arg(start), 'zappaz_',
  sqlc.arg(key_hash), sqlc.arg(scope), sqlc.narg(scope_session_id), sqlc.narg(expires_at),
  sqlc.arg(now), sqlc.arg(now)
);

-- name: GetAPIKeyByHash :one
SELECT id, user_id, name, start, prefix, enabled, scope, scope_session_id,
       rate_limit_window_ms, rate_limit_max, request_count, last_request, expires_at,
       created_at, updated_at
FROM api_keys
WHERE key_hash = sqlc.arg(key_hash);

-- name: TouchAPIKey :one
UPDATE api_keys
SET request_count = CASE
      WHEN last_request IS NULL
        OR sqlc.arg(now)::timestamptz - last_request > (rate_limit_window_ms * interval '1 millisecond')
      THEN 1
      ELSE request_count + 1
    END,
    last_request = sqlc.arg(now),
    updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
  AND (
    last_request IS NULL
    OR sqlc.arg(now)::timestamptz - last_request > (rate_limit_window_ms * interval '1 millisecond')
    OR request_count < rate_limit_max
  )
RETURNING id;

-- name: ListAPIKeysByUserAsc :many
SELECT id, user_id, name, start, prefix, enabled, scope, scope_session_id,
       rate_limit_window_ms, rate_limit_max, request_count, last_request, expires_at,
       created_at, updated_at
FROM api_keys
WHERE user_id = sqlc.arg(user_id)
ORDER BY created_at ASC, id ASC;

-- name: ListAPIKeysByUserDesc :many
SELECT id, user_id, name, start, prefix, enabled, scope, scope_session_id,
       rate_limit_window_ms, rate_limit_max, request_count, last_request, expires_at,
       created_at, updated_at
FROM api_keys
WHERE user_id = sqlc.arg(user_id)
ORDER BY created_at DESC, id DESC;

-- name: DeleteAPIKeyForUser :execrows
DELETE FROM api_keys
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);

-- name: DeleteUserAPIKeys :exec
DELETE FROM api_keys
WHERE user_id = sqlc.arg(user_id);
