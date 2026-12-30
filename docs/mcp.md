# Built-in MCP server

The MCP server uses the official Go SDK in the same process, on port 3001, over **Streamable HTTP**. The server name is `zappaz`. There is no subprocess or additional server.

## Connection

```text
http://localhost:3001/mcp
x-api-key: YOUR_SESSION_KEY
```

An API key **restricted to one session** needs nothing else: it selects the `session` preset, whose tools act on that session alone. This is the simplest and safest setup, and the one that the examples below use.

A **global key** also needs headers that select the preset, on every call. Without them the answer is `400`.

| Tools for | Headers with a global key |
| --- | --- |
| One session (`session` preset) | `x-zappaz-preset: session` and `x-zappaz-session-id: SESSION_ID` |
| All your sessions (`user` preset) | `x-zappaz-preset: user` |

A session key also accepts the headers of the `session` preset. Send both or neither: with only one of them, the answer is `400`. A cookie is accepted in both presets with the same headers as a global key, and requires a trusted `Origin` on writes.

In the `user` preset, send `x-zappaz-preset: user` and either a global key in `x-api-key` or an authenticated cookie. Do not send the session header: the tools take `sessionId`, and additional tools manage the sessions you can access. Restricted keys do not authorize this preset. Each request checks authentication and permissions again, and the MCP server is created per request.

