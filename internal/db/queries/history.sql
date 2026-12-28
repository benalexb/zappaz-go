-- name: InsertHistoryBatch :exec
INSERT INTO wa_history_batches (id, session_id, device_jid, message_id, notification, on_demand, created_at, updated_at)
VALUES (
  sqlc.arg(id), sqlc.arg(session_id), sqlc.arg(device_jid), sqlc.arg(message_id),
  sqlc.arg(notification), sqlc.arg(on_demand), sqlc.arg(now), sqlc.arg(now)
)
ON CONFLICT (session_id, device_jid, message_id) DO NOTHING;

-- name: NextHistoryBatch :one
SELECT id, notification
FROM wa_history_batches
WHERE session_id = sqlc.arg(session_id)
  AND device_jid = sqlc.arg(device_jid)
  AND on_demand = sqlc.arg(on_demand)
  AND notification IS NOT NULL
ORDER BY id
LIMIT 1;

-- name: StartHistoryBatch :one
UPDATE wa_history_batches
SET attempts = attempts + 1, updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id)
RETURNING attempts;

-- name: FinishHistoryBatch :exec
UPDATE wa_history_batches
SET notification = NULL, updated_at = sqlc.arg(now)
WHERE id = sqlc.arg(id);

-- name: DeleteHistoryBatches :exec
DELETE FROM wa_history_batches
WHERE session_id = sqlc.arg(session_id);
