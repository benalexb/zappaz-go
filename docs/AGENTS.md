# AGENTS.md — `docs/`

Technical documentation in Markdown and English: architecture, backend, frontend, API, environment and deployment.

## How to work

- When you change behaviour, a route, an environment variable or the deployment flow, update the matching document in the same change.
- `api.md` describes the integration API (authentication, sessions, messages by phone number, groups and webhooks). Keep paths and payloads in line with the Go handlers and `web/src/services/`.
- `chat/README.md` is the index for the chat. Document each domain in its own guide: `contacts.md`, `conversations.md`, `labels.md`, `messages.md`, `translation.md`, `media.md` and `realtime.md`. Each guide holds the rules, endpoints and payloads, interface and related events; do not repeat those contracts in `api.md`, `frontend.md` or `backend.md`.
- `frontend.md` and `backend.md` cover setup and technical structure. `realtime.md` covers the shared transport, global invalidations and logs; chat-specific events and synchronization belong in `chat/realtime.md`.
- `ai-providers.md` covers the connections to AI providers: what works and what does not, privacy, routes and errors.
- `environment.md` lists the variables. Never include real values or secrets, only examples (`change-me`).
- `architecture.md` uses Mermaid. If the structure drifts from the code, fix the text instead of creating a new document.
- Prefer editing the existing domain guide over creating another with overlapping content; link to shared contracts.
- The root README covers the overview and setup; do not repeat long instructions here.
