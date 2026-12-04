package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// Edits are the §21.2 list, in that order. Each one fails the generator when it
// does not apply exactly, so a baseline drift cannot ship silently.

type edit interface {
	apply(root any) error
}

type namedEdit struct {
	name string
	edit edit
}

type replaceText struct {
	Pointer string
	Old     string
	New     string
}

type replaceAllText struct {
	Old   string
	New   string
	Count int
}

type setValue struct {
	Pointer string
	Value   any
}

func editList() []namedEdit {
	info := "/info/description"
	cookie := "/components/securitySchemes/cookieAuth"
	audio := jsonPointer("paths", "/api/v1/session/{sessionId}/message/audio", "post", "description")
	media := jsonPointer("paths", "/api/v1/session/{sessionId}/conversations/{conversationId}/messages/media", "post", "description")
	mcpOld := "Conecte por **Streamable HTTP** em " + tick("http://localhost:3001/mcp") + "."
	mcpNote := " O endpoint aceita apenas POST; GET e DELETE em " + tick("/mcp") + " respondem 405, pois o servidor não mantém sessões nem stream SSE separado."
	voiceOld := "Esta operação não é paginada."
	voiceNote := " Para que o WhatsApp exiba o áudio como nota de voz (" + tick("asVoiceNote: true") + "), envie OGG/Opus com Content-Type " + tick("audio/ogg; codecs=opus") + "; outros formatos são entregues como áudio comum."
	return []namedEdit{
		{name: "product name", edit: replaceText{
			Pointer: info,
			Old:     "API HTTP do Zappaz Lite. Powered by Zappaz Lite.",
			New:     "API HTTP do Zappaz.",
		}},
		{name: "cookie name", edit: setValue{Pointer: cookie + "/name", Value: "zappaz.session_token"}},
		{name: "cookie description", edit: replaceText{
			Pointer: cookie + "/description",
			Old:     "cookie HttpOnly do Better Auth; em HTTPS usa o prefixo __Secure-",
			New:     "cookie HttpOnly da interface web; em produção usa o prefixo __Secure-",
		}},
		{name: "admin session wording", edit: replaceAllText{
			Old: "sessão Better Auth de administrador", New: "sessão de administrador", Count: 1,
		}},
		{name: "engine wording", edit: replaceText{
			Pointer: info,
			Old:     "Esses eventos são encaminhados sem o contrato normalizado de mensagens; seus campos variam conforme o WhatsApp e o Baileys. Credenciais Baileys são exclusivamente internas e nunca são encaminhadas.",
			New:     "Esses eventos são encaminhados sem o contrato normalizado de mensagens, com os formatos estáveis listados acima. Credenciais do WhatsApp são exclusivamente internas e nunca são encaminhadas.",
		}},
		{name: "outros eventos", edit: replaceText{Pointer: info, Old: outrosOld(), New: outrosNew()}},
		{name: "realtime wording", edit: replaceAllText{Old: "Socket.IO", New: "WebSocket", Count: 2}},
		{name: "mcp transport", edit: replaceText{Pointer: info, Old: mcpOld, New: mcpOld + mcpNote}},
		{name: "voice notes", edit: replaceText{Pointer: audio, Old: voiceOld, New: voiceOld + voiceNote}},
		{name: "date defaults", edit: dateDefaults{}},
		{name: "media limits", edit: replaceText{
			Pointer: media,
			Old:     "Limite por arquivo: 25 MiB; body multipart: 26 MiB.",
			New:     "Limite por arquivo: __MEDIA_MAX_MB__ MiB; body multipart: __MEDIA_MULTIPART_MB__ MiB.",
		}},
		{name: "final assertions", edit: finalAssert{}},
	}
}

func tick(s string) string { return "`" + s + "`" }

func outrosOld() string {
	lines := []string{
		"- " + tick("connection.update") + ": atualização de conexão.",
		"- " + tick("chats.upsert") + ", " + tick("chats.update") + " e " + tick("chats.delete") + ": dados de conversas.",
		"- " + tick("contacts.upsert") + " e " + tick("contacts.update") + ": dados de contatos.",
		"- " + tick("groups.upsert") + ", " + tick("groups.update") + " e " + tick("group-participants.update") + ": dados de grupos ou participantes.", //nolint:misspell // pt-BR product copy
		"- " + tick("messaging-history.set") + ": histórico; não usa " + tick("payload.message") + " normalizado.",
		"- " + tick("messages.delete") + " e " + tick("messages.media-update") + ": exclusão ou atualização de mídia.",
		"- " + tick("call") + ", " + tick("presence.update") + ", " + tick("labels.association") + ", " + tick("labels.edit") + ", " + tick("blocklist.set") + " e " + tick("blocklist.update") + ": dados dos respectivos eventos.",
	}
	return strings.Join(lines, "\n")
}

