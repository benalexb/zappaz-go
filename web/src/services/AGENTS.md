# AGENTS.md — `src/services/`

## Pattern

- Follow the `atom → services → backend` flow; atoms own state and cache, services own the calls.
- Organize services by domain. Use `authClient` from `@/lib/auth-client` for authentication, the account and user administration; use `request` from `@/lib/api-client` for the Zappaz APIs.
- Let failures propagate to the atoms; do not use React, Jotai or `toast` in services.
- Use the same origin and the shared clients; do not duplicate the transport of our own authentication client (`@/lib/auth-client`).
