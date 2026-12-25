# HTTP captures from zappaz-lite

Captured on 2026-12-01 from `viiniolliveira/zappaz-lite@7a3f9b71e9cd384d8c8098319dfd8ce26d6d2718` running locally in development mode on port 3901 (Bun, Better Auth 1.7.15), against a throwaway database. WhatsApp was not paired.

The OpenAPI document and the two MCP lists were captured again on 2026-12-25, in the same way, from the fork `benalexb/zappaz-lite@3eaffca3f00afcfd796990790b6b2d0b76b1b13a`, which adds the group message route and tool. The rest of this file is still the first capture. TS computes the date defaults of the webhook logs (`startDate`, `endDate`) at request time; the new files keep the values of the first capture, so a new capture changes only what the server changed.

**Scrubbed:** API key values and their `start` prefixes are replaced with placeholders. No cookie values are included. Ids and timestamps are from the throwaway database and carry no meaning; tests must mask them before comparing.

Related captures in this folder:

- `zappaz-lite-openapi.json`: `GET /openapi.json` as served (OpenAPI 3.1.1, 83 paths). The baseline for §21 of the plan.
- `mcp-tools-user.json` (42 tools) and `mcp-tools-session.json` (35 tools): the `result.tools` arrays of `tools/list` for the two MCP presets (§20.3).

Many more `/api/auth/*` bodies (errors included) are quoted inline in §9.4 of `docs/IMPLEMENTATION_PLAN.md`.

## Response headers

Headers of `GET /docs` with a valid session cookie. Every other response carries the same security and CORS headers; the CSP differs only in `script-src` (see §8.7 of the plan: no nonce, no CDN) and in `connect-src`, which names the WebSocket origin.

```http
HTTP/1.1 200 OK
Cache-Control: private, no-store
Pragma: no-cache
Access-Control-Allow-Credentials: true
Access-Control-Expose-Headers: Content-Length,HX-Redirect,Mcp-Session-Id,MCP-Protocol-Version,Content-Range,Content-Disposition,Accept-Ranges,Retry-After
Content-Type: text/html; charset=UTF-8
Vary: Origin
Cross-Origin-Resource-Policy: same-origin
Cross-Origin-Opener-Policy: same-origin
Referrer-Policy: strict-origin-when-cross-origin
X-Content-Type-Options: nosniff
X-DNS-Prefetch-Control: off
X-Frame-Options: DENY
X-XSS-Protection: 0
Content-Security-Policy: default-src 'self'; base-uri 'self'; object-src 'none'; frame-ancestors 'none'; form-action 'self'; script-src 'self' 'wasm-unsafe-eval' 'nonce-9JbWnUzOmGz3cVPjwBj27Q==' https://cdn.jsdelivr.net; script-src-attr 'none'; style-src 'self' 'unsafe-inline'; img-src 'self' https: data: blob:; media-src 'self' blob: data:; font-src 'self' data:; worker-src 'self' blob:; frame-src https://www.youtube.com https://www.youtube-nocookie.com; connect-src 'self' ws://localhost:3901
Origin-Agent-Cluster: ?1
X-Download-Options: noopen
X-Permitted-Cross-Domain-Policies: none
Permissions-Policy: camera=(), microphone=(self), geolocation=(), payment=(), usb=()
Date: Tue, 01 Dec 2026 23:59:20 GMT
Content-Length: 530670
```

`Cache-Control: private, no-store` and `Pragma: no-cache` come from `privateResponse` (the path is `/docs` and the request has a cookie).

## `GET /docs` page

The body is the Scalar page below, with the whole OpenAPI document inlined as `content` (elided here):

```html
<!doctype html>
<html>
  <head>
    <title>Zappaz API — Documentação</title>
    <meta charset="utf-8" />
    <meta
      name="viewport"
      content="width=device-width, initial-scale=1" />
    <meta property="csp-nonce" content="9JbWnUzOmGz3cVPjwBj27Q==" />
  </head>
  <body>
    <div id="app"></div>
    <!-- Load the Script -->
    <script src="https://cdn.jsdelivr.net/npm/@scalar/api-reference" nonce="9JbWnUzOmGz3cVPjwBj27Q=="></script>

    <!-- Initialize the Scalar API Reference -->
    <script type="text/javascript" nonce="9JbWnUzOmGz3cVPjwBj27Q==">
      Scalar.createApiReference('#app', {
        "_integration": "hono",
        "content": { …the OpenAPI document… },
        "showDeveloperTools": "never",
        "defaultHttpClient": {
          "targetKey": "shell",
          "clientKey": "curl"
        },
        "withDefaultFonts": false,
        "proxyUrl": "",
        "theme": "default"
      })
    </script>
  </body>
</html>
```

## Better Auth endpoints

### `POST /api/auth/api-key/create` → 200

Request body (shape as the frontend sends it): `{"name":"global key","metadata":{"scope":"global"}}` with the admin's cookie.

```json
{
  "configId": "default",
  "name": "global key",
  "start": "zappaz_AbCdE",
  "referenceId": "5d8b977c-75ef-43e6-b100-e4a5b0d2b806",
  "prefix": "zappaz_",
  "key": "zappaz_<64 random letters [A-Za-z]>",
  "refillInterval": null,
  "refillAmount": null,
  "lastRefillAt": null,
  "enabled": true,
  "rateLimitEnabled": true,
  "rateLimitTimeWindow": 60000,
  "rateLimitMax": 120,
  "requestCount": 0,
  "remaining": null,
  "lastRequest": null,
  "expiresAt": null,
  "createdAt": "2026-12-01T23:55:44.302Z",
  "updatedAt": "2026-12-01T23:55:44.302Z",
  "permissions": {
    "global": [
      "sessions"
    ]
  },
  "metadata": {
    "scope": "global"
  },
  "id": "58695154-4968-48a1-a8eb-caa3dda3203a"
}
```

