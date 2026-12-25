# Conversation labels

[← Chat](README.md)

## Rules

Labels are local to Zappaz and belong to the session. They are linked to the **conversation**, never to the contact or to WhatsApp, and a conversation can have several. Deleting a conversation removes its links and keeps the catalog and the contact; a new conversation starts with no labels. The address book is not affected.

## Endpoints and contract

Base: `/api/v1/session/:sessionId`.

| Method and route | Contract |
| --- | --- |
| `GET /conversation-labels` | `{status:'success',data:LabelDTO[]}`, ordered by name and ID. |
| `POST /conversation-labels` | Creates a label and returns it (201). |
| `PATCH /conversation-labels/:labelId` | Updates the label. |
| `DELETE /conversation-labels/:labelId` | Deletes the label and its links; keeps conversations, contacts and messages. Returns `{status:'success',data:{labelId}}`. |
| `PUT /conversations/:conversationId/labels` | Replaces the links with `{labelIds:string[]}`: up to 100 distinct IDs, and `[]` removes them all. Needs a private conversation and labels of the same session; returns `ConversationDTO`. |

Create and update both take the three fields `{name,description,color}`. The name is required, unique in the session and up to 60 characters. The description has up to 500 characters; send `""` when there is none. The color is hexadecimal, `#rrggbb`. A repeated name returns 409. `LabelDTO` also includes `id` and `sessionId`. `ConversationDTO.labelIds: string[]` is always present.

The routes use the existing session authorization and work without an active WhatsApp connection.

## Selectors and management

The selector in the header allows several labels, keeps the menu open and saves each change at once. It shows the color and name of a single label, or a count for several. The details panel shows the current labels too.

The card's menu opens a dialog to choose labels (**Escolher etiquetas**): a list with colors, checkboxes on the right, creation at the top, and cancel and confirm in the footer. Changes are saved only on confirm; cancel discards the temporary selection.

The header selector and this dialog save only what you changed: the interface reads the conversation again and applies the changes to its current links, so a link made elsewhere is kept.

The selectors offer creation and management. The form uses React Hook Form and Zod, with a name, an optional description, 16 ready-made colors and a custom color input. Label selectors use checkboxes. Deleting asks for confirmation and keeps the conversations. Buttons, modal and dropdown follow the global corner radius of the shadcn components, with no local override.

## Filter and display

`GET /conversations?labelId=UUID` filters by **one** label before pagination, combined with `q`. The filter is part of the cache key and of the cursor's scope; a cursor cannot be reused with another label.

Next to the all and unread buttons, choosing another label replaces the previous one, and **All labels** clears the filter. This filter does not appear in the address book.

Cards show passive labels: up to two compact tags on one line below the preview, with truncated names and "+N" for the rest. Hovering shows the full names. There is no dropdown and no dots in place of the tags; editing is in the header and the actions menu.

## Batch operations

The change labels action (**Alterar etiquetas**) opens a checkbox list, with no operation menu. On opening, the interface asks the server for every selected conversation, including those outside the current page or search. Each label is checked if all the conversations have it, shows a dash (partial state) if some do, or is unchecked if none do.

Checking applies the label to all; unchecking removes it from all. Only the labels you change are applied: untouched partial states and other links are kept. Cancel discards the changes; confirm is enabled only after a change. If loading fails, editing is blocked and a retry is offered, with no incomplete data aggregated.

On confirm, the interface reads each conversation again and applies the changes to its current links, one at a time, through the individual endpoint and the `atom → service → server` flow. It sends no update when the links already match. Successes update the cache. After a partial failure, only the conversations that failed stay selected, and the aggregation is loaded again for another attempt.

## Realtime and isolation

Catalog changes publish `app.invalidate` with `resource:'conversation-labels'` after the commit. Links raise the revision and publish `chat.conversation.upserted` with `labelIds`; deleting a label also publishes the conversations that lost it. The interface then refreshes the session's catalog, conversation lists and conversation details. The two dialogs that choose labels, for one conversation and for a batch, keep the choices you have not saved, except for a label that was deleted elsewhere, which leaves the list and is not sent.

Changing the session, losing access and leaving the chat clear the filters and editing surfaces. Catalog and links use the [shared WebSocket](realtime.md). Labels are not synced with WhatsApp.
