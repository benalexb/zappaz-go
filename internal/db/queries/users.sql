-- name: InsertUser :exec
INSERT INTO users (
  id, email, first_name, last_name, password_hash, role, banned, created_at, updated_at
) VALUES (
  sqlc.arg(id), sqlc.arg(email), sqlc.arg(first_name), sqlc.arg(last_name),
  sqlc.arg(password_hash), sqlc.arg(role), sqlc.arg(banned), sqlc.arg(now), sqlc.arg(now)
);

-- name: UpdateUserAccess :exec
UPDATE users
SET role = sqlc.arg(role),
    banned = sqlc.arg(banned),
    updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id);

-- name: DeleteUser :exec
DELETE FROM users WHERE id = sqlc.arg(id);
