# Frontend

The frontend lives in `web/` (`src/`, `public/`, `vite.config.ts`). It is a single-page app built with Vite, React 19, React Router 7 and Tailwind CSS 4. The root `.env` belongs to the Go server. The build is embedded in the binary.

The interface is in English, Brazilian Portuguese and Spanish (see [Languages](#languages)). The guides use the English labels.

## Setup

```bash
cp .env.example .env
(cd web && bun install --frozen-lockfile)
make dev-db
make dev
```

Before `make dev`, fill in `.env` as described in the [README setup](../README.md#local-setup).

Usual local URL: `http://localhost:5173`.

## Configuration

The frontend needs no environment variables. HTTP and WebSocket use the same origin. In development, Vite proxies the API paths to port 3001, including WebSocket upgrades. In production, the Go server serves the interface and the API together: set up the HTTPS domain in Dokploy and `APP_URL` on the server. See [environment](environment.md).

## Scripts

Run these inside `web/`:

```bash
bun run dev
bun run build
bun run lint
bun run preview
```

## Languages

The interface supports `en`, `pt-BR` and `es`. The first visit uses the first supported language in the browser's list, and English when there is none. Any `pt-*` gives `pt-BR` and any `es-*` gives `es`. The picker is on the sign-in page and on the account page. It changes the text without a reload and saves the choice under the `zappaz-locale` key in `localStorage`. Like the theme, the choice belongs to the browser, not to the account, and it survives signing out.

`i18next` and `react-i18next` do the translation. The code is in `web/src/i18n/`, and the text is in `web/src/locales/<locale>/`, with one JSON file per area of the interface, plus the labels that the image editor library takes. Each locale is its own chunk, and the page downloads only the active one before the first render. The chunk also has the country names for the phone field. Zod's own messages change with the language.

The API reference at `/docs` is in English only.

When an action fails, the message depends on the `code` that the API answered. A failure without a known code, such as a lost connection, shows the text of the action that failed. The API's own message is in English and never appears on the screen. When the server rejects a field, the form marks it.

To add a string or a language, follow [`web/src/AGENTS.md`](../web/src/AGENTS.md#interface-text).

## When a file does not load

The code of each page loads when it is opened, and so does the code of the emoji picker, the image editor and the PDF views. If a file does not arrive, for example on a bad connection or because a new version replaced it, that part shows a message and a **Reload** button. The rest of the app still works, unless the file with the menu itself is missing. The app never reloads by itself.

If a file of the start fails, the page shows a message in English with a link to reload. The build adds no `modulepreload` links (`build.modulePreload` in `web/vite.config.ts`), because WebKit, the engine of Safari, keeps the failure of a preloaded file and a reload would not ask for it again.

## PWA and installation

The build generates `manifest.webmanifest`, `sw.js` and the Workbox runtime with `vite-plugin-pwa`. Install the app from the Chrome or Edge menu, or in Safari on an iPhone or iPad with **Share → Add to Home Screen**. It opens in its own window at `/`, which goes to `/sessions`, and keeps the normal login. The icon uses the favicon's mark, with 192 px and 512 px PNGs, a maskable icon and a 180 px Apple Touch Icon in `web/public/icons/`.

Service workers need HTTPS in production (localhost is allowed for tests). There is no extra environment configuration. In development (`bun run dev`) the service worker is off. To test the installation locally, use `bun run build` and `bun run preview`. The preview does not run the API, so test login and chat with the Go server serving the build, or on the published HTTPS environment.

The precache holds only the build's JS, CSS and fonts, the icons, the manifest, `web/public/offline.html`, `web/public/offline.js` and `web/public/load-error.js`. The SPA's HTML is not cached: navigations use the network and show the offline page when it fails. The offline page has the three languages in the HTML, and `offline.js` chooses one with the same rules as the app. The manifest is a single static file, in English. There is no cache of the API, authentication, conversations, contacts or media, no offline send queue and no push notifications. The service worker does not download themes that are not selected. Existing local preferences and drafts are not touched.

Updates wait for the user. A notice offers to update now, which reloads the page, or later, so the chat is never interrupted on its own. The old static cache is cleared when the new version activates. The server sends the worker and the manifest with `Cache-Control: no-cache`, so they are revalidated after a deploy. When the brand changes, regenerate the PNGs from the favicon and keep the safe area of the `maskable` icon.

The `minimatch` and `glob` overrides in `web/package.json` also feed the glob Workbox uses to find assets. A version that breaks it leaves the assets out of the precache. After you change either one, run `web/test/frontend/pwa.test.ts`, which checks that every chunk is in the worker.

## Authentication

The account page (`/account`) has independent forms for personal data and password. A password change asks for the current password, a new one with at least 8 characters, and its confirmation.

The **API keys** page (`/api-keys`) has its own menu item, a table with search by name, and creation in a modal. A key can last from 1 hour to 1 year, or never expire; the form's default is 90 days. Each key is revoked on its own, after a confirmation. The secret is shown only at creation and stays out of the query cache. The page's components are in `web/src/pages/api-keys/components/`, and `web/src/atoms/api-keys.ts` uses the services and the in-house auth client (`@/lib/auth-client`). Below the table, **Connected apps** lists the apps that signed in, with `web/src/atoms/oauth.ts`.

The account page also has the section **AI providers**, where a person connects OpenRouter, OpenAI, Anthropic or another service with an OpenAI-compatible API with their own key, tests it and chooses the one for translation and the one for voice messages. What works and what does not is in [AI providers](ai-providers.md). The components are `web/src/components/account/ai-connections.tsx` and `ai-connection-dialog.tsx`, with `web/src/atoms/ai-connections.ts`, and the suggested models are in `web/src/lib/ai-connections.ts`. The key stays out of the query cache and leaves the mutation cache when the dialog closes. **Connect with OpenRouter** leaves the page; OpenRouter comes back to `/account/openrouter` (`openrouter-return-page.tsx`), which takes the code out of the address, finishes the connection and shows the section on the account page. When the login ended in the meantime, the sign-in page goes back to that address.

`/oauth/authorize` is the page that ChatGPT or Claude opens to ask for access to a WhatsApp session. It works without a login: the sign-in form is on the page itself, and **Use another account** signs out and opens the same address again. The server checks the request; the page only shows it and opens the address in the answer. **Allow** works only after the window has had the focus for a second, so that a double click that began in another window cannot press it.

The **Users** page (`/users`) holds user administration. Its menu item and route guard are for `ADMIN` only, and the server checks authorization on its own.

Forms use React Hook Form, `zodResolver` and Zod 4. Queries and changes go through `atomWithQuery` and `atomWithMutation`; components never call HTTP directly. Updating the profile syncs the account cache and the admin list. Editing or removing a user from the admin page invalidates the authenticated identity.

The flow is `atom → services → server`: domain code in `web/src/services/`, shared clients in `web/src/lib/`. Authentication and users go through the auth client, same origin, under `/api/auth`. Passwords are hashed with argon2id.

Every other request uses Axios with `withCredentials: true`. The frontend never handles the HttpOnly cookie directly; the server creates and expires it with `Set-Cookie`. The account and admin contracts are in the [API](api.md#authentication).

## Appearance

The account page has an appearance section with themes and the light, dark and system modes. The mode uses `next-themes`. The palette is independent, and its ID is stored under the `zappaz-theme` key in `localStorage`. The preference belongs to the browser, not to the account in the database, and does not sync between devices.

A button shows the current theme and its color samples. It opens a shadcn Popover with a Command list, search by name, a mark on the current theme and an empty state. Selection works with mouse or keyboard and closes the popover. The button is disabled while the CSS is applied. Light, dark and system stay separate from it.

The static catalog is `web/public/themes/themes.json`, with `id`, `name`, `file` (the local path `/themes/<name>.css`) and `preview`. The preview has `light` and `dark`, each with four CSS colors in the order `primary`, `secondary`, `accent`, `muted`, taken from the same variables in the file. The samples appear next to the name and follow the resolved mode, system included, without loading the CSS of themes that are not selected.

The catalog has 48 options. One is the project's own default, the only one whose name the interface translates. 43 are the native themes in the [tweakcn](https://tweakcn.com/editor/theme) picker, with light and dark variants from the public registry `https://tweakcn.com/r/themes/<id>.json`; tweakcn's native "default" is listed as **Basic**. **Fallout**, **Shopify**, **Terminal** and **WhatsApp** were added locally. Personal themes saved in a tweakcn account are not imported. The files are local, so the app does not depend on tweakcn at runtime.

To add a tweakcn theme:

1. Save its CSS in `web/public/themes/` with only `:root { ... }` and `:root.dark { ... }` and the light and dark tokens. Leave out `@import`, `@custom-variant`, `@theme`, `@layer` and `@apply`: those directives stay in `web/src/global.css`, which the build processes.
2. Keep the same tokens as the other themes and add the entry to the catalog, with a unique ID and the four preview colors for each mode. Keep the `default` entry. When you change a palette, update its colors in the JSON too.
3. Publish the build as usual. Fonts named in the tokens must be available in the browser; themes do not download external fonts.

The app reads the catalog through a service, validates the IDs and paths, and restores only themes that are in it. A removed ID falls back to the default theme. The interface waits for the initial palette, so content never flashes in another theme. Each selection loads a `<link>` after the main CSS and keeps the previous theme until the new one is ready. A failure shows an error and does not replace the saved preference. The dynamic CSS is public and has no user data or secrets. The base CSS still applies if the initial load fails.

## Application realtime

The authenticated area keeps one WebSocket, shared by sessions, chat and logs. The connection modal does not poll. Global events invalidate specific queries, and live logs update the list directly. In the paginated table, events are grouped for 1 second and only the active first page is fetched again; other pages show a **New logs available** notice. See [realtime](realtime.md).

## Chat documentation

The chat's rules, endpoints and interface behavior are in the [chat index](chat/README.md), split into [contacts](chat/contacts.md), [conversations](chat/conversations.md), [labels](chat/labels.md), [messages](chat/messages.md), [translation](chat/translation.md), [media](chat/media.md) and [realtime and sync](chat/realtime.md). This guide covers only the setup and the general structure of the frontend.
