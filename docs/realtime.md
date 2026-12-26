# Realtime for the authenticated interface

Each tab keeps a single WebSocket at `/api/ws`, created by `realtimeAppEffectAtom` in the authenticated layout and closed when you leave it. Navigating, closing modals or leaving the chat ends neither the global connection nor the WhatsApp session. The interface uses the session cookie. Integrations send the `X-Api-Key` header. Credentials in the query string are refused with HTTP 403, and JWTs are not accepted. Never send credentials in the URL. The handshake counts as one request against the key's rate limit. The checks that the server repeats while the socket is open do not count, and a key that goes over its limit through HTTP calls keeps its open sockets. Revocation or expiry blocks new deliveries and subscriptions.

## Input limits

The budget is shared per user, across cookies and different keys of the same owner: up to five simultaneous connections, and 30 operation attempts in each 10-second window. Reconnecting does not renew it. Authenticated handshakes use this budget too. Each user can have up to four client-requested operations in flight; chat and log subscriptions, presence and sync error acknowledgements go through this control before they query the database. An unsubscribe uses an attempt but no query slot, so you can cancel a pending subscription even at maximum concurrency.

Before authentication, handshakes also have a budget per IP address, with the same resolver as HTTP: the address of the connection or, when `TRUST_PROXY=true`, an `X-Real-IP` that holds a valid IP. `Forwarded` and `X-Forwarded-For` are never used as identity. Without a resolved IP, the address budget uses the identity `unknown`. Before you turn this option on, make sure that the proxy overwrites the header and that untrusted clients cannot reach the server directly. Refused connections receive no events. The budget state is limited to 10,000 identities per process; identities without connections or pending operations expire after 60 idle seconds, cleaned on demand. These controls are local to the process, not quotas shared between replicas.

A socket can hold up to 100 session subscriptions and one log subscription. Arbitrary IDs in an unsubscribe create no persistent state on the socket. Subscription tokens are kept only while the operation is pending, and are invalidated on cancel or disconnect. The periodic recheck every 15 seconds stays active and never overlaps on the same socket. Excess is refused in the handshake or in the event's acknowledgement, without running the query.

## Closing

| Code | Meaning | Client |
| --- | --- | --- |
| 4401 | `UNAUTHORIZED`, access denied | does not reconnect by itself |
| 4429 | `RATE_LIMITED`, `retryAfterMs` 10000 | the interface tries again on its own timer |
| 4408 | no `pong` within 10 s | treats it as a timeout and reconnects |
| 4000 | credential revoked; reason `server disconnect` | the socket does not reconnect by itself |
| 1001 | process shutdown | reconnects |
| 1003 | binary frame | reconnects |
| 1008 | invalid frame | reconnects |

The server sends a `ping` every 15 s and the client answers with a `pong`. After 25 s without a `ping`, the client treats the connection as timed out. When the authenticated area sees the server disconnect reason, it opens again, and receives 4401 if the session no longer exists.

Log and global invalidation notices share the user's four work slots with the periodic recheck, without using the 30 attempts reserved for client input. Chat changes take no slot: they wait in one queue per session, for up to 5 seconds and 256 changes, and four of them are read at the same time. There is no unlimited notice queue. When the slots or a queue are full, notices can be dropped, but the connection receives an `app.resync` signal with `{ version: 1 }`, merged to at most one per second. The signal carries no IDs or private data, and a pending one is removed on disconnect. It asks for an HTTP reconciliation, not a replay of the dropped messages.

An access check that the server cannot complete, because the database failed, is not a revocation. The socket and its subscriptions stay. Meanwhile the server delivers nothing that needs a check: notices are withheld, chat actions answer `ok: false` and new subscriptions answer `INTERNAL_SERVER_ERROR`. The periodic recheck tries again every 15 seconds. The first one that works reports the access that was really lost, then sends `app.resync`, so that the interface reloads what was withheld. The server logs one error per socket, not one per notice.

When capacity or budget runs out temporarily in the handshake, or when the server cannot read the login because the database failed, the server returns `RATE_LIMITED` with `retryAfterMs: 10000`, not `UNAUTHORIZED`. Invalid authentication is still an authorization error. A temporary outage must not block reconnection permanently or delete drafts.

The interface's shared connection tries again after `RATE_LIMITED`, with a single timer and a backoff of 10, 20 and at most 30 seconds. Success, a real authentication failure or leaving the authenticated area cancels the timer. `app.resync` is checked by version and refreshes HTTP queries without a reconnection. Signals that arrive during a running query are merged into one later refresh, so the same query is not restarted again and again. The log table keeps its pagination and automatically refetches only the active first page.

