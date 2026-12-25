# AGENTS.md — `src/hooks/`

Reusable React hooks with no domain knowledge.

## How to work

- Name files and hooks in kebab-case/`use-*` (`use-mobile.ts` → `useIsMobile`).
- Hooks here must be generic; session or user logic belongs in `atoms/` or `components/`.
- Always clean up listeners and timers in the `useEffect` return.
- Use the reusable `useDebounce` hook from `use-debounce.ts` in search filters, with a default delay of 500 ms that the consumer can change.
- Do not make HTTP calls in hooks; expose state and let the consumer use atoms.
- Prefer a typed, stable return value to avoid unnecessary re-renders.
