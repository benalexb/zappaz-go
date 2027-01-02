# AGENTS.md — `src/components/`

React components of the SPA, grouped by domain. Generic primitives live in `ui/`; the rest is product-specific.

## How to work

- Before creating something new, look for an equivalent component in `ui/` or in the domain subdirectory.
- Components consume atoms (`@/atoms/*`) and helpers (`@/lib/*`); they do not call the API directly.
- Follow the neighbouring file for exports (`default` in feature cards, modals and pages, `named` in `ui/` and `layout/`), imports and file names.
- Style only with Tailwind classes and theme tokens; combine conditional classes with `cn()`.
- Preserve accessibility: `aria-label`, visible focus, `role="alert"`/`role="status"` and `sr-only` for loading text.
- Do not move shared code here without real reuse; `pages/` may have local components in `pages/*/components/`.
- Interface text follows the language rule in `src/AGENTS.md`. Icons come from `lucide-react`.
- Checks: `bun run lint` and `bun run build` in `web/`.

## Areas

### `chat/`

- Keep the chat interface components in this folder, including those used only by the page.
- In the forms that create and edit a contact, reuse `ui/phone-input/phone-input.tsx`, the same `PhoneInput` used in `/account`.
- Open the contact information when the user clicks the avatar or name in the conversation header. Keep the panel header at the same height as the conversation header, including while editing. Edit in the side panel itself, reusing the contact form; do not offer an edit action in the menus of the contact list cards.
- With no conversation selected, make the empty state fill the whole conversation area and keep its content centred horizontally and vertically.
- Use the shadcn Context Menu, installed through the CLI with Bun, on the contact/conversation card; open the actions with a right click and keep the delete option inside that menu.
- Compose messages from parts: separate the bubble structure, the content of each type, the quote, the reactions and the metadata; do not put every type in one monolithic component.
- Follow the design of the existing message components when rendering templates and interactive messages; reuse the chat's text, media, tokens and buttons. When the user clicks a quick reply, send the option's text as a reply that quotes the original message.
- Share the WebSocket (`@/lib/realtime-socket`) of the authenticated area, managed by `src/atoms/realtime-app.ts`; components do not open connections or register one listener per message.
- In the chat, use a session switcher in the style of the shadcn TeamSwitcher, with avatar, name and status on two lines and a session menu. Put it in a header with the same height and divider as the conversation and contact detail headers, without an external "Session" label. Keep `sessions/session-select.tsx` for the `/use` page.
- Do not show tabs to switch between conversations and contacts. Open the contact list only through the new conversation button (speech bubble with +), and offer a button there to go back to the conversations.
- Show connection and synchronization updates in Sonner toasts when the state changes, with no footer in the list; keep the compact indicator in the session selector. Update stable IDs per session, keep the loading state during the sync, and remove the notices when the session changes or the user leaves the chat.
- In a group, show the sender's name above the first of the messages they send in a row, and the group icon instead of initials.
- Typing `@` in a text field of a group opens the member list, and `:` with a name opens the emoji list in any chat; reuse `use-text-menus.ts`, which has both, in every field where a person writes a message, and `composer-menu.tsx` for any list above a text field.
- Render stickers without a bubble, border or background behind the image; keep the time and status separate below.
- Render image and video messages with reduced bubble padding and the time/status over the bottom right corner of the media, without blocking the video controls.
- Let the image set the bubble width; wrap the caption and long links inside that width without widening the bubble. While loading, show the enlarged thumbnail with a centred spinner and reserve space, to reduce jumps when the full image appears. When the image is unavailable, use the width of the thumbnail or placeholder.
- Use skeletons while loading media that has no preview yet and thumbnail lists; keep the thumbnails already available, and remove the skeletons when loading finishes or fails.
- Limit the width of link preview cards and set a minimum width so they do not get too narrow; on smaller screens, respect the available space without overflowing the bubble.
- Render document messages with reduced bubble padding, as WhatsApp does; keep the time and read status inside the document card, above the buttons.
- Render contact cards to look like documents, with reduced padding and the actions below the data. Look the phone number up in the session's contacts: offer only the send message action for saved contacts, and also the save contact action for the others; hide the save action once the contact is saved.
- Group runs of more than three images/videos from the same sender in a two-column grid; keep each message's metadata, and do not mix conversations, sessions or days.
- Open images, videos and documents in a full-screen gallery for the selected conversation, with thumbnails and an option to load earlier media on demand.
- Sort the gallery chronologically from the oldest to the newest media, left to right, and keep the selected media when opening and paginating.
- On mobile, show the media library modal full screen, without outer margins or rounded corners.
- In the library modal and side panel, load the next pages by infinite scroll inside the content. In the modal, keep the media grid flush with the sides and bottom, without an outer frame.
- Keep audio, images and videos together in the media tab of the side panel, and let all three open in the existing viewer gallery. In the media grid of the all-conversations modal, show only images and videos.
- In the contact summary and side library, show only the available thumbnail, or an icon for the media type when it is missing or invalid; load the full file only when the viewer opens. In the all-conversations library modal, load images and videos when their cards become visible, replace the thumbnail with the loaded media without playing videos automatically, and reuse the blob when the viewer opens.
- In the links tab of the library, limit the message text preview to its first two lines, without changing the original text.
- In the links tab of the library modal, limit the title to one line with an ellipsis, preserving its full text.
- Open the PDF viewer only through an explicit action to open the document; moving through the gallery or selecting a thumbnail must not open it automatically.
- When a conversation opens, and after a new message is sent from the interface, scroll the history to the last message, even if the person is reading earlier messages. Keep the end visible while the initial media loads; when messages or updates merely arrive, keep the position of someone who scrolled up to read the history. The same goes for a translation or an image that changes the height of a message above.
- Use Ruixen's Video Player Pro, installed through the shadcn CLI with Bun, to play videos in the chat gallery.
- Use the Audio Player from the audiocn registry, installed through the shadcn CLI, as the base of the chat audio player; centre the play button vertically against the avatar.
- In the chat image editor, enable every Image Ultra tool; on desktop, show only the toolbar icons and show the tool name in a tooltip on hover, as car-store-template does.
- While the image editor is open, hide the outer preparation/cancel bars and keep only Image Ultra's own X.
- Present the composer as a rounded surface floating over the chat background, without a horizontal border or a background strip separating it from the history.
- Use the shadcn Tooltip on the buttons below the chat input instead of the native `title` attribute.