## Global invalidations

The server publishes `app.invalidate` after it commits changes made by the services, including those from the external API, whatsmeow events and internal tasks. SQL run directly on the database is not watched. The QR code is a temporary state, published after it is generated.

```json
{
  "version": 1,
  "eventId": "00000000-0000-4000-8000-000000000001",
  "resource": "sessions",
  "sessionId": "SESSION_ID",
  "webhookId": null,
  "deleted": false
}
```

| Resource | Producers | Consumers |
| --- | --- | --- |
| `sessions` | Create, edit, archive and unarchive, delete, stored status and QR renewal | List, detail and modal |
| `webhooks` | Session webhook create, update and delete | The session's webhook list and settings |
| `usage` | Stored send record | The session's usage history and charts |
| `logs` | Stored webhook delivery record | The webhook's paginated table (`webhookId` filled in) |
| `conversation-labels` | Create, edit and delete of local labels | The session's label catalog, conversation lists and conversation details |
| `quick-messages` | Create, edit and delete of quick messages | The session's quick message catalog |

The query keys belong to the frontend: the server sends typed resources, not arbitrary cache commands. Delivery checks the user and the scope, so only the owner or an authorized admin receives an event. Restricted keys receive only the events of their session, never global events or those of other sessions. A successful check is reused for up to 5 seconds on the same socket.

Mutations keep their local update. While connected, the HTTP client sends `X-Realtime-Socket-Id` on writes. The server links that origin to the authenticated user and leaves only that connection out of the redundant invalidations. The origin grants no access. Other tabs receive the events. Independent WhatsApp updates and log notices go to all authorized users.

Sessions, webhooks and quick messages are grouped over 100 ms; labels, usage and logs in 1-second windows. In the log table, pages become stale, but only the active first page is refetched automatically. Later pages keep their rows and show a **New logs available** notice, whose action goes back to the first page. A running label, usage or log query is not restarted at each event: one more follows when it ends.

On reconnection, the application revalidates the data it can query; later log pages are still kept, with an offer to refresh. Events have no durable replay, so HTTP queries are the source for reconciliation.

## Chat

The chat's own subscriptions, cache, reconnection and sync are in [chat realtime](chat/realtime.md). Each domain's events are in the [contacts](chat/contacts.md#realtime), [conversations](chat/conversations.md#realtime) and [labels](chat/labels.md#realtime-and-isolation) guides.

## Live logs

There is no SSE endpoint for logs. Use `logs.subscribe` and `logs.unsubscribe` with `{ sessionId, webhookId }` and a confirmation callback. The server checks the session and that the webhook belongs to it, checks access again before it delivers each log, and cleans up listeners when you cancel the subscription or disconnect. `logs.revoked` reports lost access to the resource.

`logs.entry` carries `{ version: 1, type: "webhook-log.created", data: WebhookLog }`. The drawer receives records directly, removes duplicates by ID and keeps up to 500 items. After it confirms the subscription, it fetches up to 100 of the newest stored records in the default 30-day period and merges them with events received during the query. On opening, it selects the newest log available and shows its details. The snapshot is also fetched on reconnection; it is not an unlimited replay. The full history is still available in the paginated HTTP table.

With the drawer open, `app.resync` also asks for the 100-record snapshot, with the same deduplication, session and webhook isolation and 500-item limit. Old responses are ignored after the subscription changes or closes, and repeated signals do not create unlimited simultaneous queries. A snapshot does not replace a selection made by the user, or by a live event, during the query.

The connection modal uses an initial query and global invalidations, with no polling. The session detail returns the current `qrCodeBase64` or `null`; closing the modal does not log out.

## Integration revocation

Authorization checks the key, its scope and permissions, and whether the owner is banned. Revocation, expiry and a password change or reset close the connection at the next recheck (within 15 seconds, or when the database answers again). HTTP and MCP reject the next request.

Regression test with real authentication and PostgreSQL: `go test -count=1 ./internal/realtime/ -run TestRealtimeRevokedCredentials`. The test creates a disposable PostgreSQL, opens the WebSocket on loopback, deletes the login session and waits for the socket to close. It does not wait the 15 seconds of production, and does not replace checking your proxy. `TestRealtimeAPIKeyRevocation` does the same with an API key that is disabled, deleted or expired, or whose owner is blocked or removed. The tests in `internal/realtime/outage_test.go` make the database fail.