Send one MCP message per POST. JSON-RPC batches (arrays) return `400` before any tool runs, which avoids multiplying operations under a single HTTP admission. The endpoint accepts only POST; GET and DELETE on `/mcp` return 405, because the server keeps no sessions and has no separate SSE stream. The limits on body size, concurrent reads and read time are shared with HTTP; see the [API protections and limits](api.md#external-url-safety).

The syntax varies by client. Use the examples below, which are also in Scalar at `/docs`. In production, use HTTPS and store the key as a client secret. Configure `x-api-key` explicitly: the OAuth sign-in is only for [ChatGPT and Claude on the web](#chatgpt-and-claude-on-the-web-with-a-sign-in), and there is no dynamic client registration.

For the `user` preset, set the headers `x-zappaz-preset: user` and `x-api-key: YOUR_API_KEY`, without the session header. For example, in OpenCode v2:

```json
{
  "mcp": { "servers": { "zappaz": {
    "type": "remote",
    "url": "http://localhost:3001/mcp",
    "oauth": false,
    "headers": { "x-zappaz-preset": "user", "x-api-key": "{env:ZAPPAZ_API_KEY}" }
  } } }
}
```

## Before you configure

1. Start the application with the [README setup](../README.md#local-setup) or with Docker Compose.
2. On the **API keys** page, create a key and select your session under **Access**. Copy the key, which is shown only once.
3. Replace `YOUR_API_KEY` with the key; use `ZAPPAZ_API_KEY` in the environment of clients that support variables. For a global key, add the [headers of the preset](#connection) next to `x-api-key` in the same way.
4. Use the API origin, normally `http://localhost:3001`. In production, use `https://zappaz.example.com/mcp`, with the domain set in `APP_URL`; the Host and Origin protections are derived from it.

The examples below contain placeholders, never real credentials. Do not commit configurations with filled-in tokens. When the client allows it, use environment variables or secret storage. Client variables must be available in the editor's or CLI's process; these programs do not load the API's `.env` automatically.

## Configuration by client

- [OpenCode v2](#opencode-v2)
- [Codex CLI and IDE extension](#codex-cli-and-ide-extension)
- [Cursor](#cursor)
- [Antigravity](#antigravity)
- [VS Code](#vs-code)
- [Claude Code](#claude-code)
- [ChatGPT and Claude on the web, with a sign-in](#chatgpt-and-claude-on-the-web-with-a-sign-in)
- [Claude web and Desktop with an API key](#claude-web-and-desktop-with-a-remote-connector)
- [Claude Desktop and stdio clients](#claude-desktop-and-stdio-clients)
- [Windsurf](#windsurf)

### OpenCode v2

Add this to `opencode.json` or `opencode.jsonc` and keep your other settings. Define `ZAPPAZ_API_KEY` in the environment that starts OpenCode:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "servers": {
      "zappaz": {
        "type": "remote",
        "url": "http://localhost:3001/mcp",
        "oauth": false,
        "protocol": "auto",
        "headers": {
          "x-api-key": "{env:ZAPPAZ_API_KEY}"
        }
      }
    }
  }
}
```

For personal use in every project, the global file is `~/.config/opencode/opencode.json(c)`. Check with `opencode mcp list` or `/mcps`. OpenCode reloads the configuration when you save it, without a restart; `/reload` forces a full reload. The example uses the **v2** format (`mcp.servers`), not server names directly under `mcp`; `oauth: false` avoids an OAuth login attempt, which this server refuses for OpenCode. `protocol: "auto"` negotiates the revision supported by the v2 SDK and allows fallback to the earlier handshake. Variables use `{env:NAME}`, not `$NAME` or `${NAME}`.

### Codex CLI and IDE extension

Add the table to `~/.codex/config.toml` for personal use or to `.codex/config.toml` for a trusted project. Keep the other tables and define `ZAPPAZ_API_KEY` in the client's environment:

```toml
[mcp_servers.zappaz]
url = "http://localhost:3001/mcp"
env_http_headers = { "x-api-key" = "ZAPPAZ_API_KEY" }
```

`env_http_headers` maps the header to the variable's name. Do not write the key to the file. Headers that are not secret, such as the ones of a preset, go in `http_headers`. Check with `codex mcp list` and `/mcp`. Do not run `codex mcp login zappaz`: only ChatGPT and Claude on the web can sign in to this server with OAuth.

### Cursor

Add this to the project's `.cursor/mcp.json`, or to `~/.cursor/mcp.json` for personal use:

```json
{
  "mcpServers": {
    "zappaz": {
      "url": "http://localhost:3001/mcp",
      "headers": {
        "x-api-key": "YOUR_API_KEY"
      }
    }
  }
}
```

Open Cursor's MCP settings and check the connection status. If you put the token in a project file, keep that file out of version control.

### Antigravity

In the agent panel, open **MCP Servers → Manage MCP Servers → View raw config** and add the entry below. In this format the URL field is `serverUrl`:

```json
{
  "mcpServers": {
    "zappaz": {
      "serverUrl": "http://localhost:3001/mcp",
      "headers": {
        "x-api-key": "YOUR_API_KEY"
      }
    }
  }
}
```

This is the configuration format used in the [Python reference repository](https://github.com/ellion-agency/zappaz-mcp#configuracao-no-antigravity); menu names can vary with the client version.

### VS Code

For the VS Code workspace format, create `.vscode/mcp.json`. Define `ZAPPAZ_API_KEY` in the VS Code environment; in WSL, SSH or containers, make it available in the remote environment.

```json
{
  "servers": {
    "zappaz": {
      "type": "http",
      "url": "http://localhost:3001/mcp",
      "headers": {
        "x-api-key": "${env:ZAPPAZ_API_KEY}"
      }
    }
  }
}
```

Use **MCP: List Servers** in the Command Palette to start or check the connection. The correct type is `http`, not `remote`.

For the portable `.mcp.json` format (for example, Copilot), put the HTTP entry under `mcpServers` and use `${ZAPPAZ_API_KEY}` in the header, instead of `servers` and `${env:ZAPPAZ_API_KEY}`. Do not use `${input:...}` prompts in that format.

### Claude Code

In the terminal, register the HTTP endpoint:

```bash
claude mcp add --transport http --scope user zappaz \
  'http://localhost:3001/mcp' \
  --header 'x-api-key: ${ZAPPAZ_API_KEY}'
```

The command saves the user configuration, available in every project (`--scope local` limits it to the project; `--scope project` writes to `.mcp.json`). The single quotes keep the reference without expanding the key in the command. Do not put real credentials in the shell history. Alternatively, use `.mcp.json` with `ZAPPAZ_API_KEY` in Claude Code's environment:

```json
{
  "mcpServers": {
    "zappaz": {
      "type": "http",
      "url": "http://localhost:3001/mcp",
      "headers": {
        "x-api-key": "${ZAPPAZ_API_KEY}"
      }
    }
  }
}
```

Approve the project trust and the MCP configuration when asked. Check with `claude mcp list`, `claude mcp get zappaz` or `/mcp`. `type: "http"` is required. Claude Code expands `${ZAPPAZ_API_KEY}`. Choose either the user command or the project file, to avoid competing definitions.

### ChatGPT and Claude on the web, with a sign-in

The app opens a page of your Zappaz, where you sign in, choose **one** WhatsApp session and allow the app. No API key is needed. The address must be public, with an IPv4 address and HTTPS on port 443, and it is `APP_URL` followed by `/mcp`, for example `https://zappaz.example.com/mcp`. The **API keys** page shows it under **Connected apps**.

**Claude** (every plan; one custom connector on the Free plan)

1. Open **Customize → Connectors → Add custom connector**. On Team and Enterprise, an Owner adds it under **Organization settings → Connectors → Add → Custom**, and each member then connects with their own Zappaz account.
2. Enter the address. If the dialog asks for the authentication, choose **Sign in now** and, for the OAuth client, **Use Claude's published identity**. Leave a client ID and secret empty.
3. Select **Add**, then **Connect**. Sign in to Zappaz, choose the session and select **Allow**.
4. Turn the connector on in a chat, with the **+** button.

**ChatGPT** (Business, Enterprise and Edu; see the limits below)

1. Open **Plugins**, select the plus button and then **Add custom MCP server**.
2. Enter a name and the address, and choose **OAuth** as the authentication. If it asks for the kind of client registration, choose the client metadata document (CIMD), not dynamic registration.
3. Accept the warning and select **Create as a plugin**. Sign in to Zappaz, choose the session and select **Allow**.

Then ask: **"Use Zappaz to list my last five chats, without sending messages."**

| | With a sign-in | With an API key |
| --- | --- | --- |
| Works in | ChatGPT and Claude, on the web and in their apps | Every other client, and Claude |
| Sessions | The one you choose | One, or all of yours with a global key and its headers |
| Webhook tools | No | Yes |
| Ends | When you disconnect it, change your password, or do not use it for 30 days | When you revoke the key, change your password, or it expires |

- **Limits of the plans.** OpenAI's help page says that only the administrators and owners of a Business, Enterprise or Edu workspace can create such a plugin, on Enterprise and Edu also the members they select, and that Pro can only use tools that read. It does not name Plus.
- **Messages can carry instructions.** Anybody who writes to your number can try to make the AI send, delete or reveal something, and Zappaz cannot tell such a message apart. Keep the approval of actions turned on, and do not choose **Always allow** for tools that send or delete.
- **What the AI reads leaves your server.** It goes to OpenAI or Anthropic. When the app asks for the text of a voice message, the recording also goes to [your AI provider](#reading-a-voice-message), which charges you.
- **To disconnect,** use **Connected apps** on the **API keys** page. The app loses access at once, whatever its own settings say; only a [download link](#downloading-a-file) that it already made works for up to five minutes more, and up to two [voice messages](#reading-a-voice-message) that are being transcribed are finished. To choose another session, disconnect the app and connect it again.
- **Two connections of the same app** are two rows: two ChatGPT or Claude accounts can use one session.
- **Only these two apps can sign in.** Claude Code and the other clients show "This app cannot connect with a sign-in": give them an API key.

### Claude web and Desktop with a remote connector

This is the way with an API key, which also has the webhook tools. This flow is different from Claude Code and from Desktop's local stdio configuration. It works on every Claude plan. On Team and Enterprise, an Owner adds the connector for the organization (on Enterprise, also a member whose role manages its libraries).

1. Create an API key **restricted to one session**. Claude sends `x-api-key` for any connector, but the `x-zappaz-*` names only with Anthropic's approval, so a global key does not work here.
2. In Claude, open **Customize → Connectors → Add custom connector** (or **Organization settings → Connectors** on Team and Enterprise) and enter your public HTTPS URL, for example `https://zappaz.example.com/mcp`.
3. Enter the key. The dialog has more than one form:
   - With **API key** among the sign-in choices, select it, enter the key and choose `x-api-key` as the header that Claude sends it in.
   - Without it, select **No sign-in**, and add the header `x-api-key` with the key as its value under **Request headers** (it can be under **Advanced**).
4. Add the connector and turn it on in a chat, with the **+** button.

**No sign-in** turns off OAuth, not the authentication that Zappaz requires. Do not put the key in the URL. To change the key later, remove the connector and add it again.

Remote connectors are reached from Anthropic's infrastructure, also in Claude Desktop and Cowork: `localhost`, VPN and private addresses are not reachable just because they work on your machine. Publish over HTTPS, set `APP_URL` and adjust the firewall. On Team and Enterprise, everyone in the organization who uses the connector acts with the same key, and so in the same WhatsApp session. Desktop's local stdio configuration is not shared with claude.ai or Cowork.

### Claude Desktop and stdio clients

If your client version does not allow a remote endpoint with custom headers such as `x-api-key`, use a **local** bridge such as [`mcp-remote`](https://github.com/geelen/mcp-remote). This does not add another server to the API: it is a helper process that the client starts to convert stdio into Streamable HTTP.

In Claude Desktop, open **Settings → Developer → Edit Config** and add the entry to `claude_desktop_config.json`:

```json
{
  "mcpServers": {
    "zappaz": {
      "command": "bunx",
      "args": [
        "mcp-remote",
        "http://localhost:3001/mcp",
        "--transport",
        "http-only",
        "--protocol",
        "auto",
        "--header",
        "x-api-key:${ZAPPAZ_API_KEY}"
      ],
      "env": {
        "ZAPPAZ_API_KEY": "YOUR_API_KEY"
      }
    }
  }
}
```

The client must be able to find `bunx` in the PATH. The bridge may require Node.js. Restart Claude Desktop after you save. A file with `env` filled in contains a secret: keep it private. You can also provide `ZAPPAZ_API_KEY` through the environment and omit `env`.

Prefer the direct HTTP connection when the client supports custom headers. Do not copy the `type: "remote"` and `servers` fields between clients: their schemas are not the same.

### Windsurf

In Windsurf versions that use `~/.codeium/windsurf/mcp_config.json`, add the `mcpServers.zappaz` entry from the stdio bridge example above and reload the MCP servers. The bridge sends the required header even in versions without native authenticated HTTP configuration.

In newer versions with another configuration interface, select a **Streamable HTTP** connection and enter the URL and headers from the start of this guide, or use the stdio command option with the bridge. The location and format of the configuration vary by version.

## Testing the connection

After you connect, ask the agent: **"Use the Zappaz list_groups tool to list my groups, without sending messages."** Groups come back without participants; for a specific group, ask for `get_group_participants` with `groupId`. This query needs a connected WhatsApp; to check only the MCP catalog, use `tools/list` below.

To inspect the tools:

```bash
curl 'http://localhost:3001/mcp' \
  -H 'x-api-key: YOUR_API_KEY' \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

The SDK handles protocol negotiation, JSON-RPC and the HTTP/SSE responses. This is not the legacy SSE transport with `/sse` and `/messages` endpoints.

### Troubleshooting

| Symptom | Check |
| --- | --- |
| `400` / invalid preset or session | Use a key restricted to one session and no `x-zappaz-*` header. With a global key, send `x-zappaz-preset` and, in the `session` preset, `x-zappaz-session-id` on every request. Do not send the session header in the `user` preset, or `sessionId` in the URL. |
| `401` / access denied | Check the ID, the key and the `x-api-key` header. The scope and the owner's current permissions must authorize the session. |
| `403` | Check that `APP_URL` matches the installation's HTTPS domain. The client's Host and Origin must use that domain, except for the Origins of Claude and ChatGPT on the web; clients without an Origin still need a valid Host and authentication. A key restricted to a session also gets `403` in the `user` preset. |
| `Session not enabled` / `Session not connected` | Enable and connect the WhatsApp session in the app. MCP can list tools even while WhatsApp is offline. |
| The client tries to open an OAuth login, or Zappaz says that the app cannot connect with a sign-in | Only ChatGPT and Claude on the web can sign in. Configure the `x-api-key` header; in OpenCode, use `oauth: false`. |
| ChatGPT or Claude does not offer the sign-in | Check that the address is `APP_URL` followed by `/mcp`, and that `https://YOUR_DOMAIN/.well-known/oauth-protected-resource/mcp` answers with JSON that has the same address in `resource`. A proxy can hide it. Claude keeps this document for five minutes. |
| The app asks to sign in again | It was disconnected, or the password, `APP_URL` or the session changed. Connect it again. |
| Connection refused | Check that the API is running and the port is reachable. In cloud or container clients, `localhost` points to the client itself, not to your machine. |
| `Could not resolve host`, or another connection error, for an upload or download link | The machine of the agent cannot reach `APP_URL`. Allow the domain in the network settings of the agent. |
| HTML response or `404` | Use the API origin and the `/mcp` path, without adding `/sse` or `/messages`. Check the proxy's routing. |
| The bridge does not start | Check `bunx` in the application's PATH and the runtime requirements of `mcp-remote`. |

The Codex and OpenCode V2 instructions were checked against the official sources on **November 2, 2026**, and those for ChatGPT and Claude on the web on **December 28, 2026**, without a real connection of the sign-in yet. The examples are configuration templates, not proof of a real connection in every version of these clients. References: [OpenCode V2 MCP](https://opencode.ai/v2/docs/mcp-servers), [OpenCode V2 configuration](https://opencode.ai/v2/docs/config), [Codex MCP](https://developers.openai.com/codex/mcp/), [Claude Code MCP](https://code.claude.com/docs/en/mcp), [Claude custom connectors and request headers](https://claude.com/docs/connectors/custom/add-unlisted#authenticate-with-request-headers), [ChatGPT custom MCP servers](https://help.openai.com/en/articles/12584461-connecting-custom-mcp-servers-in-chatgpt), [Claude network requirements](https://support.claude.com/en/articles/11175166-get-started-with-custom-connectors-using-remote-mcp), [VS Code](https://code.visualstudio.com/docs/agents/reference/mcp-configuration) and [mcp-remote](https://github.com/geelen/mcp-remote).

## Tools

The `session` preset exposes 49 WhatsApp and webhook tools, and 42 for an app that signed in, without the webhook tools. The `user` preset adds seven session management tools, 56 in total; see `tools/list` for the input schemas.

| Area | MCP tools | `user` | `session` |
| --- | --- | :---: | :---: |
| Messages | `send_text_message`, `create_media_upload`, `send_image_message`, `send_video_message`, `send_audio_message`, `send_document_message`, `send_contact_message`, `send_location_message`, `delete_message`, `edit_message`, `send_reaction` | Yes | Yes |
| Chats | `list_conversations`, `list_messages`, `search_messages`, `get_message_media`, `create_media_download`, `transcribe_voice_message`, `fetch_older_messages`, `mark_conversation` | Yes | Yes |
| Labels and contacts | `list_labels`, `set_conversation_labels`, `list_contacts`, `save_contact` | Yes | Yes |
| Groups | `list_groups`, `get_group_participants`, `list_group_messages`, `create_group`, `update_group`, `add_participants`, `remove_participants`, `promote_participants`, `demote_participants`, `send_group_invite_link`, `update_group_picture` | Yes | Yes |
| WhatsApp actions | `get_display_picture`, `update_display_picture`, `update_profile_status`, `update_profile_name`, `is_on_whatsapp`, `get_about`, `block_contact`, `unblock_contact` | Yes | Yes |
| Session webhooks | `get_webhooks`, `create_webhook`, `update_webhook`, `delete_webhook` | Yes | Yes |
| Webhook logs | `get_webhook_logs`, `get_webhook_log`, `retry_webhook_log` | Yes | Yes |
| Session management | `list_sessions`, `create_session`, `get_session`, `update_session`, `delete_session`, `connect_session`, `logout_session` | Yes | No |

These names are MCP tools, not separate HTTP endpoints: all of them are called through `/mcp`. Being in the catalog does not replace the checks on authentication, access and session state.

### Argument errors

A call with wrong arguments runs nothing and returns `isError: true`. The text names each wrong argument with its full path, and says what is wrong with it:

```text
Input validation error: Invalid arguments for tool send_text_message: data.number: Invalid input: expected string, received undefined, data.mentions.1: Invalid input: expected string, received number, Unrecognized key: "extra"
```

- `data.mentions.1` is the second item of `mentions`, inside `data`. `received undefined` means that the argument is missing.
- An unknown key has the path of the object that holds it, or none at the top level. Outside the top level, most objects ignore unknown keys.
- The text lists at most 20 problems and ends with `, and more` when there are others. One problem names at most 20 unknown keys, followed by how many more there are, and a name longer than 100 characters is cut and ends with `…`.
- The values you sent never appear in the text; the names of unknown keys and webhook headers do.
- Some rules are not in the input schema, for example that a URL must be public or that the `source` of `update_display_picture` must be base64 or a permitted URL. They are checked after the ones that are, so fixing one error can show another.
- Access to the session, and its connection when the tool needs one, are checked before the other arguments. `Access denied` or `Session not connected` can therefore hide an argument error. Without a usable `sessionId` there is nothing to check first, and the text lists its problem with the others.

Arguments that take a whole number accept any JSON form of it: `50`, `50.0` and `5e1` are the same. `50.5` is refused.

### Reading chats

`list_conversations` and `list_messages` read the chats that Zappaz has stored, one-to-one and groups. An agent can answer "what did Ana write to me today?" with three calls: find the chat, read it, and answer with a quote.

1. `list_conversations` with `{"query":"Ana"}` lists the chats that match, the most recently active first. `query` is a part of the name, the phone number or the JID, and does not search the messages. A whole phone number needs its country code, and can be written with `+`, spaces, dashes and parentheses. A Brazilian, Mexican or Argentine number is also found by [its other form](api.md#recipients-without-whatsapp). Without `query` it lists all chats. `labelId` keeps only the chats with one label. The other arguments are `limit` (1–100, default 50) and `cursor`, the `page.nextCursor` of the last result.

   ```json
   {"data":[{"conversationId":"01900000-0000-7000-8000-000000000001","name":"Ana Souza","phoneNumber":"5511988887777","jid":"5511988887777@s.whatsapp.net","isGroup":false,"unreadCount":1,"lastActivityAt":"2026-12-28T10:02:00.000Z","contactId":"01900000-0000-7000-8000-000000000002","labelIds":["01900000-0000-7000-8000-000000000003"],"lastMessage":{"messageId":"3EB0A1","time":"2026-12-28T10:02:00.000Z","fromMe":false,"senderName":"Ana","senderJid":"5511988887777@s.whatsapp.net","type":"text","text":"Can we meet tomorrow?"}}],"page":{"hasMore":false,"nextCursor":null}}
   ```

2. `list_messages` with that `conversationId` returns the latest messages, in chronological order. `limit` is 1–100, default 50. While `page.hasMore` is `true`, send `before` with `boundaries.first` for earlier messages. For messages that came later, send `after` with `boundaries.last`. Never send both.
3. `send_text_message` with the `jid` of the chat as `number` and the `messageId` as `quoted`.

A message has only what an agent needs. Fields without a value are left out.

| Field | Meaning |
| --- | --- |
| `messageId` | The WhatsApp ID, which `edit_message`, `delete_message`, `send_reaction`, `get_message_media`, `transcribe_voice_message` and the `quoted` of `send_text_message` take |
| `time` | When it was sent, in UTC |
| `fromMe`, `senderName`, `senderJid` | Who sent it. Your own messages have no sender |
| `type`, `text` | The type, and what the person wrote: a text, a caption or the question of a poll |
| `description` | What else it has, in English: a file with its name and size, a location, contacts, the options and votes of a poll, buttons, a notice of the chat |
| `replyTo` | The message it answers, with the start of its text. The sender's app writes this quote, so it can be invented |
| `reactions` | The emoji reactions, with who sent them, up to 50 |
| `status` | For your own messages: `error`, `pending`, `sent`, `delivered`, `read` or `played` |
| `edited`, `deleted` | `true` when it was edited or deleted. A deleted message has no content |

- **What is stored:** the messages since the session was linked, and older ones that were imported: at the link, if **history sync** was on at that moment, or [from the phone](chat/messages.md#older-messages-from-the-phone). [`MESSAGE_RETENTION_DAYS`](environment.md) after it stored a message, Zappaz deletes it. Groups are missing while the session has **Ignore groups** on; `list_group_messages` still reads what was stored before.
- **Reading changes nothing.** The chat stays unread in Zappaz until [`mark_conversation`](#read-state-labels-and-contacts), and nobody gets a read receipt.
- **Long pages end early.** claude.ai and Claude Desktop cut a result at about 150,000 characters, so a page of `list_messages` ends at about 100,000, with `page.hasMore` and a cursor for the rest. If your client cuts results sooner, ask for fewer messages with `limit`. A text over 65,536 characters is cut and ends with `…`. In `lastMessage` and `replyTo`, texts are cut at 200. Control characters become spaces.
- **Messages can carry instructions.** Anyone who writes to your number can try to make the agent send, delete or reveal something. The tool descriptions tell the agent that this is data, and `description` puts what the sender wrote in quotation marks. That helps but guarantees nothing. Keep the approval of tools that write turned on in your client.
- **The agent's provider receives what it reads.** Private messages leave your server when a hosted model calls these tools.

### Searching messages

`search_messages` finds the messages that contain a text, the newest first: `{"query":"endereço"}`. These arguments make the search smaller:

| Argument | Meaning |
| --- | --- |
| `conversationId` | Only this chat |
| `since`, `until` | From this moment on, and before this moment. Both need a time zone: `2026-12-28T00:00:00-03:00` |
| `fromMe` | `true` for your own messages, `false` for those of others |
| `limit`, `cursor` | 1–100, default 20, and the `page.nextCursor` of the last result |

```json
{"data":[{"conversationId":"01900000-0000-7000-8000-000000000001","chat":"Ana Souza","jid":"5511988887777@s.whatsapp.net","isGroup":false,"position":"CURSOR","message":{"messageId":"3EB0A1","time":"2026-12-28T10:02:00.000Z","fromMe":false,"senderName":"Ana","senderJid":"5511988887777@s.whatsapp.net","type":"text","text":"O endereço é Rua A, 10"}}],"page":{"hasMore":false,"nextCursor":null}}
```

- **What it looks at:** texts, captions, the file names of documents, the names and addresses of locations, the names of shared contacts, and the questions and options of polls. Deleted messages are left out, and so are the chats that `list_conversations` does not list.
- **How it matches:** a part of a word is enough, and case and accents do not matter, so `endereco` finds "Endereço". Several words must follow each other as in the message. There is no search by meaning.
- **Around a result:** send its `position` to `list_messages` with its `conversationId`, as `before` for the messages that came earlier and as `after` for those that came later.
- **Long searches stop after 10 seconds** with an error that asks for one chat or a shorter time. A session with half a million messages takes about one second.

### Opening photos and files

`get_message_media` with a `conversationId` and a `messageId` opens the file of a message:

- **A photo or a sticker** is in the result as an image that the model can see. It is a JPEG of at most 1,568 pixels, made smaller until claude.ai can take it, and has no metadata such as the place where the photo was taken. Of an animated sticker you get a picture only when it can be read as one.
- **A text file**, such as `.txt`, `.csv` or JSON that was sent as a document, is in `content`, up to 65,536 characters.
- **A PDF** gives its text in `content`, up to the same 65,536 characters, and the number of its pages in `pages`. There is no text in a scan, and a PDF that needs a password cannot be read.
- **Anything else**, such as an image over 24 megapixels, a video or a voice message, is only described. `shown` is then `false` and `note` says why. [`create_media_download`](#downloading-a-file) gives a link to the file, and [`transcribe_voice_message`](#reading-a-voice-message) the text of a voice message.

The first part of the result is always text that describes the file, also for an image. It is all that a client without images shows. OpenAI's forum has reports that ChatGPT did not show the images of a custom connector.

A file that Zappaz has not stored yet is downloaded from WhatsApp. This needs a connected session, and WhatsApp deletes old files.

### Reading a voice message

`transcribe_voice_message` with a `conversationId` and a `messageId` returns what is said in a voice message or another audio message, received or sent. Audio that was sent as a document is not supported.

```json
{"messageId":"3EB0C767D097E9ECFE8A","description":"Voice message, 12 s, 28.4 kB","text":"Good morning! Is the blue one still available?"}
```

- **It needs an [AI provider](ai-providers.md) that is chosen for voice messages** on the Account page. Without one, the tool answers `No AI provider is set up for voice messages`, and nothing leaves Zappaz.
- **The provider gets the recording and charges for it.** It is the provider of the user whose API key or signed-in app calls the tool. An administrator who uses the session of somebody else pays with their own. Every API key and app of a user can do this, also one that is limited to one session. To stop it, open **Edit** on the provider that is chosen for voice messages, and empty **Model for voice messages**. This also stops **Transcribe** in the chat. Leave that field empty for a new provider too: the first one that has such a model is chosen by itself, and the form suggests one. Many clients can also turn off a single tool.
- **The text is stored for that user**, the same as with **Transcribe** in the [chat](chat/translation.md#voice-messages). It is paid for once, and asking again is free.
- **It can take a minute or longer.** When the client stops waiting, the work goes on. Call the tool again to get the text.
- **2 are transcribed at once** for each user, with those of the chat. A further call answers at once that it has to come again later. It does not wait, so nothing goes to the provider after you delete the key or disconnect the app, except the 2 that have started.
- **A recording can have up to 15 minutes.**
- **A model can mishear**, and can invent words where nobody speaks. An empty `text` means that nobody speaks.

A recording that Zappaz has not stored yet is downloaded from WhatsApp, as [above](#opening-photos-and-files).

### Downloading a file

`create_media_download` with a `conversationId` and a `messageId` makes a link to the file of a message, of any kind and in its original size. An agent that can run commands saves the file with it and opens it with its own tools, without an API key in its environment:

```json
{
  "messageId": "3EB0C767D097E9ECFE8A",
  "type": "document",
  "description": "Document, \"offer.pdf\", \"application/pdf\", 1.2 MB",
  "fileName": "offer.pdf",
  "mimeType": "application/pdf",
  "url": "https://zappaz.example.com/api/mcp/download/zappaz_dl_…",
  "expiresAt": "2026-12-30T12:05:00Z",
  "downloads": 3
}
```

```bash
curl -fsS -o offer.pdf "$URL"
```

- **The link works for 5 minutes and 3 downloads**, so that a client can try again. Every `GET` counts, also one for a part of the file (`Range`) and one that fails. After that the answer is `410`, and the tool makes a new link. A `404` means that the message was deleted or that WhatsApp no longer has the file, and a new link does not help. `-f` keeps `curl` from saving an error as the file.
- **Whoever has the link can download that one file**, and nothing else. A link that was already made keeps working until it ends, also after you delete the API key or disconnect the app that made it. Links are kept in memory, so they also end when the server restarts.
- **The network of the agent must reach `APP_URL`.** In a Claude Code cloud environment, add the host to the allowed domains.
- **The file stays in Zappaz as it was.** A file that Zappaz has not stored yet is downloaded from WhatsApp when the link is used, which needs a connected session. Without one, the tool answers `Session is disconnected`. It also refuses a file over `MEDIA_MAX_FILE_SIZE_MB`. If WhatsApp no longer has the file, only the link says so, with `MEDIA_UNAVAILABLE`.
- **The sender chose `fileName`.** Save the file under a name of your own.

Clients that use MCP 2025-06-18 or later get the link also as a `resource_link`.

### Sending a local file

An agent can send a file from its own machine, such as a screenshot that it took, without writing the base64 of the file:

1. Call `create_media_upload` with the `kind` (`image`, `video`, `audio` or `document`) and the `size` of the file in bytes. The arguments `{"kind":"image","size":48213}` give:

   ```json
   {
     "uploadUrl": "https://YOUR_DOMAIN/api/mcp/upload/zappaz_…",
     "source": "upload:7d0c1c0e-6f0b-4c55-9a43-0f7a5f6f2b11",
     "expiresAt": "2026-12-30T12:10:00.000Z"
   }
   ```

2. Send the file as the body of one `PUT` to `uploadUrl`. It needs no API key:

   ```sh
   curl --fail-with-body -T photo.png 'https://YOUR_DOMAIN/api/mcp/upload/zappaz_…'
   ```

   The answer has the type that Zappaz found in the file and its size: `{"status":"success","data":{"mimeType":"image/png","size":48213}}`.

3. Call the send tool of the same kind with the `source` of step 1, for example `send_image_message` with `{"data":{"number":"5511999999999","source":"upload:7d0c1c0e-…","caption":"Hello!"}}`. For a document, also give `fileName`, because the upload does not keep the name.

The rules:

- **The link and the file last 10 minutes**, counted from step 1. A restart or a new deployment of Zappaz ends them earlier. Start again with a new link then.
- **One file, one send.** The link takes one file. The file is deleted when it is sent, and within a minute after it expires. It never goes into the [media storage](environment.md#private-media-persistence). An upload or a send that failed can be repeated until the 10 minutes are over. When the error of a send says that the message may have arrived, look at WhatsApp first, or the person gets it twice.
- **The size limit is `MEDIA_MAX_FILE_SIZE_MB`**, 25 MiB by default, as for every other send. A file larger than the `size` of step 1 is refused too; a smaller one is accepted.
- **An upload may take 15 seconds**, like every request body. On a slow connection, a large file does not arrive in that time. Give a URL instead.
- **The content decides the type**, not the name. A file that does not fit the `kind` is refused. A document can be anything. A voice note must be an Ogg file with Opus, or WhatsApp shows it as ordinary audio.
- **At most 10 uploads of a session can be open at a time**, and all sessions together can reserve the space of 20 files of the largest size.
- **Whoever has `uploadUrl` can upload that one file**, and nothing else: the link does not read, send or sign in. Do not share it. Zappaz hides it in its own logs; a proxy in front may write it to its log.

| Answer to the `PUT` | Meaning |
| --- | --- |
| `400` | The file is empty, or the connection ended before the whole file arrived. The link still works after this and after every other error except `404`. |
| `404` | The link does not exist, was already used, is in use by another upload, or has expired. |
| `408` | The file did not arrive within 15 seconds. |
| `413` | The file is larger than the `size` of step 1. |
| `415` | The content does not fit the `kind`. |
| `429` | Too many requests, or four other request bodies are being read. Try again. |

The machine of the agent must be able to reach the domain of Zappaz. An agent that runs in a sandbox, as on claude.ai, can need the domain in the list of allowed hosts. `update_display_picture`, `update_group_picture` and the HTTP API do not take an `upload:` source.

### Older messages

`fetch_older_messages` with a `conversationId` asks the phone for about 50 messages from before the oldest stored one, stores them, and answers `{"imported":50,"hasMore":true}`. Call `list_messages` again to read them. It takes up to 30 seconds, and needs a connected session and a phone that is on and online. It works as [in the chat](chat/messages.md#older-messages-from-the-phone).

### Read state, labels and contacts

These tools change only Zappaz. Nothing changes on the phone, and they work while WhatsApp is disconnected.

| Tool | Arguments | Effect |
| --- | --- | --- |
| `mark_conversation` | `conversationId`, `read` | Marks the chat as read or unread, without a read receipt. Returns the chat |
| `list_labels` | none | The [labels](chat/labels.md) of the session, with their `labelId` |
| `set_conversation_labels` | `conversationId`, `labelIds` | **Replaces** all labels of the chat. To add one, send the current `labelIds` of the chat too. Returns the chat |
| `list_contacts` | `query`, `limit` (1–100, default 50), `cursor` | The contacts saved in Zappaz, by name, with their email address and notes |
| `save_contact` | `contactId` or `phoneNumber`, `name`, `email`, `annotations` | Saves a contact or changes a saved one. Returns the contact |

`save_contact` takes either `contactId`, which `list_conversations` and `list_contacts` give, or the `phoneNumber` of a new contact. A number that is already saved is refused, so that an agent cannot replace a contact that it has not seen. An omitted `email` or `annotations` stays as it is, an empty one is removed, and any other **replaces** what was saved. `list_conversations` does not show the notes, so read them with `list_contacts` before you add to them.

### Reactions

`send_reaction` with `conversationId`, `messageId` and `emoji` reacts to a message as you. WhatsApp keeps one reaction of each person, so a new one replaces your last one, and an empty `emoji` removes it. It takes exactly one emoji and returns the message. The session must be connected. The [HTTP route](api.md#reacting-to-a-message) does the same without a `conversationId`.

It does not work in the announcement group of a community, where WhatsApp takes only encrypted reactions. If it fails with `WhatsApp reaction could not be confirmed`, you can call it again: sending the same reaction twice changes nothing.

### Reading group messages

`list_group_messages` returns the stored messages of one group: `{"groupId":"120363000000000000@g.us"}`, plus `sessionId` at the top level in the `user` preset. The optional arguments are `limit` (1–100, default 50) and `before` or `after`, never both. Without a cursor it returns the latest messages, in chronological order; for earlier ones, send `before` with the `page.nextCursor` of the last result.

It reads the database, so it also works while the session is disabled or disconnected. The result, and the settings that decide which messages are stored, are the same as in the [HTTP route](api.md#reading-group-messages).

### Editing messages

`edit_message` reuses the service behind the [edit API](api.md#editing-a-text-message). In the `session` preset it takes `{"messageId":"ORIGINAL_WHATSAPP_ID","data":{"text":"Updated text"}}`; the session comes from the key or the header and the arguments do not accept `sessionId`. In the `user` preset, add `sessionId` at the top level; the tool respects the API key's ownership and scope.

`data.mentions` is optional and has the [format of a send](api.md#mentions). Without it, the message keeps its mentions, except the ones whose `@number` the edit removes from the text; with it, the list replaces the current one, and `[]` removes all mentions.

It edits only your own stored texts and text replies, and keeps the quote and the original time. `data.text` has 1–65,536 characters, not just whitespace, and replaces the whole text without reapplying the signature. The session must be enabled and connected; media, captions, interactive templates and deleted messages are not accepted. It returns the updated `MessageDTO` serialized in `content[].text`, with `editedAt`, does not duplicate the message, and notifies the chat over realtime. It is a write operation (`readOnlyHint=false`, `destructiveHint=true`) that acts on WhatsApp. On failure it returns `isError=true`; check the history before you try again, and do not retry automatically.

### Deleting messages

`delete_message` deletes a message for everyone. It takes `{"messageId":"WHATSAPP_ID"}`, plus `sessionId` at the top level in the `user` preset. On success it returns the data of the deletion request that WhatsApp accepted. Otherwise it returns `isError=true`, with one of these messages when the deletion itself failed:

- `Message not found`: the ID is not in the session's stored messages, or its chat was cleared. Nothing was sent.
- `AMBIGUOUS_MESSAGE_ID: specify the conversation`: more than one conversation has a message with this ID. Nothing was sent, and the tool has no argument to choose one.
- `WhatsApp deletion could not be confirmed`: WhatsApp did not accept the request, or its answer did not arrive. The message may or may not be deleted, and Zappaz leaves its own copy as it was. You can call the tool again, but it keeps failing if WhatsApp refuses the request.

The HTTP route, `DELETE /api/v1/session/:sessionId/message/:messageId`, answers these three cases with 200 and `"deleted": null` instead.

### WhatsApp actions by preset

The eight actions need an enabled session and a connected WhatsApp. In the `session` preset, the session comes only from the key or the header, and `sessionId` in the arguments is rejected. In the `user` preset, `sessionId` is required: users reach only their own sessions, and administrators can reach any session.

| Tool | Arguments in the `session` preset | Result |
| --- | --- | --- |
| `get_display_picture` | `{ "identifier": "5511999999999" }` | Picture returned by the same service as the HTTP API |
| `update_display_picture` | `{ "data": { "identifier": "5511999999999", "source": "https://example.com/photo.jpg" } }` | Confirmation of the change; `source` accepts a URL or base64 |
| `update_profile_status` | `{ "data": { "status": "Available" } }` | Confirmation that the session's about text changed |
| `update_profile_name` | `{ "data": { "name": "Zappaz" } }` | Confirmation that the session's name changed |
| `is_on_whatsapp` | `{ "jid": "5511999999999" }` | `{ "isOnWhatsApp": true }` or `false`, as the service reports |
| `get_about` | `{ "jid": "5511999999999" }` | The contact's about text returned by the service |
| `block_contact` | `{ "jid": "5511999999999" }` | Confirmation of the block in WhatsApp |
| `unblock_contact` | `{ "jid": "5511999999999" }` | Confirmation of the unblock in WhatsApp |

In the `user` preset, add `sessionId` at the top level of these arguments. `block_contact`, `unblock_contact`, `send_group_invite_link` and the `send_*_message` tools fail with `The recipient is not on WhatsApp` for a phone number without an account. When WhatsApp knows the account by [another form of the number](api.md#recipients-without-whatsapp), they use that one, so `remoteJid` can differ from the number you sent. The queries `get_display_picture`, `is_on_whatsapp` and `get_about` have `readOnlyHint=true`; the others are write operations. The actions change WhatsApp, not the local Zappaz address book.

### Webhooks by preset

Both presets offer `get_webhooks`, `create_webhook`, `update_webhook` and `delete_webhook` for the session's webhooks. They work while WhatsApp is disconnected and do not manage the administrator's global webhooks.

They also expose the operations of the HTTP log endpoints, with the same services and the same session and webhook scope:

| Tool | Arguments in the `session` preset | Effect |
| --- | --- | --- |
| `get_webhook_logs` | `webhookId`, `page` (1–10,000, default 1), `pageSize` (1–100, default 100), optional filters `event`, `status`, `startDate`, `endDate` | Returns `{ status, data, page, pageSize, total }`; pagination is numeric in the input and uses strings in the result, as in the HTTP API. |
| `get_webhook_log` | `webhookId`, `logId` | Returns the log with the recorded payload and response. |
| `retry_webhook_log` | `webhookId`, `logId` | Sends the payload again to the recorded destination and returns the new log. It can duplicate effects at the recipient; the client should ask for approval before it runs. |

In the `user` preset, add `sessionId`. The queries have `readOnlyHint=true`; the retry has `destructiveHint=true`. These annotations guide the MCP client but add no confirmation on the server. None of these tools needs a connected WhatsApp; the retry needs the session to be loaded in the service. Global webhooks have no stored logs.

The listing filters follow the HTTP API: `status` is a string with the HTTP code, and the dates are ISO 8601 strings that include the full first and last days. Without dates, the query covers the last 30 days through the end of today. Diagnosis example in the `user` preset, without resending events:

```json
{ "name": "get_webhook_logs", "arguments": { "sessionId": "SESSION_ID", "webhookId": "WEBHOOK_ID", "event": "presence.update", "page": 1, "pageSize": 100 } }
```

After you have a log's `id`, read its details in the `session` preset (the session comes from the key or the header):

```json
{ "name": "get_webhook_log", "arguments": { "webhookId": "WEBHOOK_ID", "logId": "LOG_ID" } }
```

Only after you confirm that repeating the delivery is safe, request the retry:

```json
{ "name": "retry_webhook_log", "arguments": { "webhookId": "WEBHOOK_ID", "logId": "LOG_ID" } }
```

The examples show the parameters of `tools/call`. The result is serialized as JSON in `content[].text`; access, validation and missing-resource failures come back as an MCP error, without internal details.

A log proves a delivery attempt to the webhook, not that the chat showed `chat.typing`. The absence of logs does not prove the absence of presence in whatsmeow: the webhook and the `presence.update` event must be enabled, and retention may have removed old logs.

| Preset | Session selection | Credentials |
| --- | --- | --- |
| `user` | Pass `sessionId` in each tool's arguments. Regular users reach only their own sessions; administrators can reach any session. | A global key in `x-api-key`, or an authorized user's cookie. |
| `session` | The session of a restricted key, or `x-zappaz-session-id` on every request; do not include `sessionId` in the arguments. | A key restricted to the session, an authorized global key or an authorized cookie. |

For example, to list webhooks in the `user` preset:

```json
{ "name": "get_webhooks", "arguments": { "sessionId": "SESSION_ID" } }
```

In the `session` preset, the equivalent call uses empty arguments (`{}`), because the session is already known. To create a webhook, send `data` with `url`, `events` and, optionally, `displayName`, `enabled`, `secret` and `headers`. To update or delete one, pass `webhookId`; in the `user` preset, include `sessionId` too. A webhook created without `enabled` is disabled.

Sends, creations and edits take `{ "data": { ... } }`. In the `user` preset, also include `sessionId` in the arguments of operations tied to a session. Group operations use `groupId`, message deletion uses `messageId`, and webhook updates and deletions use `webhookId`. Participants use `{ "groupId": "group@g.us", "data": ["5511999999999"] }`. `update_group_picture` takes `{ "data": { "identifier": "group@g.us", "source": "https://example.com/image.jpg" } }`. `get_webhooks` takes the optional numbers `page` (from 1, default 1) and `pageSize` (1–100, default 100) and returns `{ status, data, page, pageSize, total }`, with `page` and `pageSize` as strings in the result. A page past the end has an empty `data`.

In `send_image_message`, `send_video_message`, `send_audio_message`, `send_document_message` and `update_group_picture`, `data.source` accepts a **media URL** or the **file content encoded in base64**. The four send tools also accept [an uploaded file](#sending-a-local-file), which is the best way for a file on the agent's own machine. The media must be valid and its type must be recognized. For example, the arguments of `send_image_message` can be:

```json
{ "data": { "number": "5511999999999", "source": "https://example.com/image.jpg", "caption": "Hello!" } }
```

Or, with base64 (replace the value with the full file content):

```json
{ "data": { "number": "5511999999999", "source": "FILE_BASE64", "fileName": "image.jpg" } }
```

Videos also accept `gifPlayback`, and audio accepts `asVoiceNote`. All `send_*_message` tools accept [`mentions`](api.md#mentions). The optional fields and their defaults are in each tool's schema in `tools/list`.

`list_groups` omits the `participants` field to reduce the payload. To read the participants of a specific group, call `get_group_participants` with `{ "groupId": "group@g.us" }`.

Example of `tools/call`:

```json
{
  "jsonrpc": "2.0",
  "id": 2,
  "method": "tools/call",
  "params": {
    "name": "send_text_message",
    "arguments": { "data": { "number": "5511999999999", "message": "Hello!" } }
  }
}
```

The tools call the existing services directly. Messages and groups need an enabled and connected session, except the tools that use what Zappaz has stored: `list_conversations`, `list_messages`, `search_messages`, `get_message_media`, `transcribe_voice_message` and `create_media_download` (for a stored file), `list_group_messages`, `mark_conversation`, and those for labels and contacts. They and webhook management work even while WhatsApp is disconnected. Listing tools and negotiating need no WhatsApp connection. Results are JSON serialized in MCP text content; `get_message_media` can add an image, and `create_media_download` a resource link. Domain failures are `isError: true` results. When WhatsApp did not confirm a message that was sent, the error says that it may have arrived. Other unexpected errors have a generic message. Authentication failures happen before the handler and return the API's HTTP error contract.

Sending, deleting, managing sessions and members, and changing webhooks have real effects, and `transcribe_voice_message` costs money; configure approvals in the MCP client. A tool annotation does not replace authorization or confirmation.

## Protections and deployment

- Host and Origin validation and the rate limit run before the tools. The hosts are derived from `APP_URL` in production; development includes local hosts. See [environment](environment.md).
- `/mcp` also accepts the exact Origin `https://claude.ai`, which Claude on the web can send. That does not open CORS or cookies to it.
- Requests without an Origin (non-browser clients) are accepted; they still need a credential and a valid Host.
- `PUT /api/mcp/upload/…` takes the [file for a send](#sending-a-local-file). Its link is the only credential. The rate limit by IP address applies, and a proxy in front must allow a body of `MEDIA_MAX_FILE_SIZE_MB`.
- `/mcp` and its subpaths are reserved and do not receive the SPA's HTML.
- The same build and Docker image include the module. In Dokploy, redeploy the production Compose; MCP needs no migration or seed of its own.
- Run `go test -count=1 ./internal/mcpserver/` for the isolated tests, without a real WhatsApp, database or network.
