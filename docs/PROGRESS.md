# Progress

Updated: 2026-12-02

## Milestone

M0 done. Next is M1 (database, `zappaz migrate`).

## Done

- Reference checkouts, read-only, next to this repo:
  - `../zappaz-lite` at `7a3f9b71e9cd384d8c8098319dfd8ce26d6d2718`
  - `../whatsmeow` at `189ca997a8a88e0ae1b8849164a953993a8053ea`
- Go 1.27.4 at `~/sdk/go` (not on the default `PATH`). sqlc v1.31.1 from the official tarball. golangci-lint v2.15.0. govulncheck v1.10.0.
- Bun 1.4.2, Docker, ffmpeg and ffprobe were already installed.
- Module path, pinned §5 dependencies, directory layout, config, logging, jsutil, clock, apperr, validate, `zappaz version` / `healthcheck`, architecture test, CI workflow, Makefile, env examples.

## Verified

- `go test -count=1 ./...` on the host: pass.
- `go test -race -count=1 ./...` inside `golang:1.27.4`: pass. The host has no C compiler, so the race detector cannot be built here (`sudo` needs a password). See `docs/DECISIONS.md`.
- `golangci-lint run`: 0 issues.
- `sqlc diff`: clean.
- `go list -m` matches the §5 pins.
- `zappaz version` prints the ldflags version. An unknown command exits 2.

## Pending

- Host `make check` still runs `go test -race` and stops without gcc. The other check steps (generate, lint, frontend skip) pass.
- M1 does not need a phone, S3 or a browser.

## Open questions

None that block the next milestone. Startup-text choices are in `docs/DECISIONS.md`.

## Manual steps for a human

None. Pairing a test WhatsApp account starts at M4.
