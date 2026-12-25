# AGENTS.md — `src/`

Frontend SPA (Vite + React 19 + React Router 7 + Tailwind 4). In production the Go binary embeds the build; in development it runs on Vite (5173) against the API on 3001.

## How to work

- Use the `@/` alias for internal imports (`@/components/...`, `@/lib/...`). Use relative imports only for neighbours in the same directory.
- Routes live in `App.tsx`. Dashboard pages load with `lazy()` + `Suspense`; simple screens (sign-in, 404) may be imported directly. Every new screen needs a page in `pages/`, a route in `App.tsx` and a sidebar entry when it makes sense.
- Follow the `atom → services → backend` flow: Jotai atoms in `atoms/` call the service layer in `services/`, which uses the shared clients in `lib/`. Do not call Axios directly from components or atoms.
- Build every form with React Hook Form and Zod validation through `zodResolver`; read data with `atomWithQuery` and send changes with `atomWithMutation` from `jotai-tanstack-query`.
- Compose UI from the primitives in `components/ui/`; styles use the tokens in `global.css` and `cn()`.
- Use `bg-background` on cards so they keep the application background, without the surface contrast of `bg-card`.
- Write code, comments, console messages and test titles in English. Interface text supports `en`, `pt-BR` and `es`; until a screen is converted, its Portuguese text stays as it is. Keep the `aria-*` labels and the loading, error and empty states.
- Do not add another `package.json` or lockfile: frontend dependencies live in `web/package.json`.
- Checks: `bun run lint` and `bun run build` in `web/`.
- `'use client'` is a shadcn leftover and has no effect in Vite; do not introduce it in new files.

## Directories

`atoms/` state and cache · `services/` backend calls · `components/` UI by domain · `hooks/` reusable hooks · `layouts/` route shells · `lib/` clients and utilities · `pages/` route entries · `utils/` pure helpers.
