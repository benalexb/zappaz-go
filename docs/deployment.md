# Deployment

Zappaz is a static binary. In development Vite runs separately; in production the same process serves the interface and the API.

## Development

Requirements: Go, Bun, Docker and a C compiler for `go test -race`.

```bash
cp .env.example .env
(cd web && bun install --frozen-lockfile)
make dev-db
make dev
```

Before `make dev`, fill in `.env` as described in the [README setup](../README.md#local-setup).

`make dev-db` starts PostgreSQL 17 on `127.0.0.1:5432` with user, password and database `postgres`. There is no database gateway. `make dev-db-down` stops the service and keeps the volume.

`make dev` starts the API at `http://localhost:3001` and Vite at `http://localhost:5173`. The Vite proxy forwards `/api`, `/admin`, `/mcp`, `/.well-known`, `/health`, `/docs` and `/openapi.json`.

The first startup with an empty database creates the administrator from `ADMIN_EMAIL` and `ADMIN_PASSWORD`. Change the password in the interface afterwards. To recover access, set the new password, turn on `ADMIN_RESET_PASSWORD=true` and restart; then remove the flag. There is no destructive seed.

## Image

`make docker` builds the production image from `docker/Dockerfile`. The production Compose file is `docker/docker-compose.prod.yml` and the development one is `docker/docker-compose.dev.yml`. The final image is Alpine with `ffmpeg`, `ffprobe`, `poppler-utils`, `poppler-data`, certificates and the non-root user `zappaz`. The health check is `zappaz healthcheck`: `GET http://127.0.0.1:$PORT/health` with a 3-second timeout, no `curl`, and a 30-second `start_period`. It does not wait for the WhatsApp sessions, which connect [in the background](backend.md#startup-and-shutdown).

```text
APP_ENV=production
PORT=3001
MEDIA_STORAGE_PATH=/app/storage/media
```

`zappaz serve` applies the migrations before it accepts traffic. `.env` does not go into the image. Secrets come from the orchestrator's environment.

The runtime image includes `ffmpeg` and `ffprobe` because the server converts voice recordings, also for [the text of a voice message](chat/translation.md#voice-messages), makes video thumbnails and reads audio durations when it sends media. It includes `pdftotext` and `pdfinfo` from `poppler-utils` for [the text of a PDF over MCP](mcp.md#opening-photos-and-files). `poppler-data` is for Chinese, Japanese and Korean files. A server without the tools still runs, and says there that it cannot read PDF files.

## Production

Put HTTPS in front of port 3001. `APP_URL` is the public origin, with no path. `CLIENT_SECRET` signs the session cookie and the cursors; generate it with `openssl rand -hex 32`. Changing it invalidates existing logins, and users have to enter the keys of their [AI providers](ai-providers.md#the-stored-key) again, or connect again with the OpenRouter button. API keys and connected apps keep working.

The proxy must pass every path to the server unchanged, `/.well-known/oauth-protected-resource/mcp` and `/.well-known/oauth-authorization-server` included, and must keep the `WWW-Authenticate` header of the answers. ChatGPT and Claude on the web need them for [the sign-in](mcp.md#chatgpt-and-claude-on-the-web-with-a-sign-in). Changing `APP_URL` ends every connected app, because its tokens are for the old address: connect it again with the new one.

Give the proxy a read timeout of several minutes for `/mcp` and for paths that end in `/translations` or have `/transcripts/`, and at least 90 seconds for `/draft` and `/suggested-language`. The answer waits for the [AI provider](chat/translation.md#routes), which has a minute for each request, and Zappaz sends nothing before that. With a shorter timeout, the interface shows the messages as not translated. The ones that are at the provider by then still arrive over the WebSocket, and the others are not sent. A voice message always arrives, also when it was still waiting. An agent that got a 504 for a voice message over MCP asks again and gets the text.

The [download links of MCP](mcp.md#downloading-a-file) have their token in the path, under `/api/mcp/download/`. Zappaz keeps it out of its own log. The access log of a proxy has it, but the link stops working after five minutes.

The production Compose file uses PostgreSQL 17, the internal network `backend`, the external network `dokploy-network`, a volume for media and the `zappaz healthcheck` health check with a 30-second `start_period`. `APP_ENV` is `production`. `DATABASE_URL` is built from `POSTGRES_PASSWORD`.

### Building a release

There is no published image: Compose builds it from the checked out tag. In Dokploy, select the tag and set `VERSION` to it under **Environment**. The build cannot read it from Git. Without it the server calls itself `dev` in `zappaz version`, in MCP and in the `User-Agent` of outgoing requests.

Outside Dokploy, first copy `docker/.env.compose.example` to `.env` in the repository root and fill it in. The file publishes no host port, so the HTTPS proxy must be on the network `dokploy-network`.

```bash
git checkout v0.4.0
docker network inspect dokploy-network >/dev/null 2>&1 || docker network create dokploy-network
VERSION=v0.4.0 COMMIT=$(git rev-parse --short HEAD) \
  docker compose --env-file .env -f docker/docker-compose.prod.yml up -d --build
```

### Redeploying

The WhatsApp sessions reconnect by themselves after a restart or a new version. If WhatsApp refuses the first attempt, for example with HTTP 403 or 429, the server tries again by itself: up to 10 more times over 5 to 8 hours, first after a minute or so, later once an hour. The log then has `connect session`. **Connect** tries at once. After the last attempt, or when WhatsApp itself ends the connection, for example with `whatsapp connect failure` in the log, the session stays disconnected until someone connects it again. The platform may start the new container before it stops the old one, as a Dokploy application does by default: the new server waits until the old one has let go of the sessions. Do not run two installations on the same database for longer than a deployment, because the second one never gets the sessions. A copy of the database is not protected: both servers then use the same WhatsApp devices and disconnect each other.

Versions up to v0.1.0 do not take part in this. Stop the running container before you replace one of them with v0.2.0 or later, and also before you go back to v0.1.0. If both ran at the same time, restart the server once after the old one has stopped: otherwise some sessions can stay disconnected.

`DATABASE_URL` needs a direct connection or a pooler in session mode, because the server reserves the sessions with a PostgreSQL session lock.

### Docker without Compose (external database)

Outside Compose, set `DATABASE_URL` to the full URL of a PostgreSQL server the container can reach. `localhost` inside the container is the container itself.

Session cookies in production use `HttpOnly` and `Secure`. The server itself sends the CSP, `X-Frame-Options: DENY`, `nosniff` and the referrer policy. The WebSocket is on the same origin.

## Administrator recovery

`ADMIN_RESET_PASSWORD=true` with the `ADMIN_EMAIL` of an existing administrator and a new `ADMIN_PASSWORD` resets only that password. It revokes that account's logins, API keys and connected apps and keeps the WhatsApp sessions. It does not unblock an administrator whose removal failed: use another administrator's email. Remove the flag afterwards. While it is on, every restart repeats the reset.

`zappaz create-admin` creates an additional administrator and rejects an email that already exists.
