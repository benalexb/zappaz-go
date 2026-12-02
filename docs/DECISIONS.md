# Decisions

Choices made where the plan, the TypeScript code and the captures did not already fix the behaviour. Dates are UTC.

## 2026-12-02 — startup boolean error text (§6.1)

§6.1 says a bad boolean is `Must be true or false`. Zod, and therefore zappaz-lite, emits `Invalid option: expected one of "true"|"false"`. The accepted values are still exactly `true` and `false`. The error text matches zod so an operator comparing the two servers sees the same sentence. The TypeScript tests only assert that the variable name appears.

## 2026-12-02 — retention day limit (§6.2)

The plan names 2,932,896 days as the safe maximum. The TypeScript refine is `Number.isFinite(new Date(Date.now() - days * 86_400_000).getTime())`, which allows on the order of 1e8 days and moves with the clock. Invalid shapes (`""`, `0`, `1.5`) produce zod's union message `Invalid input`. A number that matches `^[1-9]\d*$` but falls outside the JavaScript date range produces `Must be a positive integer of days within the supported date range or off`. Go uses that same pair of messages and the same date check via `clock.Now()`.

## 2026-12-02 — config errors are aggregated (§6.1)

`parseConfig` in TypeScript stops at the first schema (`EnvSchema`, then admin, then media), and a failing object skips the `APP_URL` transform. §6.1 says to collect every problem. `config.Load` reports database, app, admin and storage issues in one `Invalid environment configuration:` line, in that order.

## 2026-12-02 — dotenv `export` prefix (§6.1)

The parser accepts an optional `export ` prefix in addition to `KEY=VALUE`, `#` comments and quotes. There is still no interpolation. Real environment variables win, including empty ones.

## 2026-12-02 — map attributes in logs (§23.3)

Go maps have no insertion order. A map logged with `slog.Any` keeps at most 100 keys after sorting the names. Slices keep the first 100 in order, which is what the TypeScript sanitizer does.

## 2026-12-02 — sqlc install

This machine has no C compiler and `sudo` needs a password, so `go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1` cannot be built. sqlc v1.31.1 is the official `sqlc_1.31.1_linux_amd64.tar.gz` release in `~/go/bin`. Same version as §25.2.

## 2026-12-02 — `make check` before the frontend exists (§25.2, M0)

`lint` and `test-web` skip the Bun steps when `web/package.json` is absent. M3 adds the frontend and those steps start running. `make check` still generates, lints Go and runs `go test -race`.

## 2026-12-02 — empty strings (§6.1)

`optionalString` in the TypeScript schema treats `""` as unset. That helper is used for the admin pair and the S3 string fields. `DATABASE_URL`, `CLIENT_SECRET`, `APP_URL`, `PORT`, `APP_ENV`, the booleans and `MEDIA_STORAGE_PATH` do not use it: an empty value is an error, not the default. `config.Load` does the same.

## 2026-12-02 — `go test -race` on this machine (§25.2)

There is no C compiler and `sudo` needs a password, so the race detector cannot be built on the host (`go: -race requires cgo`). The same `go test -race -count=1 ./...` passed inside `golang:1.27.4`, which has gcc. GitHub-hosted runners already include gcc, so the CI job is unchanged.

## 2026-12-02 — error log messages (§29 item 10)

Go logs a sanitized `message` on error values. The ported sanitizer tests therefore assert specific secret strings, not that the substring `synthetic` is absent from a message that is not itself a credential pattern. Non-secret text in the error (`load device:`) stays.
