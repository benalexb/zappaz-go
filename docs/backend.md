# Backend

The server is a Go binary (`zappaz`) with chi, pgx and PostgreSQL. Configuration, migrations and commands live at the root of the repository.

## Setup

```bash
cp .env.example .env
(cd web && bun install --frozen-lockfile)
make dev-db
make dev
```

Before `make dev`, fill in `.env` as described in the [README setup](../README.md#local-setup).

Default local URL: `http://localhost:3001`. The development frontend is at `http://localhost:5173`.

## Startup and shutdown

`zappaz serve` runs these steps in order:

1. Apply the migrations and create the administrator if there is none.
2. Load the global webhooks and start the media cleanup task.
3. Delete WhatsApp devices that no session uses, then load the enabled sessions and their webhooks. Their status becomes `connecting`.
4. Listen for HTTP.
5. Start the hourly tasks.

A failure to migrate, to load the global webhooks or the sessions, or to listen stops the process. A failure to load the webhooks of one session is only logged. The WhatsApp connections start after step 3 and run in the background, four at a time, so `/health` and the API answer while sessions are still connecting. Until its turn comes, a session is `connecting`, and actions that need a connection answer `SESSION_NOT_CONNECTED`. A connect request does not wait for the turn. A connection that is not open within 20 seconds, because WhatsApp or a proxy does not answer, counts as failed, so it cannot hold up the others. A session that is logged out, disabled, archived or deleted before its turn does not connect.

Only one server at a time runs the sessions of a database. During a deployment that starts the new server before it stops the old one, the new one listens and is healthy, but it does step 3 only after the old one has stopped. Until then the list shows the status that the old server stores, and changes of a session wait (`SERVER_STARTING` after 30 seconds). If the new server fails and is removed, the old one keeps its connections. If the first server loses its database connection while another one waits, that one can take the sessions; the first server then exits with an error, and waits after its restart. The log says `Another server on this database runs the WhatsApp sessions; waiting for it to stop`.

On a shutdown signal, the sessions that still wait are left for the next startup. The server then stops HTTP, the WebSocket and the tasks, disconnects WhatsApp, and finishes the webhook deliveries. Last, media files that are still being stored get 5 seconds. No device is logged out.

## Cleanup on logout and session deletion

History and the media folder or prefix are cleared by an explicit logout, a logout reported by WhatsApp, disabling the session (`enabled: false`), archiving it and deleting it. Disabling and archiving log the device out too. Archiving does all of this for a disconnected or disabled session as well. Temporary drops, transient errors, restarts, the QR limit, and closes for a locked or banned number keep messages and files.

Logout keeps the session record, contacts and internal conversations; deletion removes the record and its related data. The HTTP contracts are in the [API](api.md#permanent-session-deletion).

Media cleanup uses the configured driver even when storage is off. The session prefix ends in `/`, so S3 cannot delete another session with a similar name.

A media file can still be uploaded while its session is cleaned up. The upload is checked afterwards, and deleted when its message is gone. The database rows go after the files; a failure keeps the metadata so the cleanup can run again. Logout and archiving do not report success when the cleanup fails, and a session whose cleanup failed is not marked as archived. Archiving also reports credentials that it could not delete. It only logs a device that WhatsApp did not unlink, because a retry could not unlink it either.

## Background tasks and retention

Tasks run inside the process, without the operating system's cron. Message cleanup (with orphan media reconciliation), webhook log cleanup, the session picture refresh and the deletion of expired logins run at the top of every hour. A task that is still running when its next turn comes skips that turn.

Every minute, [files uploaded over MCP](mcp.md#sending-a-local-file) that were not sent within 10 minutes are deleted. They are on the server's own disk, without a name, so a crash or a restart deletes them too.

Also every minute, the stored status of each session is compared with the one that the server has in memory and corrected if it differs, for example after a failed write.

The retry that deletes media of deleted conversations runs at startup and every minute, without overlapping. The WebSocket authorization is checked again every 15 seconds.

`MESSAGE_RETENTION_DAYS` and `WEBHOOK_LOG_RETENTION_DAYS` set the retention in days (defaults: 90 and 1). Each accepts `off` to turn off its own automatic cleanup; explicit deletions, orphan file reconciliation and picture refreshes continue. Invalid values stop the startup. See [automatic retention](environment.md#automatic-retention).

## Profile pictures

Pictures of the session itself and of contacts stay as external WhatsApp URLs, with no local files. On connect and in the hourly task, the server refreshes only the session's own picture. Contact pictures are looked up on demand by the visible cards of conversations that have messages, with a stored one-hour cache; there is no sweep over all contacts. See [contact pictures](chat/contacts.md#profile-pictures).

Changes are stored before the session or chat invalidation goes out. When WhatsApp reports that the session's number has no picture, or hides it, the stored URL is removed; temporary failures keep the previous URL. A logout, explicit or reported by WhatsApp, clears the session's picture URL. Temporary drops keep it.

## Domain documentation

The [integration API](api.md) contracts are separate from the [chat](chat/README.md) domains:

- [Contacts](chat/contacts.md): contact list and PN/LID identity.
- [Conversations](chat/conversations.md): visibility, paging, reading and deletion.
- [Labels](chat/labels.md): catalog and links.
- [Messages](chat/messages.md): normalization, ingestion, sending and revoking.
- [Translation](chat/translation.md): requests to the AI provider, the text of voice messages, storage and checks of the answer.
- [Media](chat/media.md): upload, FFmpeg, storage and downloads.
- [Realtime and sync](chat/realtime.md): events, reconciliation and conflict diagnosis.

The accounts of users at AI providers are in [AI providers](ai-providers.md).

The shared connection and the global invalidations are in [application realtime](realtime.md). External payloads are in [webhooks](webhook-payloads.md).

## Variables

```env
CLIENT_SECRET=change-me
DATABASE_URL=postgresql://postgres:postgres@localhost:5432/postgres
```

In production, also set `APP_URL` to the public HTTPS origin. See [environment](environment.md).

`internal/config` loads and validates the variables once. The rest of the process reads `config` and does not go back to the environment. Configuration errors name the variable and never its value. In development, a `.env` at the root is loaded too; variables already set in the environment win.

## Commands

```bash
make dev          # API on :3001 and Vite on :5173
make build        # embedded frontend and binary at bin/zappaz
make size         # make build, and fail if the binary is 40 MB or more
make check        # generation, lint and tests
./bin/zappaz migrate
./bin/zappaz create-admin
./bin/zappaz healthcheck
```

Migrations use goose and live in `internal/db/migrations`. `zappaz serve` applies them before it accepts traffic. Startup has no destructive seed.

## Structure

`cmd/zappaz/` holds the commands: `serve`, `migrate`, `create-admin`, `healthcheck` and `version`. [Architecture](architecture.md#server) lists the packages in `internal/`.

## Safe logs

The process uses `slog` and writes to stdout. Retention and rotation belong to the runtime environment, not to files the application creates.

Operational logs do not include credentials, message bodies, QR codes or personal data. URLs in logs are reduced to their origin. The webhook delivery records stored in the database are a product feature, separate from these logs; see [retention](environment.md#automatic-retention).