func outrosNew() string {
	header := "| Evento | Payload | Quando é emitido |\n|---|---|---|"
	rows := []string{
		eventRow("connection.update", tick(`{connection: "connecting"\|"open"\|"close", qr, isNewLogin, lastDisconnect}`), "conexão, QR e pareamento"),
		eventRow("messages.update", tick(`{messages: [{…reference, status?, pollVotes?, location?}]}`), "recibo, revogação, edição ou voto em conversa direta"),
		eventRow("message-receipt.update", tick(`{receipts: [{…reference, recipientId, deliveredAt, readAt, playedAt}]}`), "recibo em grupo ou lista de transmissão"),
		eventRow("messages.reaction", tick(`{reactions: [{…reference, sender, emoji, timestamp}]}`), "reação a uma mensagem"),
		eventRow("messages.delete", tick(`{keys: [{remoteJid, fromMe, id, participant}]}`)+" ou "+tick(`{jid, all: true}`), "exclusão para mim ou limpeza da conversa"),
		eventRow("messages.media-update", tick(`[{key, media: {directPath}\|null, error: {code, message}\|null}]`), "nova tentativa de download da mídia"),
		eventRow("messaging-history.set", tick(`{syncType, progress, chunkOrder, conversations, contacts, messages}`), "sincronização de histórico com syncFullHistory"),
		eventRow("chats.update", tick(`[{id, archived?, muteEndTime?, pinned?, unreadCount?}]`), "arquivamento, silêncio, fixação ou não lidas"),
		eventRow("chats.delete", tick(`[jid]`), "exclusão da conversa"),
		eventRow("contacts.upsert", tick(`[{id, lid, phoneNumber, name}]`), "contato novo ou atualizado"),
		eventRow("contacts.update", tick(`[{id, notify}]`)+" ou "+tick(`[{id, imgUrl: "changed"\|"removed"}]`), "nome ou foto do contato"),
		eventRow("groups.upsert", tick(`[GroupDTO]`), "entrada em um grupo"),
		eventRow("groups.update", tick(`[{id, author, …campos alterados}]`), "alteração dos dados do grupo"),
		eventRow("group-participants.update", tick(`{id, author, participants: [jid], action: "add"\|"remove"\|"promote"\|"demote"}`), "entrada, saída, promoção ou rebaixamento"),
		eventRow("presence.update", tick(`{id, presences: {<jid>: {lastKnownPresence, lastSeen?}}}`), "mudança de presença"),
		eventRow("call", tick(`[CallDTO]`), "chamada"),
		eventRow("blocklist.set", tick(`{blocklist: [jid]}`), "lista de bloqueio substituída"),
		eventRow("blocklist.update", tick(`{blocklist: [jid], type: "add"\|"remove"}`), "contato bloqueado ou desbloqueado"),
		eventRow("labels.edit", tick(`{id, name, color, deleted, predefinedId}`), "etiqueta criada, editada ou apagada"),
		eventRow("labels.association", tick(`{association: {type: "chat", chatId, labelId}, type: "add"\|"remove"}`), "etiqueta aplicada ou removida de uma conversa"),
	}
	sentence := "Os eventos " + tick("chats.upsert") + ", " + tick("chats.phoneNumberShare") + " e " + tick("group.join-request") + " continuam aceitos na configuração, mas nunca são emitidos."
	return header + "\n" + strings.Join(rows, "\n") + "\n\n" + sentence
}

func eventRow(event, payload, when string) string {
	return "| " + tick(event) + " | " + payload + " | " + when + " |"
}

func (e replaceText) apply(root any) error {
	cur, err := walkPointer(root, e.Pointer)
	if err != nil {
		return err
	}
	s, ok := cur.(string)
	if !ok {
		return fmt.Errorf("%s is %T", e.Pointer, cur)
	}
	n := strings.Count(s, e.Old)
	if n != 1 {
		return fmt.Errorf("%s: %q occurs %d times", e.Pointer, clip(e.Old), n)
	}
	return setPointer(root, e.Pointer, strings.Replace(s, e.Old, e.New, 1))
}

