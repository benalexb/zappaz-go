# Chat

The chat is Zappaz's private interface for talking through a WhatsApp session. Its REST contracts stay under `/api/v1/session/:sessionId`; these guides only split the documentation by domain and change neither the routes nor their permissions.

## Guides by domain

| Guide | Content |
| --- | --- |
| [Contacts](contacts.md) | Local address book, PN/LID identity, CRUD and the details panel |
| [Conversations](conversations.md) | Visibility, search, opening, pagination, read state and deletion |
| [Labels](labels.md) | Catalog, links, filters and batch operations |
| [Messages](messages.md) | History, DTOs, quotes, sending, quick messages and deletion in WhatsApp |
| [Translation](translation.md) | Reading and writing in another language, the text of voice messages, what the provider gets, storage and routes |
| [Media](media.md) | Upload, recording, thumbnails, downloads, gallery and persistence |
| [Realtime and sync](realtime.md) | Subscriptions, revisions, reconnection, progress and sync diagnostics |

The [integration API](../api.md) documents sessions, messages sent by phone number, groups, webhooks and authentication. The chat contracts also appear in Scalar at `/docs` and in `/openapi.json`, both authenticated. The interface schemas are in `web/src/lib/chat`.

## Interface and technical layout

The private `/chat` route, reached from the sidebar, uses only real sessions. With no session selected it starts empty; there is no local demo and no simulated sending. On phones, the list and the conversation alternate, with a back button. The screen uses all the available area, with no top bar of its own. The session picker sits above the **Conversations** title; the `/use` page has its own.

The side column is 320 px wide at `md` and 360 px at `lg` (`w-90`), and full width on phones. The details panel is also 360 px, next to the conversation from `xl` up, and does not grow at `2xl`.

The Zod 4 schemas and the merge by revision are in `web/src/lib/chat/`. Components by domain are in `web/src/components/chat/`, with composed bubbles in `messages/`. The page connects components and atoms. The flow is `atom → services → server`, with no direct HTTP in components. The interface's made-up fixtures are in `web/test/chat/`; the tests use a simulated transport and do not prove that WhatsApp accepts a message or that real downloads work.

The setup and general structure are in the [frontend](../frontend.md), [backend](../backend.md) and [architecture](../architecture.md) guides. Storage configuration is in [environment variables](../environment.md#private-media-persistence).
