-- name: LockXact :exec
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(key)::text, 0));

-- name: LockXactShared :exec
SELECT pg_advisory_xact_lock_shared(hashtextextended(sqlc.arg(key)::text, 0));
