# AGENTS.md — `src/utils/`

Standalone frontend utilities that do not belong to the API layer.

## How to work

- Pure, typed functions, without React, global state or network calls.
- Send passwords through the API's HTTPS contract, as sign-in does; do not add another hash in the frontend. The backend validates the current password and stores the new one with argon2id.
- Keep no secrets, fixed salts or persisted password hashes here; the real password hash is made in the backend with argon2id.
- For date or formatting helpers, prefer `src/lib/utils/`.
