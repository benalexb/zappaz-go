# AGENTS.md — `src/pages/`

Route entries. `App.tsx` loads the dashboard pages with `lazy()`; sign-in and 404 are imported directly.

## How to work

- A page is thin: it composes components from `components/` (or local ones in `<page>/components/`) and reads data through atoms.
- Register every new page in `src/App.tsx` (and in the sidebar when it is navigable).
- Components used by a single page live in its subfolder, not in `components/`.
- Handle loading, error and empty states in the page itself; use `Spinner`, `Skeleton` and messages that follow the language rule in `src/AGENTS.md`.
- Do not add `QueryClientProvider`, `BrowserRouter` or the theme here: providers live in `main.tsx`/`app-providers`.
- Avoid domain logic in the page; extract it to an atom, a hook or a domain component.

## `chat/`

- Keep the chat components in `src/components/chat/`, an exception to the rule about page-local components; the page only handles composition and atoms.
- Use the application background (`bg-background`) on the main chat surfaces.
- Fill the full width and height available in the dashboard, without a maximum-width container, outer margins or a card frame around the chat.
- Place the chat against the sidebar with no gap between them, and use a thin left border to separate them on desktop.
- Do not give the chat its own top bar; put the session selector at the top of the list, above the conversations title and the search.
- Mark a conversation as read when it opens and when a new message arrives while it is open; never trigger a read from scrolling, reactions or status updates.

## `session-detail/`

- The `/sessions/:sessionId` screen and its local components in `session-detail/components/`.
- `sessionId` comes from `useParams`; load the session with `getSessionByIdAtom`. Until it is ready, use `LoadingSession`; on error, offer a retry.
- The layout is a set of independent cards (settings, webhooks, message test, deletion). Credentials are managed on the API keys page, with no token card. Each card owns its state and uses session/webhook atoms.
- Components used only by this screen stay in `session-detail/components/`; promote them to `src/components/` only for real reuse.
- Forms use `react-hook-form` + Zod and submit through `updateSessionAtom`. Sensitive data uses `CopyButton` and is never logged to the console.
- Destructive actions require confirmation, cache invalidation and navigation back to `/sessions`.
