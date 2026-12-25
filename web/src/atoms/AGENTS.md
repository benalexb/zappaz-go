# AGENTS.md — `src/atoms/`

Global state with Jotai. Each file covers one domain (`auth`, `session`, `users`, `webhook`, `message`, `ui`, `realtime-logs`).

## How to work

- Use `atomWithQuery` / `atomWithMutation` from `jotai-tanstack-query`; `queryClientAtom` is hydrated in `components/query-client-provider.tsx`.
- Keep `retry: false` on `sessionsAtom`, which the authentication guard uses.
- Export one key object per domain (`sessionKeys`, `authKeys`) and derive each `queryKey` from it. Invalidate those same keys in the `onSuccess` of mutations.
- Use `atomFamily` for parameterized state (by session id, history filters) and pass the equality function when the parameters are an object.
- Follow the `atom → services → backend` flow: atoms orchestrate state, cache and messages; services make the calls. For authentication, the account and user management, services use our own authentication client (`@/lib/auth-client`).
- Pure UI state (open modals, drawer, selected id) goes in `ui.ts` as a simple `atom()`.
- Keep a single WebSocket (`@/lib/realtime-socket`) per tab across the whole authenticated area, managed by `realtime-app.ts` with `atomEffect`; close it on sign-out. The chat and the logs share the socket and remove only their own subscriptions when the user leaves the screen or closes the modal.
- Receive typed `app.invalidate` events after changes confirmed in the backend, including those made through the external API and WhatsApp; invalidate only the queries of the affected resource. Keep the local invalidation of mutations, and exclude only the authenticated originating connection from redundant notifications.
- Insert live logs straight into the list. Group updates to the paginated table in 1-second windows, refetching only the active first page; on other pages, keep the data and offer a way back to the first page when there are updates. Group usage and label invalidations too.
- Do not put JSX here and do not import components.
