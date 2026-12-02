# Progress

Updated: 2026-12-02

## Milestone

M1 done. Next is M2 (HTTP platform and authentication).

## Done

- M0: module, config, logging, jsutil, clock, apperr, validate, `zappaz version` / `healthcheck`, architecture test, CI, Makefile.
- M1: `00001_init.sql` (goose up and down), pool, `InTx`, error mapping, advisory-lock keys, `zappaz migrate` (goose then whatsmeow), `testdb.New`, fixture builders.

## Verified

- `go test -count=1 ./...` on the host, against the compose PostgreSQL 17: pass.
- `go test -race -count=1` inside `golang:1.27.4` with `--network host`: pass, including the database tests (no skips). The host still has no C compiler, so `make test` cannot build the race runtime here. See `docs/DECISIONS.md`.
- `golangci-lint run`: 0 issues.
- `sqlc diff`: clean.
- `zappaz migrate` on an empty database creates `users` and `whatsmeow_device`. A second run is a no-op. Covered by `TestMigrateCommand` and `TestMigrateTwiceOnEmptyDatabase`.
- Goose down then up restores the app tables and leaves the whatsmeow tables in place.
- Ten parallel `testdb.New` calls get ten databases.
- Last-admin trigger: demote, ban, and delete of the only active admin return 409 `Não é possível remover o último administrador.`; a second admin can be demoted.
- Advisory-lock key hashes match PostgreSQL 17 `hashtextextended(key, 0)` for the §7.4 strings.

## TypeScript cases ported

- `test/prisma/migrations.test.ts`: the migration must define `protect_last_admin` and raise `Cannot remove the last administrator`. The Go test runs the trigger instead of matching SQL text.
- `server/src/lib/auth-policy.ts`: the 409 message `Não é possível remover o último administrador.`
- No TypeScript test locks the advisory-lock integers. The expected hashes were read from PostgreSQL 17.

## Pending

- Host `make check` still stops at `go test -race` without gcc. CI runners have gcc.
- M2 does not need a phone or S3. The browser check in M2 (`curl` sign-in, `/health`, `SIGTERM`) can be run here; a human is not required for that.

## Open questions

None that block M2. Startup-text choices are in `docs/DECISIONS.md`.

## Manual steps for a human

None. Pairing a test WhatsApp account starts at M4.
