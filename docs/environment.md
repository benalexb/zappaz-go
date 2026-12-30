# Environment variables

These settings are read by the server at runtime. The frontend needs no environment variables: HTTP and WebSocket use the same origin. Vite exposes no secrets.

`internal/config` loads the environment once. All application code uses that configuration and never reads variables directly. Configuration errors name the variable without showing its value. Changes need a restart.

`POSTGRES_PASSWORD` is checked by Compose, not by the server. Operating system variables are not part of the application configuration.

## Server

Local file:

```text
.env
```

Create it from the example:

```bash
cp .env.example .env
```

Examples by scenario:

| File | Use | Database configuration |
| --- | --- | --- |
| `.env.example` | Local development | Local `DATABASE_URL` |
| `docker/.env.compose.example` | Production with Compose/Dokploy | `POSTGRES_PASSWORD`; Compose builds `DATABASE_URL` |
| `docker/.env.dockerfile.example` | Production with the Dockerfile and an external database | Full `DATABASE_URL` |

The examples are not loaded automatically. To run locally, copy only the example for your scenario to `.env` in the root, without overwriting settings you need to keep, and pass that file to `docker run` or Compose. In Dokploy, enter the values under **Environment**. Do not commit real environment files or include them in the image.

`.env` is read directly by the server only in development.

For development, the server needs only the secret and the database connection:

```env
CLIENT_SECRET=change-me
DATABASE_URL=postgresql://postgres:postgres@localhost:5432/postgres
```