### `ui/` (including `ui/phone-input/`)

- shadcn primitives (`components.json`: `base-nova`, neutral base, Tailwind 4, lucide), with no business rules.
- Enable `richColors` on the Sonner Toaster so notices show their semantic colours.
- Add them through the CLI (`bunx shadcn@latest add <name>`) and adjust with `cva` + `cn()`; use `named` exports and preserve the public API.
- Do not import `@/atoms`, `@/services` or pages; data comes in through props.
- Use tokens (`bg-primary`, `text-muted-foreground`, ...) and forward `aria-*`, `disabled` and `ref`.
- `phone-input/` wraps `react-phone-number-input`: it works with `FormField`/`FormControl` and has no validation of its own (Zod stays in the form).

### `account/`

- The user's own data and password; data and mutations from `@/atoms/auth`, forms with `react-hook-form` + Zod.
- Keep personal data and password change in separate forms. Changing the password requires the current password, validated in the backend.
- For the theme selection on the account page, use a dropdown made of the shadcn Popover and Command, with search, colour swatches and an indication of the current theme; close the popover on selection and keep light/dark/system separate.
- Reuse `language-picker.tsx` wherever the language can be chosen. The names of the languages are never translated.
- The AI providers use `@/atoms/ai-connections`. The key of a provider only goes to the server: keep it out of the query and mutation caches, and do not use a password field, which makes the browser offer to save it. Keep the notice about privacy and cost next to the key.

### `users/`

- User administration; data and mutations from `@/atoms/users`, forms with `react-hook-form` + Zod.
- Keep the phone optional when creating and editing users; validate it only when filled in, and allow removing an existing phone.
- Delete through `DeleteManagedUserDialog`; feedback through `toast`; pagination through `TablePagination` from `components/logs/`.
- The screen is restricted to ADMIN: handle errors and missing permission without breaking the page.

### `auth/`

- Sign-in form with `loginAtom`; do not read, write or decode the cookie (HttpOnly cookie + `withCredentials`).
- Zod validation, a loading state and protection against double submission.
- After success, the form calls `onSignedIn`: the sign-in page goes to `/sessions`, and `/oauth/authorize` shows the request it was opened with. That page keeps the form inside itself, so no address to return to is ever read from the outside.

### `layout/`

- Authenticated shell: sidebar, user, sign-out and theme. A new route needs an item here and a route in `App.tsx`.
- Use `components/ui/sidebar` and `useIsMobile`; do not reimplement collapsing or responsiveness.
- Sign-out uses `logoutAtom` and reloads to `/sign-in`, or to the page given to it; icons need an `aria-label`.

### `sessions/`

- Session cards and modals; use `@/atoms/session` and `@/atoms/ui` (modals).
- Follow the connection and QR code through the initial query and the invalidations of the global WebSocket (`@/lib/realtime-socket`), without polling; closing the modal ends neither the socket nor the WhatsApp session.
- Status is a string from the API (`open` = connected); keep the label, colour and `aria-label` consistent with `SessionCard`.
- Keep `skeleton-cards` in sync with the grid; destructive actions ask for confirmation and invalidate the cache.

### `logs/`

- Log filters, table, detail and retry; data from `@/atoms/webhook`, filters with `react-hook-form` + Zod.
- Show JSON with `JsonPreview` and loading with `SkeletonsLogs`.
- `TablePagination` is shared with `users/`; changes affect both screens.
- Refresh the first page of logs from events at most once per second; on later pages, keep the position and show a notice that new logs are available, with an action that refreshes and returns to the first page.

### `logs/realtime/`

- The `@/atoms/realtime-logs` atom subscribes the drawer to the shared WebSocket (`@/lib/realtime-socket`); this folder only reads state and logs.
- When the real-time logs open, select the most recent log available in the list and show its details automatically.
- Never open a connection in `useEffect`; closing the drawer removes only its own subscription and keeps the global connection.
- The drawer uses `Drawer` + `useResizableDrawer`; the empty and error states have their own components; retry goes through the atom + `toast`.

### `magicui/`

- Purely presentational visual effects; no atoms, API or business rules.
- Animate with `motion/react`, take `className` through `cn()` and respect `prefers-reduced-motion`.
- Do not use continuous effects in critical flows where they hurt readability or contrast.

### `use/`

- Usage screen: session/period filters and charts; data from `getSessionHistoryAtom`.
- Use `getDateRangeFromFilter` and `SelectDateFilter`/`SelectSessionUse`; the series is transformed in `useChart`.
- Charts use `recharts` and the `--chart-*` tokens; handle loading, error and missing data.
