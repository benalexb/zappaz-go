# AGENTS.md — `src/`

Frontend SPA (Vite + React 19 + React Router 7 + Tailwind 4). In production the Go binary embeds the build; in development it runs on Vite (5173) against the API on 3001.

## How to work

- Use the `@/` alias for internal imports (`@/components/...`, `@/lib/...`). Use relative imports only for neighbours in the same directory.
- Routes live in `App.tsx`. Dashboard pages load with `lazy()` + `Suspense`; simple screens (sign-in, 404) may be imported directly. Every new screen needs a page in `pages/`, a route in `App.tsx` and a sidebar entry when it makes sense.
- Follow the `atom → services → backend` flow: Jotai atoms in `atoms/` call the service layer in `services/`, which uses the shared clients in `lib/`. Do not call Axios directly from components or atoms.
- Build every form with React Hook Form and Zod validation through `zodResolver`; read data with `atomWithQuery` and send changes with `atomWithMutation` from `jotai-tanstack-query`.
- Compose UI from the primitives in `components/ui/`; styles use the tokens in `global.css` and `cn()`.
- Use `bg-background` on cards so they keep the application background, without the surface contrast of `bg-card`.
- Write code, comments, console messages and test titles in English. Interface text supports `en`, `pt-BR` and `es` and comes from the catalogs, as [Interface text](#interface-text) explains; until a screen is converted, its Portuguese text stays as it is. Keep the `aria-*` labels and the loading, error and empty states.
- Do not add another `package.json` or lockfile: frontend dependencies live in `web/package.json`.
- Checks: `bun run lint` and `bun run build` in `web/`.
- `'use client'` is a shadcn leftover and has no effect in Vite; do not introduce it in new files.

## Interface text

The text is in `locales/<locale>/<area>.json`. `common` holds what several areas share and is the default namespace; `ui` belongs to the primitives in `components/ui/`.

**To add a string**

1. Add the key to the same file in `en`, `pt-BR` and `es`. A test compares keys, variables and tags, and an unknown key fails `tsc`.
2. In a component, use `const { t } = useTranslation('area')`. With `useTranslation(['area', 'common'])`, write `t('key')` for the first namespace and `t('common:key')` for the other.
3. In atoms, services and other code outside React, call `t('area:key')` from `@/i18n` when the text is needed. Do not use this `t` to render: the component would not follow a language change.

**Rules**

- Never call `t` at module level: it runs before the language is loaded. Keep the key in the constant, as `navMain` in `components/layout/app-sidebar.tsx` does, and translate it in the component.
- In Zod schemas, pass a function: `z.string().min(1, { error: () => t('area:key') })`. Give a message to every check a person can fail; Zod's own ones are generic. When the language changes, `Form` validates again the top-level fields that show an error.
- Do not keep translated text in state or in an atom. Keep what happened and build the text when you render it, as `failedAppearanceAtom` does.
- Write whole sentences with placeholders (`{{name}}`), never joined fragments. Use `Trans` when the sentence contains markup.
- For a failure, use `errorText(error, t('area:key'))` from `@/lib/error-text`, or the one from `useErrorText()` in a component. It returns the translation of the API's error code, or the text you pass, which names the action that failed. Do not show `error.message`: it is technical and in English. Keep the error itself in state, not its text.
- A form that the server can reject calls `useServerIssues(form, error)`, which marks the fields in the answer.
- A new code in `internal/apperr` needs its text in `errors.json`; a test compares the two.
- For a count, use `key_one` and `key_other`, and call `t('key', { count })`. Portuguese uses the singular for 0, so add `key_zero` in every language where the count can be 0. For a formatted number, write `{{count, number}}`.
- For dates, numbers, file sizes, sorting and search, use `useFormat()` from `@/hooks/use-format`, or `formatFor(currentLocale())` outside React. Do not write a locale in the code.
- For the text of a chat message, use `messageText` or `messagePreview` from `@/lib/chat/message-text`. `message.text` alone can be an English or Portuguese placeholder that the server saved.
- When you convert a folder, add it to the `noJsxLiterals` override in `web/biome.json`. `test/i18n/hard-coded-text.test.ts` reads that list to check attributes, constants, toasts, state setters, Zod messages and module-level `t` calls too, and has its own list of the primitives in `components/ui/` that are still pending.
- Tests run in `pt-BR`. A new `*-fixture` file imports `test/support/pt-br` first, because it does not see the preload in `bunfig.toml`.

**To add a language**

1. Add it to `locales` in `i18n/locales.ts`, named in its own language. TypeScript then points to the other two lists: the loaders in `i18n/index.ts` and Zod's messages in `configure-zod.ts`.
2. Copy `locales/en/` and translate it, including the country names imported in `index.ts`.
3. Add it to `public/offline.html` and `public/offline.js`, and to the bundles in `test/i18n/catalogs.test.ts`.

## Directories

`i18n/` language detection, loading and formatting · `locales/` interface text · `atoms/` state and cache · `services/` backend calls · `components/` UI by domain · `hooks/` reusable hooks · `layouts/` route shells · `lib/` clients and utilities · `pages/` route entries · `utils/` pure helpers.
