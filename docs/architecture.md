# Architecture

Zappaz is a Go binary that serves the API, the WebSocket, MCP, the OpenAPI documentation and the React interface. WhatsApp comes in through the [whatsmeow](https://github.com/tulir/whatsmeow) library.

```mermaid
flowchart TD
    User[User] --> Frontend[React/Vite frontend]
    Frontend --> API[Go server]
    MCPClient[MCP client] -->|Streamable HTTP /mcp| API
    API --> Postgres[(PostgreSQL)]
    API --> WhatsApp[WhatsApp through whatsmeow]
    API --> Webhooks[External webhooks]
    Frontend -->|WebSocket /api/ws| API
    API -->|opt-in| Media[Private disk or S3]
```

The `whatsmeow_*` tables hold the pairing state. The rest of the product lives in the application tables, in the same PostgreSQL database and connection pool.

## Server

`zappaz serve` loads the configuration, opens the pool, applies the migrations and starts HTTP and the WebSocket at `/api/ws`. Realtime has no second process.

The server authenticates the connection, publishes events after the commit and checks access again before it delivers them. Events are not a durable replay: state comes back through HTTP queries. Thumbnails stay in the database whether or not the file is stored. Media storage is off by default; when on, it uses disk or S3.

Main responsibilities:

- authentication by cookie and API key;
- user management;
- WhatsApp session management;
- sending messages;
- webhook configuration;
- persistence in PostgreSQL;
- publishing events and logs in real time;
- MCP tools in the same process, authenticated per session.

Main packages in `internal/`:

```text
internal/
├── ai/          # connections to AI providers and requests to them
├── app/         # wiring and shutdown
├── auth/        # users, login sessions, API keys
├── chat/        # contacts, conversations, labels, messages
├── config/
├── db/          # migrations and sqlc queries
├── events/      # in-process bus
├── httpapi/     # routes, middleware, headers
├── jobs/        # periodic tasks
├── limits/      # rate limits and concurrency slots
├── logging/
├── mcpserver/   # MCP tools
├── media/       # storage, downloads, thumbnails, FFmpeg
├── openapi/     # embedded OpenAPI document
├── outbound/    # SSRF-safe HTTP client
├── realtime/    # WebSocket
├── sessions/    # session service and cleanup
├── wa/          # WhatsApp engine
├── waapi/       # message endpoints of the integration API
├── webhooks/
└── web/         # embedded SPA
```

## Frontend

The frontend lives in `web/` (`src/`, `public/`, `vite.config.ts`). The build goes to `internal/web/dist`. Then `internal/web/precompress` replaces every file that shrinks by at least 5% with a gzip copy, and the binary embeds the result. The server sends the gzip copy to clients that accept `gzip` in `Accept-Encoding` and decompresses it for the others.

Main responsibilities:

- administration interface;
- authentication by HttpOnly cookie;
- listing and operating sessions;
- viewing webhooks and logs;
- one WebSocket connection (`@/lib/realtime-socket`) in the signed-in area for invalidations, chat and logs.

Main structure:

```text
web/src/
├── atoms/
├── components/
├── hooks/
├── layouts/
├── lib/
├── pages/
├── services/
└── utils/
```

## Database

PostgreSQL 17. Migrations use goose, in `internal/db/migrations`. sqlc generates the queries in `internal/db/dbq`. There is no ORM.

`docker/docker-compose.dev.yml` starts only the local database. The production image includes `ffmpeg`, `poppler-utils` and the `zappaz healthcheck` health check.

## Frontend and backend communication

- The frontend uses relative URLs on the API origin; development uses the Vite proxy to port 3001.
- Authenticated requests use credentials/cookies.
- Live logs share the WebSocket of the signed-in area, on the API origin, with no frontend variable. See [Realtime](realtime.md).

The [integration API](api.md) contracts are separate from the [chat documentation by domain](chat/README.md): contacts, conversations, labels, messages, media and realtime/sync. The frontend and backend guides describe the technical structure and do not repeat the rules of each domain.
