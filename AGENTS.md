# AGENTS.md

Rules for working in zappaz-go. Translated from zappaz-lite `AGENTS.md` (§2.3 of `docs/IMPLEMENTATION_PLAN.md`).

1. KISS, DRY and YAGNI. No speculative abstractions, plugin systems or configuration nobody asked for.
2. Explicit types at every boundary. Validate all external input (HTTP, WebSocket, webhooks, env, WhatsApp payloads) at the edge. No `any` / `interface{}` in public signatures except where a library forces it (protobuf `any`, JSON passthrough).
3. Never swallow errors. Wrap with `%w` and context, handle them explicitly, and log at one place. No fallbacks that hide real failures.
4. No legacy compatibility. The app is unpublished: when a contract changes, update producers, consumers, tests and docs together and delete the old path.
5. Tests for every behaviour you implement: success, failure and edge cases. Do not claim a check passed without running it.
6. Do not add a dependency when the standard library, or one already in §5 of the plan, does the job.
7. Comments explain *why*, not *what*.
8. Write code, comments, logs, tests and docs in English. User-facing text supports `en`, `pt-BR` and `es`; API, webhook, OpenAPI and MCP text is in English only. Until a screen or message is converted, its Portuguese text stays as it is.
9. A new optional capability detected with a type assertion on `Client` gets a compile-time assertion against `*meowClient` in the same commit. Do the same for a type assertion on the sink or the store, in the package that owns the production type. Fakes in tests can hide a missing method, but the build cannot.

`docs/IMPLEMENTATION_PLAN.md` is the source of truth for structure. When it and the TypeScript code disagree on behaviour, the TypeScript code wins unless §29 lists the difference. Record anything still unspecified in `docs/DECISIONS.md`.
