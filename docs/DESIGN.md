---
name: Zappaz
description: The existing system of the Zappaz operations interface.
colors:
  primary: "oklch(0.707 0.1891 151.2213)"
  primary-foreground: "oklch(0.2626 0.0147 166.4589)"
  background: "oklch(0.9911 0 0)"
  foreground: "oklch(0.2046 0 0)"
  border: "oklch(0.9037 0 0)"
  muted: "oklch(0.9461 0 0)"
  dark-background: "oklch(0.1822 0 0)"
  dark-card: "oklch(0.2046 0 0)"
  dark-primary: "oklch(0.6271 0.1699 149.2138)"
typography:
  title:
    fontSize: "24px"
    fontWeight: 600
    lineHeight: "32px"
  body:
    fontSize: "14px"
    lineHeight: "20px"
  label:
    fontSize: "12px"
    lineHeight: "16px"
rounded:
  md: "6px"
  lg: "8px"
  xl: "12px"
spacing:
  small: "8px"
  medium: "16px"
  large: "24px"
components:
  button-primary:
    backgroundColor: "{colors.primary}"
    textColor: "{colors.primary-foreground}"
    rounded: "{rounded.md}"
    height: "36px"
    padding: "8px 16px"
---

# Design System: Zappaz

## Overview

A description of the system already present in `web/src/global.css`, in the `web/src/components/ui/` primitives and in the authenticated layout. The chat screen extends it without adding a new identity.

**Key Characteristics:**
- Neutral surfaces in the light and dark themes.
- The product's green for actions and selection.
- Side navigation and a compact layout for operations work.

## Colors

### Themes

Themes are generated with [tweakcn](https://tweakcn.com/). Use that site to add new ones, then follow the steps in [Appearance](frontend.md#appearance).

### Primary

The product's green marks primary actions, the active navigation item and unread counts. Translucent tones of the same token distinguish selections and sent messages.

### Neutral

Background, text, surface, secondary text and border come from the semantic tokens in `web/src/global.css`. The `.dark` class replaces those roles; components do not define themes of their own.

## Typography

Page titles use the `title` role. Messages and controls use `body`. Metadata uses `label`, or the smaller sizes seen on timestamps. Numbers and times use tabular figures where needed.

The family declared in the CSS is `Outfit, sans-serif`, but nothing loads that font today. This document does not turn the rendered fallback into a new typographic decision.

## Layout

The dashboard uses the existing sidebar, and general screens have content up to 64rem wide. The chat is an exception: it takes all the available width and height, with no outer margin, width limit or card frame. List, history, header and composer use the application's own `bg-background`, with subtle dividers and inner padding on the controls. List and history scroll on their own. Below 768px, list and conversation alternate; global navigation still uses the existing mobile sidebar.

## Elevation & Depth

The chat uses tonal separation and borders, with no extra shadows. Existing primitives may use the theme's low shadows for fields and outline buttons. Visible focus reuses the `ring` token; reduced motion is handled globally.

## Shapes

Softly rounded corners, one-pixel borders and circular avatars. Buttons and fields use the existing primitives; the chat area has no outer frame or rounded corners.

## Components

- **Account:** the `/account` page in the default layout, up to 64rem wide, with independent sections for personal data, appearance and password. `bg-background` surfaces, the same as the application background, with borders, `rounded-lg` corners, and 16px padding on mobile and 24px on desktop. Fields in two columns from `sm`, one on mobile; forms sit directly on the page, with no drawer.
- **Users:** the `/users` page, for administrators only, with the existing title, description, add action, table and pagination. Creating and editing use the existing Sheet, and deleting asks for confirmation. The menu marks only the matching route, so `/use` and `/users` are not confused.
- **Buttons:** the primary, outline and ghost variants of the `Button` primitive, with visible focus and disabled states preserved.
- **Fields:** `Input` and `Textarea`, with accessible labels, semantic colors and the library's focus style.
- **Navigation:** the existing sidebar; the active item gets a primary background. Mobile navigation is not reimplemented.
- **Conversations:** clickable rows with avatar, name, truncated preview, time and unread indicator. Selection uses translucent primary.
- **Messages:** received bubbles in card, sent bubbles in translucent primary; long content wraps without widening the screen.
- **Audio:** audiocn composed in one compact row, with a circular avatar or microphone, a vertically centered play button, the waveform of the real file and the times below. Reuse the theme tokens; no native browser player.
- **Stickers:** a transparent image with no bubble, border or background; time and status sit on a small separate surface below.
- **Images and videos:** a compact frame with 4px padding; time and status in the bottom right corner over the media, with a dark gradient for contrast that does not block the video controls. Captions stay below the media.
- **Image runs:** four or more consecutive images without captions from the same sender form a two-column grid, with square previews and 4px gaps. Each item keeps its own time, status and actions.

## Do's and Don'ts

- **Do** reuse the existing semantic tokens and primitives.
- **Do** offer interface text in `en`, `pt-BR` and `es`, accessible labels included. Until a screen is converted, its Portuguese text stays as it is.
- **Don't** change the product's identity when you add a screen.
