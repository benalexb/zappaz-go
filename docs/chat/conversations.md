# Chat conversations

[← Chat](README.md)

## Model and visibility

There is one conversation per contact, group or JID in a session, with no tickets or multiple threads. Broadcast lists and channels do not appear, and neither do groups while the session has **Ignore groups** on.

The list, search, pagination and count show only private conversations and groups with at least one stored message, including one of type `unknown` or marked as deleted. Synced contacts and summaries can exist internally without appearing in the list; empty records are not deleted automatically. Optimistic, pending or failed sends do not count as confirmed history.

The database applies the "has messages" filter before the limit and cursor, together with the search. The message index by session and conversation serves the query. The detail of an empty conversation stays reachable, so you can start a message.

## Groups

A group has `isGroup: true`, no contact and no picture. `displayName` is the name of the group, or its JID until the name is known. The names are in `wa_groups`. They come from the history sync, from the events of the group, and from one list of all groups that the server asks WhatsApp for on the first connection after a start or a login. Opening a group in the interface also refreshes its name.

`GET /conversations/:conversationId/members` asks WhatsApp for the current members and needs the session enabled and connected:

```json
{"status":"success","data":[{"jid":"123456789012345@lid","phoneNumber":"5511999999999","lid":"123456789012345@lid","name":"Maria","isAdmin":false,"isMe":false}]}
```

`jid` is what a [mention](messages.md#mentions) of the member uses. `name` comes from the session's contacts, and is `null` without one; `phoneNumber` and `lid` are `null` when nobody told them to the session. The answer is 400 for a private conversation, 404 when the session is not in the group, and 409 when it is not connected.

The interface asks for the members when you open a group, and again when you type `@` and the list is older than a minute. It shows how many there are below the name. Above the first of the messages that a member sends in a row it shows who sent them, and in the conversation list it shows who sent the last message. In the open group the name is the one in the contacts, else the one the member uses in WhatsApp, else the phone number, else the number of the LID. The conversation list and the library of all conversations use only the name in WhatsApp.

The ticks of a group message never show more than **sent**, because WhatsApp reports the delivery and the reading of each member and the server keeps only the furthest one. Imported notices of the group, such as a member who joined, are not stored.

Creating a group, its settings, its members and its picture are only in the [integration API](../api.md). There is no typing indicator and no **mention everyone**.

## Opening and listing

Before each history batch is stored, the server collects the explicit phone/LID pairs from the batch's `phoneNumberToLidMappings` and from the identifiers of its conversations and messages, and uses them to link PN and LID before it creates conversations. When a batch does not have the pair, it asks whatsmeow's LID store. A failed lookup is logged and does not stop the original payload from being ingested.

After each batch, the pairs received fill in the matching contacts that have no phone number. Once the full history has finished and no batches are pending, one more pass looks up the remaining contacts that have a LID and no phone number. There is no USync reverse lookup, and histories are not merged. If another contact already has the phone number, the update is skipped and both records stay as they were. The interface receives updates after the write.

Base: `/api/v1/session/:sessionId`.

- `POST /conversations`: takes either `{contactId}` or `{phoneNumber}`, not both. Returns the conversation with 201 if created or 200 if it existed. Opening by phone number reuses or creates an internal identity without saving it to the address book or sending a message.
- `GET /conversations`: lists the visible conversations. Accepts `q` (up to 200 characters), `limit` (1–100, default 50), `cursor` and `labelId`.
- `GET /conversations/:conversationId`: a single conversation, even without history.

The search covers name (of the contact or the group), phone number and JID, not message content. The search delay is described in [contacts](contacts.md#pagination). The interface has an unread filter and a [filter by one label](labels.md#filter-and-display).

The **All**, **Unread** and **Labels** buttons use the buttons' default corner radius, which comes from the selected theme, with no fixed pill shape.

The conversations panel has a 72 px header, with its bottom divider aligned to the headers of the conversation and the contact details. The session switcher inside it follows shadcn's TeamSwitcher pattern: avatar, name and status on two lines, with no external label. The menu lists only enabled sessions, marks the selected one, and opens to the right on desktop or below on mobile. Changing the session still clears the selection, filters and panels; choosing the active session changes nothing. The `/use` page keeps its own selector.

On mobile, opening a conversation hides the global bar with the menu and user, and gives its height to the chat. The conversation header keeps a **Back to conversations** button that restores the list and the global bar. Desktop navigation and other pages do not change. The chat uses the window's dynamic height and respects the device's safe areas; the viewport asks for the content to resize when the keyboard opens, in browsers that support it.

```json
{"status":"success","data":[],"page":{"nextCursor":null,"hasMore":false}}
```

While `hasMore=true`, send `nextCursor` as `cursor`, with the same search, label and session. Cursors are opaque and signed: do not use IDs, build them yourself or reuse them with other filters or scopes. URL-encode the cursor.

A new conversation opens the composer with no history, and joins the list when the snapshot confirms its first stored message. Normal events publish only conversations with messages. Retention can publish an empty snapshot after it removes the last message, which takes the conversation off the list without deleting the record. A conversation that keeps newer messages stays on the list. The cache applies visibility after it merges snapshots.

## Local read state

`PATCH /conversations/:conversationId/read-state` takes `{read:boolean}` and returns `{status:'success',data:ConversationDTO}`. It checks the session and that the conversation is visible and has history, and works even with WhatsApp disconnected.

- `read:true`: clears the unread count and moves the read marker to the last stored message.
- `read:false`: keeps a positive count or sets it to 1 as a manual mark, and clears the marker so that reopening the conversation reads it.

It sends no receipts and changes nothing in WhatsApp. New received messages still add to the count. Marking an open conversation as unread closes its panel until you reopen it.

A conversation is marked as read automatically when you open it with unread messages, after its history loads, and when new messages arrive while it is open in a visible tab. This uses `POST /conversations/:conversationId/read` with `{lastReadMessageRecordId}`. The marker only moves forward by `(orderAt,id)` and ignores optimistic messages. Scrolling, pagination, reactions and receipts do not call `/read`, and conversations already read cause no redundant requests.

## Selection and batch actions

Right-clicking a card opens shadcn's Context Menu. Conversations also have an arrow with the same actions: select, mark as read or unread, labels, edit or save the contact, and delete. Opening the menu selects and deletes nothing. The actions are local to Zappaz.

In selection mode, cards become toggle buttons you can reach by keyboard, and a click selects without opening. The counter, close button and batch actions menu replace the filters. Search and pagination keep the selected IDs, including those outside the current search. Closing, opening the address book, changing the session or leaving the chat clears the selection.

Batch actions reuse the individual endpoints. After a partial failure, only the conversations that failed stay selected, and the interface shows the partial result. Deleting asks for confirmation; batch labels are in the [labels guide](labels.md#batch-operations).

## Permanent local deletion

`DELETE /conversations/:conversationId` permanently deletes the conversation, history, thumbnails and media, in Zappaz only. It keeps the contact, the label catalog and the chat in WhatsApp. The label links are removed by cascade. A later history sync does not bring back messages from before the deletion.

It returns `{status:'success',data:{conversationId,mediaCleanup:'complete'|'pending'}}` and publishes `chat.conversation.deleted`. Pending cleanups are retried automatically. The details panel reuses the existing delete confirmation. This is not the same as [deleting a message for everyone](messages.md#actions-and-deletion-in-whatsapp).

## Realtime

Changes to the read state and labels publish conversation snapshots once stored, with a higher revision. The cache updates the list, badges and filters. See [realtime](realtime.md) and [session cleanup](../api.md#permanent-session-deletion).
