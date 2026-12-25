# AGENTS.md — `src/lib/`

Frontend utilities and infrastructure that are not components.

## How to work

- `utils.ts` exposes `cn()` (clsx + tailwind-merge); use it for conditional classes.
- `query-client.ts` is the default `QueryClient`; global cache settings live there.
- Do not import React or atoms in this folder; keep functions small, typed and free of side effects.

## Areas

### HTTP clients and authentication

- `api-client.ts` and `api-error.ts` implement the transport of the Zappaz APIs; `auth-client.ts` is our own authentication client (`@/lib/auth-client`), which uses `fetch` for `/api/auth`.
- Keep the HTTP clients and our own authentication client (`@/lib/auth-client`) in `lib/` and the domain calls in `src/services/`, following the `atom → services → backend` flow. The authentication, profile, password and user services use `authClient`; the others use the shared HTTP client.
- `API_URL` is empty: use relative paths on the same origin, without `VITE_*` variables. In development, the Vite proxy forwards HTTP and the WebSocket upgrade to the API. Do not use `fetch` directly or hardcode a host in consumers.
- Services export thin functions by domain; `src/services/types.ts` mirrors the Zappaz contracts. When a route changes, update its consumers and the matching guide: `docs/api.md` for integrations, or `docs/chat/` for the chat's contacts, conversations, labels, messages, media and realtime.
- Do not call `toast` here; that is the atoms' responsibility. Decide by `ApiError.status` or `ApiError.code`, never by the message, and show a failure with `errorText` (see [Interface text](../AGENTS.md#interface-text)).

### `utils/` — pure helpers

- Formatting and calculation helpers (date filters today), without React, state or I/O.
- `getDateRangeFromFilter` takes keys such as `today`, `yesterday` and `last-7-days`; when you add a key, update the matching filter component.
- The return value is `{ startDate, endDate, granularity }` in the format the API accepts; do not change the contract without adjusting `components/use` and the backend.
- The manual date formats are intentional; preserve the behaviour when refactoring and prefer `luxon` for new calculations.
