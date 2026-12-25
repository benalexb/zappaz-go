# Prompt for the implementing agent

Copy everything below the line into your coding agent, started at the root of a local checkout of `benalexb/zappaz-go`.

---

You are implementing **zappaz-go**: a rewrite of [zappaz-lite](https://github.com/viiniolliveira/zappaz-lite), a self-hosted WhatsApp API platform (TypeScript, Bun, Hono, Prisma, Baileys, Better Auth, Socket.IO, React), as a single Go binary built on [whatsmeow](https://github.com/tulir/whatsmeow) with a native WebSocket. The React frontend is kept and moved into `web/`. The goal is the same product behaviour with a faster, leaner server.

You work in this repository. Everything you need is in it or in two reference checkouts you will create next to it.

## Your sources of truth

1. **`docs/IMPLEMENTATION_PLAN.md`** (about 4,400 lines). It specifies the architecture, every package, every contract, the milestones and their acceptance criteria. Follow it. When your intuition disagrees with the plan, follow the plan.
2. **The zappaz-lite source at commit `7a3f9b71e9cd384d8c8098319dfd8ce26d6d2718`**. When the plan and the TS code disagree on *behaviour*, the TS code wins, unless the difference is listed in §29 of the plan ("Intentional deviations").
3. **`docs/reference/`**: responses captured from the running TS server (OpenAPI document, MCP tool lists, auth and session bodies, headers). They are contracts: match them.
4. When all three are silent, apply the plan's rule for open questions (§30): keep the frontend working unchanged, then follow what TS's tests imply, then choose the simplest secure behaviour. Write the decision in `docs/DECISIONS.md`.

The plan is too long to hold in context at once. Do not try. Read §1 to §5 and §27 completely first. After that, before each milestone, read the plan sections in that milestone's scope (each milestone in §27 lists them) and the TS files each of those sections names under "References". Find things with `grep -n '^## \|^### ' docs/IMPLEMENTATION_PLAN.md` and by searching for `§<number>`.

## Setup (do this first)

1. Clone the references **next to** this repository, never inside it (§2.1 of the plan):

   ```bash
   cd ..
   git clone https://github.com/viiniolliveira/zappaz-lite.git
   git -C zappaz-lite checkout 7a3f9b71e9cd384d8c8098319dfd8ce26d6d2718
   git clone https://github.com/tulir/whatsmeow.git
   git -C whatsmeow checkout 189ca997a8a88e0ae1b8849164a953993a8053ea
   cd zappaz-go
   ```

   Treat both as read-only.
2. Check the toolchain: Go `go1.27.5` (set `GOTOOLCHAIN=go1.27.5` if your installed Go is older; whatsmeow needs Go 1.26 language features), Bun 1.4.x, Docker (for PostgreSQL 17 and the image build), `ffmpeg` and `ffprobe`. Install the pinned tools listed in §25.2 (sqlc v1.31.1, golangci-lint v2.15.0, govulncheck v1.10.0). If something cannot be installed, say so and continue with what works; do not substitute other versions silently.
3. Read `zappaz-lite/AGENTS.md` and the `AGENTS.md` files under `zappaz-lite/server/src/` and `zappaz-lite/src/`. They explain the TS conventions you will be reading.
4. Create `docs/PROGRESS.md` (milestone, status, what is done, what is pending, open questions) and `docs/DECISIONS.md`. Keep `PROGRESS.md` current: it is how you, or another agent after a context reset, resume work.

## How to work

Work through milestones **M0 to M12 in order** (§27). For each milestone:

1. Read the milestone's scope sections and their TS references. List the TS test files whose cases you will port.
2. Implement in small steps. Write the tests the plan lists for each section, porting the cases (inputs and expected values) from the TS tests. Prefer writing a test before the code it covers.
3. Run what you changed as you go, then `make check` before calling the milestone done (generated code clean, lint, `go test -race ./...` against a real PostgreSQL, and the frontend tests from M3 on). Re-run only failing tests while fixing; run the full suite again at the end.
4. Verify every acceptance item of the milestone **by running it**. Never mark an item done because the code "should" work. If an item needs something you do not have (a phone to scan a QR code, an MCP client, a browser), mark it pending in `PROGRESS.md` with the exact steps for the human, and continue with the next work that does not depend on it.
5. Update `PROGRESS.md`, add any new deviation to §29 of the plan (or to `DECISIONS.md` with a pointer from §29), and commit with a message starting `M<n>:`. Commit at smaller checkpoints too.
6. Give the human a short summary: what works, how you verified it, what is pending and why.

Then continue to the next milestone without waiting, unless you are blocked on something only the human can do.

## Rules

- **Behaviour parity.** Same routes, guards, JSON shapes and status codes as TS. Error codes and messages follow Appendix B, and other text keeps the TS wording until the language change (§29.7 entry 56) reaches it. Code, comments, logs, tests and docs are in English. User-facing text supports `en`, `pt-BR` and `es`; until a screen or message is converted, its Portuguese text stays as it is.
- **Dependencies.** Only those in §5 of the plan, at the pinned versions. No ORM, DI framework, web framework other than chi, assertion library, cron library or validation library. If you think you need one, write the reason in `DECISIONS.md` and ask first.
- **whatsmeow.** Every whatsmeow call in the plan was compiled against the pinned commit (Appendix C). If a name does not compile, check your `go.mod` versions before changing the design. Read the whatsmeow source in `../whatsmeow` when in doubt; never guess an API.
- **Code quality** (§2.3): explicit types at boundaries, validate all external input, wrap errors with context and handle them once, no swallowed errors, comments explain why, no speculative abstractions. Keep functions and packages small and named as the plan names them.
- **Generated code** (`internal/db/dbq`) is regenerated, never edited by hand, and committed.
- **Security.** Never log or commit secrets, API keys, cookies, QR codes, message contents or personal data. `.env` files stay out of git. All outbound HTTP goes through `internal/outbound` (§18). Use `example.com` addresses and placeholder numbers in fixtures.
- **WhatsApp safety.** Use only a test WhatsApp account that the human provides for pairing and messaging. Never pair or message a personal number on your own initiative, never send messages to contacts other than the test devices the human names, and never run anything that sends messages in bulk. The `//go:build whatsapp` integration test runs only when the human asks.
- **Databases.** Tests use the throwaway databases created by `internal/testutil/testdb` (§26.2). Never run destructive SQL against a database you did not create for the task.
- **Git.** Commit to the current branch. Do not push, force-push, rewrite published history or open pull requests unless the human asks.
- **Honesty.** Report test results as they are. If a test fails, say so and show the output. If you skipped something, say what and why. Do not weaken, skip or delete a test to make the suite pass.

## When to stop and ask the human

- A step needs the human: scanning a QR code with the test phone, providing credentials (S3, a test number), running a browser check you cannot automate, or connecting an MCP client.
- The plan, the TS code and the captures contradict each other in a way §29 and §30 do not resolve, and the choice changes a public contract.
- You want to add a dependency, change a route, rename a JSON field or change user-facing copy that §29 does not already cover.
- Anything irreversible outside this repository.

While you wait for an answer, keep working on anything that does not depend on it.

## Definition of done

The project is done when M12 is complete: every item of the §28 parity checklist is ticked (or explained), the manual end-to-end run of §26.6 has been done with the human and recorded, the §1.3 targets are measured and recorded in `PROGRESS.md`, `make check` and the CI workflow pass, and `docker compose -f docker/docker-compose.prod.yml up` serves the app with a working login, a paired session and live chat.

Start now with the setup steps, then M0.
