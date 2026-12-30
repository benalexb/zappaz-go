# AGENTS.md

Rules for working in zappaz-go. Translated from zappaz-lite `AGENTS.md` (§2.3 of `docs/IMPLEMENTATION_PLAN.md`).

1. KISS, DRY and YAGNI. No speculative abstractions, plugin systems or configuration nobody asked for.
2. Explicit types at every boundary. Validate all external input (HTTP, WebSocket, webhooks, env, WhatsApp payloads) at the edge. No `any` / `interface{}` in public signatures except where a library forces it (protobuf `any`, JSON passthrough).
3. Never swallow errors. Wrap with `%w` and context, handle them explicitly, and log at one place. No fallbacks that hide real failures.
4. No legacy compatibility. The app is unpublished: when a contract changes, update producers, consumers, tests and docs together and delete the old path.
5. New code leaves no gap in the tests. In the same pull request, every behaviour that you add or change has a test that fails without it: success, failure, edge cases, and who may do it. For a bug, first write the test that shows it. When something cannot be tested here, such as a real WhatsApp account or the key of a paid service, say so in the pull request and in `docs/DECISIONS.md`. Do not claim a check passed without running it.
6. The documentation is part of the change. In the same pull request, update every document that describes what changed (`docs/AGENTS.md` says which), the plan and `docs/DECISIONS.md` where they apply, and **Unreleased** in `CHANGELOG.md`. Write down the limits too: what does not work, and why.
7. Do not add a dependency when the standard library, or one already in §5 of the plan, does the job.
8. Comments explain *why*, not *what*.
9. Write code, comments, logs, tests and docs in English. User-facing text supports `en`, `pt-BR` and `es`; API, webhook, OpenAPI and MCP text is in English only.
10. A new optional capability detected with a type assertion on `Client` gets a compile-time assertion against `*meowClient` in the same commit. Do the same for a type assertion on the sink or the store, in the package that owns the production type. Fakes in tests can hide a missing method, but the build cannot.

`docs/IMPLEMENTATION_PLAN.md` is the source of truth for structure. When it and the TypeScript code disagree on behaviour, the TypeScript code wins unless §29 lists the difference. Record anything still unspecified in `docs/DECISIONS.md`.