### `GET /api/auth/api-key/list?sortBy=createdAt&sortDirection=desc` → 200

The `key` field is never listed. The second key was created with `expiresIn: 3600`.

```json
{
  "apiKeys": [
    {
      "configId": "default",
      "name": "exp key",
      "start": "zappaz_FgHiJ",
      "referenceId": "5d8b977c-75ef-43e6-b100-e4a5b0d2b806",
      "prefix": "zappaz_",
      "refillInterval": null,
      "refillAmount": null,
      "lastRefillAt": null,
      "enabled": true,
      "rateLimitEnabled": true,
      "rateLimitTimeWindow": 60000,
      "rateLimitMax": 120,
      "requestCount": 0,
      "remaining": null,
      "lastRequest": null,
      "expiresAt": "2026-12-02T00:55:44.343Z",
      "createdAt": "2026-12-01T23:55:44.343Z",
      "updatedAt": "2026-12-01T23:55:44.343Z",
      "permissions": {
        "global": [
          "sessions"
        ]
      },
      "metadata": {
        "scope": "global"
      },
      "id": "d626f6f7-2b48-44cc-8a34-34d389f77138"
    },
    {
      "configId": "default",
      "name": "global key",
      "start": "zappaz_AbCdE",
      "referenceId": "5d8b977c-75ef-43e6-b100-e4a5b0d2b806",
      "prefix": "zappaz_",
      "refillInterval": null,
      "refillAmount": null,
      "lastRefillAt": null,
      "enabled": true,
      "rateLimitEnabled": true,
      "rateLimitTimeWindow": 60000,
      "rateLimitMax": 120,
      "requestCount": 0,
      "remaining": null,
      "lastRequest": null,
      "expiresAt": null,
      "createdAt": "2026-12-01T23:55:44.302Z",
      "updatedAt": "2026-12-01T23:55:44.302Z",
      "permissions": {
        "global": [
          "sessions"
        ]
      },
      "metadata": {
        "scope": "global"
      },
      "id": "58695154-4968-48a1-a8eb-caa3dda3203a"
    }
  ],
  "total": 2
}
```

### `POST /api/auth/admin/create-user` → 200

Request body (shape as the frontend sends it): `{"email":"user1@example.com","password":"…","name":"Maria","role":"USER","data":{"lastName":"Silva","phone":"5511999999999"}}`.

```json
{
  "user": {
    "name": "Maria",
    "email": "user1@example.com",
    "emailVerified": false,
    "image": null,
    "createdAt": "2026-12-01T23:56:03.100Z",
    "updatedAt": "2026-12-01T23:56:03.100Z",
    "role": "USER",
    "banned": false,
    "banReason": null,
    "banExpires": null,
    "lastName": "Silva",
    "phone": "5511999999999",
    "id": "249bd36a-346b-428f-9abf-65c3d21c17b5"
  }
}
```

### `GET /api/auth/admin/list-users?limit=100&offset=0` → 200

`offset` is omitted from the response because it is 0 (§9.4).

```json
{
  "users": [
    {
      "name": "Maria",
      "email": "user1@example.com",
      "emailVerified": false,
      "image": null,
      "createdAt": "2026-12-01T23:56:03.100Z",
      "updatedAt": "2026-12-01T23:56:03.100Z",
      "role": "USER",
      "banned": false,
      "banReason": null,
      "banExpires": null,
      "lastName": "Silva",
      "phone": "5511999999999",
      "id": "249bd36a-346b-428f-9abf-65c3d21c17b5"
    },
    {
      "name": "Admin",
      "email": "admin@example.com",
      "emailVerified": false,
      "image": null,
      "createdAt": "2026-12-01T23:55:15.949Z",
      "updatedAt": "2026-12-01T23:55:15.949Z",
      "role": "ADMIN",
      "banned": false,
      "banReason": null,
      "banExpires": null,
      "lastName": "Zappaz",
      "phone": null,
      "id": "5d8b977c-75ef-43e6-b100-e4a5b0d2b806"
    }
  ],
  "total": 2,
  "limit": 100
}
```

## Sessions

### `GET /api/v1/session/{sessionId}` → 200

A session that was created, never paired, and disabled.

```json
{
  "id": "783c5324-fe00-4ed3-8211-6d19c8ad7c30",
  "status": "close",
  "disconnectedAt": "2026-12-01T23:58:49.841Z",
  "connectedAt": null,
  "jid": null,
  "enabled": false,
  "userId": "5d8b977c-75ef-43e6-b100-e4a5b0d2b806",
  "profilePictureUrl": null,
  "displayName": "Teste",
  "archived": false,
  "config": {
    "syncFullHistory": false,
    "markOnlineOnConnect": false,
    "ignoreGroups": false,
    "clientConnectionName": "ZappaZ",
    "rejectCalls": false,
    "messageOnCall": null,
    "signatureEnabled": false,
    "signatureName": ""
  },
  "qrCodeBase64": null
}
```

## MCP

### `POST /mcp` `tools/list` → 200, `Content-Type: text/event-stream`

Request headers: `x-api-key`, `x-zappaz-preset: user`, `Accept: application/json, text/event-stream`. Body: `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`. The response is a single SSE `message` event (the tool array is elided; see `mcp-tools-user.json`):

```text
event: message
data: {"result":{"tools":[…41 tools…]},"jsonrpc":"2.0","id":2}

```

The JSON inside `data:` is one line. Note the key order: `result` first, then `jsonrpc`, then `id`. Go's encoder may order keys differently; clients do not depend on it, so the contract test compares parsed JSON.