func (e replaceAllText) apply(root any) error {
	found := 0
	if err := mapStrings(root, func(s string) string {
		found += strings.Count(s, e.Old)
		return s
	}); err != nil {
		return err
	}
	if found != e.Count {
		return fmt.Errorf("replaceAllText %q: found %d, want %d", e.Old, found, e.Count)
	}
	return mapStrings(root, func(s string) string {
		return strings.ReplaceAll(s, e.Old, e.New)
	})
}

func (e setValue) apply(root any) error {
	if _, err := walkPointer(root, e.Pointer); err != nil {
		return err
	}
	return setPointer(root, e.Pointer, e.Value)
}

var startDefault = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T00:00:00\.000[+-]\d{2}:\d{2}$`)

type dateDefaults struct{}

func (dateDefaults) apply(root any) error {
	start, end := rewriteDateDefaults(root)
	if start != 3 || end != 3 {
		return fmt.Errorf("date defaults: start %d end %d, want 3 and 3", start, end)
	}
	return nil
}

func rewriteDateDefaults(v any) (start, end int) {
	switch n := v.(type) {
	case *orderedObject:
		start, end = rewriteObjectDates(n)
		for _, key := range n.keys {
			s, e := rewriteDateDefaults(n.values[key])
			start += s
			end += e
		}
	case []any:
		for _, item := range n {
			s, e := rewriteDateDefaults(item)
			start += s
			end += e
		}
	}
	return start, end
}

func rewriteObjectDates(n *orderedObject) (start, end int) {
	name, _ := n.values["name"].(string)
	schema, _ := n.values["schema"].(*orderedObject)
	if schema == nil {
		return 0, 0
	}
	def, ok := schema.values["default"].(string)
	if !ok {
		return 0, 0
	}
	if name == "startDate" && startDefault.MatchString(def) {
		schema.values["default"] = "__DEFAULT_START_DATE__"
		start = 1
	}
	if name == "endDate" && strings.Contains(def, "T23:59:59.999") {
		schema.values["default"] = "__DEFAULT_END_DATE__"
		end = 1
	}
	return start, end
}

type finalAssert struct{}

func (finalAssert) apply(root any) error {
	obj, ok := root.(*orderedObject)
	if !ok {
		return fmt.Errorf("root is %T", root)
	}
	if obj.values["openapi"] != "3.1.1" {
		return fmt.Errorf("openapi version %v", obj.values["openapi"])
	}
	paths, ok := obj.values["paths"].(*orderedObject)
	if !ok {
		return fmt.Errorf("paths missing")
	}
	if len(paths.keys) != 82 {
		return fmt.Errorf("path count %d", len(paths.keys))
	}
	banned := []string{"Zappaz Lite", "Baileys", "Socket.IO", "Better Auth", "better-auth"}
	var bad error
	err := mapStrings(root, func(s string) string {
		if bad != nil {
			return s
		}
		for _, word := range banned {
			if strings.Contains(s, word) {
				bad = fmt.Errorf("output still contains %q", word)
				return s
			}
		}
		return s
	})
	if err != nil {
		return err
	}
	return bad
}

func mapStrings(v any, fn func(string) string) error {
	switch n := v.(type) {
	case *orderedObject:
		for _, key := range n.keys {
			val := n.values[key]
			next, err := mapSlot(val, fn)
			if err != nil {
				return err
			}
			n.values[key] = next
		}
		return nil
	case []any:
		for i := range n {
			next, err := mapSlot(n[i], fn)
			if err != nil {
				return err
			}
			n[i] = next
		}
		return nil
	default:
		return fmt.Errorf("unexpected JSON %T", v)
	}
}

func mapSlot(v any, fn func(string) string) (any, error) {
	switch n := v.(type) {
	case string:
		return fn(n), nil
	case *orderedObject, []any:
		if err := mapStrings(n, fn); err != nil {
			return nil, err
		}
		return v, nil
	case nil, bool, json.Number:
		return v, nil
	default:
		return nil, fmt.Errorf("unexpected JSON %T", v)
	}
}

func clip(s string) string {
	if len(s) <= 80 {
		return s
	}
	return s[:80] + "…"
}
