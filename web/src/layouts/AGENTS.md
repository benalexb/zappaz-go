# AGENTS.md — `src/layouts/`

Route shells: `AuthLayout` (sign-in), `DashboardLayout` (authenticated app) and `AdminLayout` (ADMIN-only routes).

## How to work

- `DashboardLayout` guards authentication by querying `sessionsAtom`; on `401`, redirect to `/sign-in` with `Navigate`.
- Layouts render `<Outlet />`, the navigation chrome and global states (loading/error). They do not implement screens or fetch data beyond what the guard needs.
- New private routes are children of the layout in `App.tsx`; public routes go under `AuthLayout`.
- Keep the states accessible (`sr-only` text, `role="alert"`).
- Avoid duplicating `SidebarProvider` or other providers: global providers live in `components/app-providers.tsx`.
