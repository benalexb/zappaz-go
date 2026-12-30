# Chat media

[← Chat](README.md)

## Upload and limits

`POST /api/v1/session/:sessionId/conversations/:conversationId/messages/media` takes a multipart body with the binary `file`, `kind` (`image`, `video`, `audio` or `document`), `clientRequestId`, and the optional `caption`, `mentions`, `voice` and `replyToMessageRecordId`. Repeat `mentions` for each [mentioned member](messages.md#mentions).

```sh
curl -X POST 'http://localhost:3001/api/v1/session/SESSION_ID/conversations/CONVERSATION_UUID/messages/media' \
  -H 'x-api-key: YOUR_KEY' \
  -F 'file=@/path/to/photo.jpg' \
  -F 'kind=image' \
  -F 'caption=Product photo' \
  -F 'clientRequestId=00000000-0000-4000-8000-000000000001'
```

Generate one `clientRequestId` per logical send. Do not set the multipart Content-Type by hand. The file and the converted output follow the server's `MEDIA_MAX_FILE_SIZE_MB` (default 25 MiB); the multipart body allows 1 MiB more for metadata (26 MiB by default). It returns HTTP 201 with `{status:'success',data:MessageDTO}`. The server's validation is the final one.

The authenticated `GET /api/v1/media/limits` returns `{status:'success',data:{maxFileSizeBytes,maxFileSizeMb}}`. The interface shares this query between the queue, the editor, recording and sending, with no `VITE_*` variable or fixed limit in the bundle. While it loads or fails, the interface accepts no files, because it does not know the limit, but still allows text messages. See [configuration and body limits](../environment.md#maximum-file-size).

`voice` is the string `true` or `false`, and `true` is accepted only for audio. It asks for a conversion, not for a push-to-talk (PTT) voice note: all chat audio uses `ptt=false`. Ordinary attachments (`voice=false`) keep their bytes and the detected MIME type.

## Audio recording

The inline recorder replaces the composer's surface. It uses `@kokonutui/ai-voice`, installed with the shadcn CLI and Bun and adapted to cancel, pause, play a preview, resume and send. The waves show the microphone through Web Audio, with no demo animation. The paused preview uses the MediaRecorder's fragments; a playback error is reported without losing the recording.

It needs permission, HTTPS or localhost, MediaRecorder and Web Audio. The browser picks Ogg/Opus, WebM/Opus or MP4. The send includes `voice=true`. Typed text is kept while you record, cancel or send, and does not become the audio's caption. A disconnection pauses the recording and blocks sending and resuming until you reconnect. Canceling, changing the session or conversation, or unmounting releases the microphone and the audio context; a pending permission does not start a recording after you cancel.

Audio does not persist between conversations or reloads, and empty files are not sent. The recorder closes only after confirmation. An unconfirmed result keeps the preview and blocks another send, to avoid duplicates. A request that the server refused (4xx) shows the reason and can be sent again.

The server needs `ffmpeg` in the PATH with `libmp3lame` (already in the Docker image; install it locally with your system's package manager). It checks the bytes and converts to mono MP3 at 48 kHz and 128 kbps, MIME `audio/mpeg`, `ptt=false`. It uses pipes with no temporary files, limits the output by `MEDIA_MAX_FILE_SIZE_MB` and times out after 30 seconds. A failed conversion returns 415, too much output 413 and a missing executable 503, all before anything is sent to WhatsApp.

## Preparing and editing attachments

Attaching opens `attachment-workspace.tsx` in place of the history and composer, keeping the header and sidebar. It accepts several non-empty files, each up to the limit the server reports (default 25 MiB). Thumbnails let you select, add and remove, and each file has its own caption. The draft becomes the caption of the first valid file. Images and videos have a local preview. A PDF shows only its first page, with React-PDF, fitted to the space available, with no inner scrolling, zoom or navigation. The header shows the PDF's name and, just below, its page count, read from the local File with no extra download and never reused from another selected file. Other documents show their name and size. Local URLs are revoked when you switch or unmount.

The edit action (**Editar**) loads `@image-ultra/react` 0.1.1 on demand, with pt-BR text and the theme's tokens. JPEG, PNG and WebP accept adjustments and cropping, corrections, filters, annotations, redaction, stickers, frames, background, resizing and a watermark. From 768 px wide, the toolbar uses icons with an accessible name and a tooltip; below that, labels.

Applying replaces only the file in the queue; the original can be restored before sending and is never modified. Closing the preparation or canceling an edit asks for confirmation. While you edit, the preparation header is hidden. Only the editor's own X cancels: it confirms the discard and returns to the preparation with the previous file. There is no duplicate bar or close button. While the editor loads, **Back** or Escape returns to the preparation without a confirmation.

Sending is sequential, with no batch endpoint. Only confirmed items leave the queue. A failure or an unconfirmed result stops it and blocks further sends until you check the history and remove the marked item. A request that the server refused (4xx) sent nothing, so its item is not marked and can be sent again. A disconnection keeps the queue while the conversation is open. Changing the session or conversation unmounts the queue and stops the next sends, without canceling a request already started. The queue does not persist between conversations or reloads.

## Persistence, thumbnails and downloads

Optional persistence uses the media storage, off by default, under `sessionId/conversationId/messageId`. Without it, the file is downloaded from WhatsApp by whatsmeow. The media's own thumbnail in the DTO comes from a `wa_message_media` column, independent of the files. Only images get one, the first time their file is downloaded; the thumbnail WhatsApp sends with the message is not copied there. Configuration: [environment](../environment.md#private-media-persistence).

Downloads of received media use whatsmeow's `DownloadToFile`. The library checks the SHA-256, decrypts, and talks only to WhatsApp's media hosts. The process writes a temporary file and stops writing if the size goes over `MEDIA_MAX_FILE_SIZE_MB` (default 25 MiB, cap 1024). If the CDN answers 403, 404 or 410, or the message came without a download path, the server asks for a re-upload once, waits up to 30 seconds for the result, stores the new path and tries the download again. The application implements no transport, decryption or MAC check of its own.

Sync, and receiving or sending messages, store only the metadata. They start no file downloads and generate no thumbnails in the background. A file is fetched only when the chat or the integration API asks for the media:

- **File system or S3:** returns the stored file when there is one. Otherwise it downloads the binary from WhatsApp and returns it. Then it saves the file to the storage in the background, with `storage_status = pending`, and after the save records the storage, the key, the `persisted_at` date and `storage_status = ready`. Later requests reuse the saved file. A large file can take as long as the storage needs, and is saved also when the client leaves meanwhile. Only an S3 service that takes nothing for 60 seconds, or that needs more than 5 minutes after the last byte, ends the save: the status is then `failed`, and the next request tries again. So does a server that stops, after 5 seconds. While 16 files are being saved, the next client waits up to 10 seconds for a place, and then gets its file without a saved copy. A stored file can take as long as the client needs; only an S3 service that sends nothing for 60 seconds, or that drops the connection again and again, ends the download.
- **No persistence:** downloads from WhatsApp and returns the bytes without saving the file; another request may need another download.
- Simultaneous requests for the same media share the download in progress. It goes on while at least one of them waits, also when the first one disconnects, and is canceled when the last one does. An image without a thumbnail gets a thumbnail when its file is fetched, even with persistence off.

The integration's JSON endpoint `/media/base64` converts to base64 only in the response; `/media/binary` returns the bytes. Files are stored in binary. Files that nobody has requested yet depend on WhatsApp still having them, and may expire before the first access.

In the interface, images, stickers and audio request their file automatically when they enter the visible area, through one queue with up to three simultaneous downloads. Audio shows a loading state until the player is ready and never plays by itself; you have to press play. Failures can be retried. This starts no downloads during sync, or for audio still outside the visible area.

`GET /api/v1/session/:sessionId/conversations/:conversationId/media/:mediaId/content` returns the binary with HTTP 200, or 206 with `Range`; an invalid range returns 416. Do not confuse it with the [integration's JSON download](../api.md#downloads-realtime-and-errors).

The download needs authentication and access to the session. The session, conversation and media IDs must belong to the same scope, even for administrators and for sessions of the same owner: swapping an internal ID for one from another session or conversation gives no access. `HEAD` and `Range` requests keep the authorization and `Cache-Control: private, no-store`. The file's path in the storage is not a public URL.

JPEG thumbnails arrive in the DTO. While an image downloads, its thumbnail is enlarged in the space reserved for the media, with a spinner in the center, so the size changes less when the full file arrives. In the conversation's bubbles, images, stickers and audio are requested when visible; videos and documents, when opened. In the summary and the side library, cards show only DTO thumbnails or icons, and full files are requested only when you open the viewer. In the all-conversations modal, images and videos are requested when their cards become visible. There are up to three simultaneous downloads, canceled when discarded, and Blob URLs are revoked on cleanup. `not_saved` is not a download failure. The global cache holds no full files in base64.

## Media listing

`GET /api/v1/session/:sessionId/conversations/:conversationId/media` accepts `limit` (1–100, default 50), `cursor` and `kind=image|video|audio|document|sticker|gallery`. `gallery` includes the audio, images, videos and documents of the session and conversation that are not deleted.

For `kind=gallery`, the query starts with the newest media, in `orderAt DESC,id DESC` order, and the cursor looks for smaller (earlier) records. The interface sorts the loaded items in ascending order, left to right. The other filters keep `orderAt ASC,id ASC`, with the cursor moving to larger values. The response includes `data`, `page:{nextCursor,hasMore}` and `count`, the total for the scope and filter without cursor or limit. Each item has the media DTO and `message`, the full DTO of its message.

Cursors are opaque and signed: keep the session, conversation and filter, do not build them yourself or reuse them across scopes, and URL-encode them.

## Gallery and contact panel

The panel queries the library on demand, with `kind=media&limit=4` for the four newest media and `kind=all&limit=1` for the single count, independent of the loaded history. Clicking a thumbnail fetches the selected message and opens the gallery, without adding isolated messages to the history.

Audio, images, videos and non-PDF documents open the conversation's gallery in a full-screen Dialog, on the clicked item. It uses `@reui/c-carousel-8` (main) and `@reui/c-carousel-4` (thumbnails), adapted in `web/src/components/chat/media-gallery*.tsx`. Arrows, thumbnails and gestures navigate and Escape closes; focus returns to the file you came from. Selecting a PDF while navigating shows its name and an **Open PDF** button, and does not open the viewer by itself. Only that button opens the dedicated viewer described below. When you close it, the gallery keeps the selected item and focus returns to the button.

The first page and the next ones use `kind=gallery&limit=24`; only the last page can have fewer items. The total shown comes from `count`, not from the thumbnails loaded. The button that loads earlier media is compact, with a history icon and a tooltip, aligned with the thumbnails; it follows `nextCursor` and shows a spinner while disabled.

`chatMediaGalleryAtom` keeps pages per session and conversation. The clicked item stays available outside the pages, and pagination neither duplicates items nor changes the selection. Only the active media downloads and renders its full file, immediately and without depending on IntersectionObserver in the portal. It reuses the bubble's Blob with its own URL; thumbnails use the DTO. Switching or closing cancels downloads and revokes URLs. Non-PDF documents offer their name and a download, with no external viewer.

While loading, the contact panel and the gallery's thumbnail strip show four square skeletons. The main preview of an image or video without a thumbnail shows a skeleton; when there is a thumbnail, it stays visible with the loading indicator. The placeholders use the current theme, respect reduced motion, and give way to the content, an error or an empty state.

### Library queries

`GET /api/v1/session/:sessionId/library` queries messages, with the same authentication and session scope as conversations. It accepts `kind=media|document|link|all` (default `media`), an optional `conversationId`, `limit` (1–100, default 50) and `cursor`.

- `media`: image and video messages with associated media. With `conversationId` (the side library and the summary), it also includes audio. Without it (the all-conversations modal), the database excludes audio, from the count and pagination too.
- `document`: document messages with associated media, PDFs included.
- `link`: messages with `hasLink = true`, even without a preview or with the link in a caption.
- `all`: the union of the categories, counting a message with media and a link only once. The contact summary uses this count, and queries four recent media separately for the thumbnails.

Without `conversationId`, the query covers the session's private conversations and visible groups; with it, the conversation is validated and the results are restricted to it. Deleted messages are not included. It returns `{ status, data, count, page }`; each item has `message` and a summary of `conversation` (`id`, `sessionId`, `displayName`, `avatarUrl`). The query downloads no files. The database does the filtering, total count and pagination, and the count and items are read together in one transaction. The order is `orderAt` and message ID, descending, with signed cursors bound to the session, conversation and category.

The existing `GET .../conversations/:conversationId/media` endpoint is also based on messages, and keeps the media items with their message and `count`. Its cursors are its own, not file IDs or creation dates. The gallery uses that endpoint with `kind=gallery`, pages from newest to oldest and shows the items in chronological order; the side and session libraries use `getChatLibrary`.

### Library interface

The modal and the side library use infinite scrolling in all three tabs: near the end of the scrollable content, they fetch the next page by cursor, with no "load more" button. They never fetch pages in parallel, stop at the end or on failure, and offer an explicit retry on error. In the modal, the media grid has only images and videos and runs flush to the sides and bottom; the header, group titles and document and link rows keep their inner spacing, with no outer frame on the Dialog. Audio stays available in the side library.

The contact details keep only the media, links and documents summary: the message count of the union and up to four recent thumbnails, audio included. Clicking the summary replaces the details with the conversation's side library; the back button returns to the details without closing the panel.

The side library has **Media**, **Documents** and **Links** tabs, a three-column grid grouped by month, and paginated loading. Audio, images and videos sit together under media and open in the existing gallery. Audio appears in the grid with its duration, and uses the chat's own audio player inside the gallery, with no automatic playback. Documents and links show the content, sender and date. Lists have skeletons, an empty state, a failure state with retry, and the thumbnails available.

The button to see media from all conversations opens a modal for the current session, not limited to the selected conversation. On mobile (below 768 px) it fills the screen, with no outer margins or rounded corners; on desktop it stays centered. The modal has the same tabs, a responsive grid with the conversation's name, and groups for today, yesterday, this week, last week and each month. Documents and links use columns for the file or link, the caption or message and the sender on desktop, stacked on mobile. URLs come from the shared safe parser, and no external previews are fetched.

Cards in the summary and the side library show only the base64 thumbnail in the DTO, and request no full files when the grid mounts or scrolls. When the thumbnail is missing or invalid, they show the media type's icon, with no spinner, permanent skeleton or download attempt. Audio and videos keep their duration. Clicking a card opens the gallery, which requests only the selected media's file through the existing `useChatMedia` flow.

In the all-conversations modal, cards use `useChatMedia` to load images and videos as they enter the visible area, within the shared limit of three simultaneous downloads. While loading and decoding, they keep the thumbnail with a loading indicator, or show a skeleton when there is none. The full image, or the video's first frame, replaces the preview when ready; videos stay paused and muted. Failures keep the thumbnail and offer a retry. Opening a ready card reuses its blob in the viewer. Closing the modal or changing the tab cancels pending downloads and revokes the local URLs. The conversation's name stays on the card.

In the links tab, the message text preview shows only its first two lines, with an ellipsis when there is more, in both the side library and the modal. Line breaks and formatting are kept, and the message's original content is not truncated. URLs stay clickable in the link column; the text preview creates no hidden links outside its two visible lines. The documents tab does not have this limit.

In the modal, the link's title takes a single line with an ellipsis. The full title is in the native tooltip, and the anchor's target is unchanged. The message preview is still limited to two lines.

Selecting audio, an image, a video or a document opens the existing gallery or viewer with the item's session and conversation. The audio player reuses the blob the gallery has already loaded, with no second request, and unmounts when you move to other media. PDFs open only on an explicit click on the document. Closing the gallery keeps the modal, the tab and the scroll position, and returns focus to the selected item. Changing tabs or opening the lists does not download documents or audio automatically. Message and media events invalidate the summary and the conversation and session libraries.

### PDF viewer

Opening a PDF from the history or the contact panel shows only that document, full screen on a dark background, with no carousel or thumbnails of other files. The header keeps the sender, name, date, download and close. Escape closes and returns focus to where you came from.

`pdf-viewer.tsx` reuses `useChatMedia` to fetch the authenticated binary, scoped to the session and conversation, or the Blob already available. Opening a PDF directly does not query the whole library. A PDF is recognized by its `application/pdf` MIME type; the `.pdf` extension counts only when the MIME type is missing or generic (`application/octet-stream`).

`pdf-document.tsx` loads `react-pdf` (PDF.js) on demand, not `@react-pdf/renderer` or an iframe. It renders scrollable pages with selectable text, links, the current page, a page field, previous and next, a zoom of 50–300% relative to the fitted width, and a fit-to-width action. Only pages near the visible area keep a canvas; placeholders hold the space of the others. The layout adapts to phones.

The worker, CMaps, standard fonts and decoders are served by the application itself, with no CDN or external viewer. Vite publishes the auxiliary resources under `/pdfjs/`, without QuickJS, which runs the scripts of a PDF: the viewer runs none. The aliases in `web/vite.config.ts` choose the legacy build of PDF.js, because the normal one needs Safari 26.2, Chrome 145 or Firefox 144. The legacy one needs `Promise.withResolvers`: Safari 17.4, Chrome 119 or Firefox 121. The document is handed to PDF.js as bytes; the download still uses the Blob URL, revoked on close. The CSP allows WebAssembly for the decoders, without allowing JavaScript eval.

Download, read and render failures offer a retry. When the worker file of PDF.js does not load, the message asks for a reload instead and does not blame the file. Password-protected PDFs tell you to download the file and open it in a compatible application; no password is requested or stored. Invalid files do not block the download in the header. When preparing a send, the first page preview uses the local File, creates no iframe and sends nothing to the server; a failure or a password does not stop you from sending the original file.

## Players and bubbles

Audio uses the Audio Player and Waveform from [audiocn](https://audiocn.dev/docs/components/audio-player), installed with shadcn and Bun (`@audiocn/audio-player`, `@audiocn/waveform`). `messages/message-audio.tsx` combines the avatar or fallback with a microphone, centered transport controls, an interactive waveform and the times. The waveform uses the same Blob as the player, with no new request. If decoding fails, it shows an accessible position bar, with no invented amplitudes. The controls keep keyboard support and pt-BR text.

The registry sources belong to the project, adapted to Vite without `'use client'`. Under `web/src/`, hooks and contexts are in `hooks/`, and providers and controls in `components/ui/`; `useAudioPlayerContext` comes from `@/hooks/use-audio-player-context`, and the optional providers from `ui/audio-context-provider.tsx` and `ui/audio-config-provider.tsx`.

Videos use [Ruixen's Video Player Pro](https://ruixen.com/r/video-player-pro), with the source in `web/src/components/ruixen/video-player-pro.tsx`, adapted to Vite, pt-BR and the project's primitives. It has translucent controls, a speed animation, playback, replay, position, volume and mute, and fullscreen. Ranges support touch and keyboard, and the arrow keys adjust the video without navigating the gallery. The speed control adapts to the width, with no artificial sounds. Errors can be recovered from, and switching or closing pauses playback.

Stickers have no bubble background, border or frame; the time and status go below, and deleted ones show the normal tombstone. Images and videos use 4 px of padding, and the media sets the width: captions, URLs and errors wrap within it. Unavailable files keep the width of their thumbnail or placeholder. The time and status appear once, in the bottom right corner over a gradient, without capturing the gallery click; captions and errors stay outside. Video playback and download are in the gallery.

Templates keep media, caption and error at the card's width, even with a small thumbnail or unavailable media. Ordinary images set the width of their own bubble; stickers and grids have their own sizing.

Four or more images without a caption, from the same sender, session, conversation and day, form a two-column grid of squares. Empty text or spaces do not count as a caption. A video, an image with a caption, text, audio, a sticker or a deleted message breaks the run. Each item keeps its ID, quote, reactions, and time and status. A click opens the item in the gallery, with a download once the file has loaded. The grouping is only visual and changes neither storage nor read markers.