The first startup of an empty database also needs `ADMIN_EMAIL` and `ADMIN_PASSWORD`; see [below](#admin_email-admin_password-and-admin_reset_password).

### `CLIENT_SECRET`

The secret that signs the session cookie and the cursors. The keys of the [AI providers](ai-providers.md#the-stored-key) are encrypted with a key derived from it, so after a change every user has to enter them again.

In production it must have at least 32 characters, at least 10 of them distinct, and no placeholder words such as `change-me`, `replace-me`, `example` or `password`. See [production secret](#production-secret).

### `DATABASE_URL`

The PostgreSQL connection string the application uses. Production Compose builds it internally from the database password, so you do not fill it in on Dokploy.

With **Docker without Compose**, set `DATABASE_URL` to the full URL of a PostgreSQL the container can reach; `POSTGRES_PASSWORD` is not needed. There is no extra `DB_URL` variable. Inside the container, `localhost` is the container itself, not the host. See the [run example](deployment.md#docker-without-compose-external-database).

### Production / Dokploy

Copy the fields of `docker/.env.compose.example` to **Environment** in Dokploy:

```env
VERSION=v0.4.0
APP_URL=https://zappaz.example.com
CLIENT_SECRET=change-me
POSTGRES_PASSWORD=change-me
ADMIN_EMAIL=admin@example.com
ADMIN_PASSWORD=change-me-to-a-strong-password
# ADMIN_RESET_PASSWORD=true
```

- `VERSION` and `COMMIT`: build arguments, not settings of the server. `VERSION` is the tag that you deploy; without it the server calls itself `dev`. `COMMIT` is optional. See [building a release](deployment.md#building-a-release).
- `APP_URL`: the installation's public HTTPS origin, with no path, query, credentials or fragment. A trailing slash is normalized. Required in production; the development default is `http://localhost:5173`. In production, the CSP derives the explicit WSS target of `connect-src` from this origin, including a non-default port, even when the proxy delivers HTTP to the server. The Host and `Forwarded`/`X-Forwarded-*` headers do not change that target. In development and test, the CSP uses the request's origin, to keep dynamic local ports working.
- `CLIENT_SECRET`: the stable secret for the session and the cursors. Generate it with `openssl rand -hex 32`. Changing it invalidates signed cookies and cursors. API keys and connected apps do not depend on it, but the stored keys of the [AI providers](ai-providers.md#the-stored-key) have to be entered again, or connected again with the OpenRouter button.
- `POSTGRES_PASSWORD`: generate another value with `openssl rand -hex 32`. Use only URL-safe characters (hexadecimal is recommended), because Compose puts it in the PostgreSQL connection string. Changing the variable does not change the password of an initialized database; rotate it in the database at the same time.

`APP_ENV` accepts `development`, `test` or `production` (default: `development`; the image sets `production`). `PORT` accepts an integer from 1 to 65535 and defaults to 3001. Empty or invalid values are rejected, with no silent fallback. In Compose, the port is fixed at 3001 and the media path at `/app/storage/media`.

There is no global admin token: the admin APIs require the session of a user with the `ADMIN` role.

`TRUST_PROXY` is optional and off by default. Turn it on only when the server accepts connections exclusively from a trusted proxy that overwrites `X-Real-IP`; otherwise the rate limit uses the IP of the TCP connection. `X-Forwarded-For` is ignored. The current Compose file does not forward this variable; add it to the `app` service's `environment` if you need it.

Every flag accepts only `true` or `false`, including `TRUST_PROXY` and `ADMIN_RESET_PASSWORD`.

### `ADMIN_EMAIL`, `ADMIN_PASSWORD` and `ADMIN_RESET_PASSWORD`

On the first startup with no users in the database, `ADMIN_EMAIL` and `ADMIN_PASSWORD` create the administrator. Without them, that startup fails. Use a password of 8 to 128 characters; it is stored with argon2id and never appears in the logs. You can remove the variables once the account exists. Normal restarts ignore changes to these credentials and keep the password set in the interface.

Missing or empty credentials count as not configured. If you set them, they must be valid even on normal restarts. The initial creation and the admin commands require both. The reset requires both as early as environment validation.

`ADMIN_RESET_PASSWORD` defaults to `false`. To recover access, set it to `true`, give the current email of an existing administrator and a new password, and redeploy. This revokes that account's logins, API keys and connected apps, so its integrations need new keys and a new sign-in. It keeps the data and the WhatsApp sessions. Then remove or disable the flag and remove the password from the environment; while the flag is on, every restart repeats the reset. See [deployment](deployment.md#administrator-recovery).

**Note:** there is no destructive seed. The first startup creates the administrator only when the database has no users. `ADMIN_RESET_PASSWORD` resets that administrator's password and deletes no users or WhatsApp sessions. `zappaz serve` applies the migrations before it accepts traffic.

### Automatic retention

```env
# A positive integer of days, or off to turn off that automatic cleanup.
MESSAGE_RETENTION_DAYS=90
WEBHOOK_LOG_RETENTION_DAYS=1
```

When unset, the defaults are 90 days for messages and 1 day for webhook logs. Use `off` (lowercase) in either one to keep that data indefinitely, with no extra variable. Empty, zero, negative and fractional values, text other than `off`, and numbers outside the supported date range stop the startup with an error that names the variable.

The process scheduler runs the cleanup at the top of every hour. The cutoff is counted in 24-hour days from the time of the run. Changes need a restart or redeploy. Production Compose forwards both variables at runtime.

Message retention also removes thumbnails and the matching media through the existing cleanup flow. It also removes the message IDs that a logout kept, counted from the logout. `off` does not stop manual deletions, cleanup on logout or session deletion, or retries of file removal. Orphan media reconciliation stays active while media storage is on and keeps the files of existing messages. The session's own picture still refreshes every hour. Contact pictures are looked up only on demand, with a one-hour cache, and need no environment variable.

### Sessions per user

```env
SESSION_QUOTA_PER_USER=20
```

The most WhatsApp sessions one user can have, administrators included. The default is **20**. An integration that creates one session per customer with a single global key needs a higher value. It accepts a positive integer up to 9007199254740991; an empty, zero, negative, fractional or non-numeric value stops the startup. Restart or redeploy after changing it. Production Compose forwards it at runtime.

Archived sessions count too. At the limit, creating a session returns 429 `SESSION_LIMIT_REACHED`. Lowering the value removes no sessions: a user above the new limit keeps them and cannot create more.

The other limits do not grow with this one. A user can have 100 webhooks in total, and a WebSocket holds up to 100 session subscriptions. See [the limits of the API](api.md#external-url-safety) and [realtime](realtime.md).

### HTTP, MCP and WebSocket origins

In production, CORS and the WebSocket allow only the origin of `APP_URL`. The MCP Host and Origin checks use that URL's hostname, which keeps the protection against DNS rebinding. MCP clients that send no `Origin` still go through authentication and the Host check. The only other origins that `/mcp` accepts are `https://claude.ai` and `https://chatgpt.com`, for [the two websites](mcp.md#chatgpt-and-claude-on-the-web-with-a-sign-in). They have no access through CORS or a cookie. `APP_URL` is also the address of [the sign-in](deployment.md) for them: changing it ends every connected app.

In development, the localhost and 127.0.0.1 origins on ports 3001 and 5173 are accepted too, and MCP accepts the local hosts, including `[::1]`. No extra allowlists are needed. See [built-in MCP](mcp.md).

### WebSocket

The WebSocket checks the origin before the upgrade. Authentication uses the HttpOnly cookie or the `X-Api-Key` header, never the query string. The path is `/api/ws`, in the same process. Subscriptions do not survive a reconnection: the client subscribes again and resyncs over REST.

### Maximum file size

```env
MEDIA_MAX_FILE_SIZE_MB=25
```

The limit per file for upload and download, in MiB (1 MiB = 1,048,576 bytes). The default is **25**. It accepts a positive integer up to 1024; an empty, zero, negative or fractional value, or one above 1024, stops the startup. Restart or redeploy after changing it. Compose forwards the setting at runtime, without rebuilding the frontend.

The limit applies to attachments, recordings and edited images, the output of audio conversion, base64 and URL sources, [files uploaded over MCP](mcp.md#sending-a-local-file), and files fetched from WhatsApp or from storage. The multipart body allows 1 MiB more for metadata. The overall HTTP/MCP cap is `4 × ceil(limitInBytes / 3) + 1 MiB`, to fit base64 and JSON. Adjust the body limit of your HTTPS proxy too, if there is one. The smaller limits for authentication, text, preview HTML and webhook responses do not change.

The interface reads the authenticated `GET /api/v1/media/limits`; it receives no secrets and depends on no `VITE_*` variable. Attachments and recording stay unavailable until that request finishes, and a failure never silently assumes 25 MiB. A WhatsApp download whose declared size is over the limit is refused before it starts, and a transfer that goes past the limit is stopped. Lowering the value does not delete existing files, but downloads above the new limit are then rejected.

### Private media persistence

`MEDIA_STORAGE_ENABLED=false` is the default. Only metadata and image thumbnails are kept in the database; the file is downloaded through whatsmeow when the interface asks for it, never automatically during sync or message ingestion. An image gets its thumbnail, generated and saved in the database, the first time its file is requested. The full file is not stored. While storage is off, no S3 credentials are required and no driver is created for downloads or persistence. Booleans accept only `true` or `false`.

`.env.example` explicitly turns on local storage (`MEDIA_STORAGE_ENABLED=true`). Change it to `false` if you do not want to store the files.

The driver (`fs` or `s3`), the path and the flags are validated even while persistence is off, because explicit deletions use them too. Empty S3 fields count as unset; credentials are required at startup only when S3 persistence is on. An endpoint, when set, must be a valid URL.

One intentional exception: deleting a conversation cleans up old files even while persistence is off. That operation opens the recorded storages and the configured driver to remove the conversation's prefix, orphans included. Keep the root or bucket and its credentials reachable for this cleanup. A failure leaves `mediaCleanup=pending`, with a durable retry every minute. The worker needs no new variables. Do not change the root or bucket behind an identifier while it still has files or pending cleanups.

For disk: `MEDIA_STORAGE_ENABLED=true`, `MEDIA_STORAGE_DRIVER=fs`, `MEDIA_STORAGE_PATH=./storage/media`. For S3: driver `s3`, `S3_BUCKET`, `S3_REGION`, `S3_ACCESS_KEY_ID`, `S3_SECRET_ACCESS_KEY`. `S3_ENDPOINT` is optional for AWS; a compatible provider needs its own endpoint. `S3_FORCE_PATH_STYLE` and `S3_SUPPORTS_ACL` default to `false`.

Even with persistence on, files are downloaded and saved only on the first request, not during sync. Later downloads reuse the stored file. See the [on-demand media flow](chat/media.md#persistence-thumbnails-and-downloads).

| Provider | Endpoint/region | Options |
| --- | --- | --- |
| AWS | Default endpoint, the bucket's region | Private bucket; ACL off for buckets with object ownership enforced |
| Cloudflare R2 | `https://ACCOUNT_ID.r2.cloudflarestorage.com`, region `auto` | ACL off; path-style according to the bucket's configuration |
| Supabase Storage | S3 endpoint shown in the dashboard, the project's region | S3 credentials (not anon/service-role), path-style true, ACL off; writes use `PutObject` |

Use a root or bucket dedicated to the application: while storage is on, the hourly reconciliation deletes orphan files with three-segment keys that are more than 24 hours old, and retries failures on the next run. Files use `sessionId/conversationId/messageId`, with encoded segments and no original name. Changing the path or bucket under the same identifier (`local` or `s3`) needs an operational migration. Turning storage off deletes no files and creates no backfill; reads go back to whatsmeow. Downloads follow `MEDIA_MAX_FILE_SIZE_MB` (default 25 MiB); whatsmeow's downloader does not guarantee a total time limit. For a range request, a file that comes from WhatsApp is downloaded in full first; a stored file is read only in the requested range.

## Frontend

The client uses relative URLs. In development, Vite proxies `/api` (including the WebSocket upgrade), `/admin`, `/mcp`, `/health`, `/docs` and `/openapi.json` to the local server on port 3001. In Dokploy, the whole domain points to the `app` service on port 3001. Do not set `VITE_*` variables or per-domain build arguments.

## Security

- Never commit real `.env` files.
- In development, use the root `.env`; in Dokploy, use **Environment**. Vite exposes none of the application's environment variables to the browser.
- Use strong secrets in production.
- In production, authentication cookies must use `HttpOnly` and `Secure`.
- When CORS uses credentials, the origin must be explicit; do not use `*`.

## Production secret

In production, `CLIENT_SECRET` must have at least 32 characters, at least 10 of them distinct, and no placeholders. Generate 32 random bytes (64 hexadecimal characters) with `openssl rand -hex 32`. Keep the output in your secret manager, never in Git or logs. Changing this secret affects logins and the stored keys of the [AI providers](ai-providers.md#the-stored-key). Administrator passwords and API keys are separate credentials.
