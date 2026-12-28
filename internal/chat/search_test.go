package chat

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/limits"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/google/uuid"
)

func TestSearchMessages(t *testing.T) {
	const secret = "s"
	store, pool, sessionID := testStore(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	chatOf := func(session, jid string, group bool) string {
		id := uuid.NewString()
		exec(`INSERT INTO wa_conversations (id, session_id, jid, is_group) VALUES ($1, $2, $3, $4)`, id, session, jid, group)
		return id
	}
	start := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	minute := 0
	add := func(session, conversation, waID, kind string, text *string, content string) string {
		minute++
		id := uuid.NewString()
		exec(`INSERT INTO wa_messages (id, session_id, conversation_id, message_id, type, text, from_me, order_at, content, raw_content)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, '{}')`, id, session, conversation, waID, kind, text, waID == "mine", start.Add(time.Duration(minute)*time.Minute), content)
		return id
	}
	ana, group, channel := chatOf(sessionID, "5511988887777@s.whatsapp.net", false), chatOf(sessionID, "1203630001@g.us", true), chatOf(sessionID, "99@newsletter", true)
	other := fixtures.Session(t, pool, fixtures.SessionOpts{})
	exec(`INSERT INTO wa_groups (session_id, jid, name) VALUES ($1, '1203630001@g.us', 'Family')`, sessionID)
	add(sessionID, ana, "address", "text", strPtr("O ENDEREÇO da oficina\né Rua A, 10"), `{}`)
	add(sessionID, ana, "mine", "text", strPtr("qual endereço?"), `{}`)
	add(sessionID, ana, "decomposed", "text", strPtr("aqui e\u0301 o cafe\u0301"), `{}`)
	add(sessionID, group, "in-group", "image", strPtr("foto do endereco"), `{}`)
	add(sessionID, channel, "channel", "text", strPtr("endereço"), `{}`)
	add(other.ID, chatOf(other.ID, "5511988887777@s.whatsapp.net", false), "foreign", "text", strPtr("endereço"), `{}`)
	deleted := add(sessionID, ana, "deleted", "text", strPtr("endereço"), `{}`)
	exec(`UPDATE wa_messages SET deleted_at = now() WHERE id = $1`, deleted)
	add(sessionID, ana, "place", "location", nil, `{"location": {"name": "Oficina São João", "address": "Rua B, 20"}}`)
	add(sessionID, ana, "card", "contact", nil, `{"contacts": [{"name": "Zé Mecânico"}, {"name": null}]}`)
	add(sessionID, ana, "poll", "poll", strPtr("Que dia?"), `{"poll": {"options": [{"name": "Terça"}, {"name": "Quarta"}]}}`)
	file := add(sessionID, ana, "file", "document", nil, `{}`)
	exec(`INSERT INTO wa_message_media (id, session_id, conversation_id, message_id, kind, file_name) VALUES ($1, $2, $3, $4, 'document', 'Orçamento_50%.pdf')`, uuid.NewString(), sessionID, ana, file)
	add(sessionID, ana, "album", "album", strPtr("Media album"), `{"album": {}}`)
	add(sessionID, ana, "quoted", "contact", nil, `{"contacts": [{"name": "Ana \"Nina\" Souza"}, {"name": "Beto"}]}`)
	add(sessionID, ana, "price", "text", strPtr("Total: R$\u00a01.234,50"), `{}`)
	for _, id := range []string{"long1", "long2"} {
		add(sessionID, ana, id, "text", strPtr(strings.Repeat("a", 300)), `{}`)
	}
	add(sessionID, ana, "odd", "contact", nil, `{"contacts": "none", "location": 3}`)

	find := func(query SearchQuery) []string {
		t.Helper()
		if query.Limit == 0 {
			query.Limit = 50
		}
		list, err := store.SearchMessages(t.Context(), sessionID, secret, query)
		if err != nil || list.HasMore || list.NextCursor != nil || list.Data == nil {
			t.Fatal(err, list)
		}
		ids := []string{}
		for _, hit := range list.Data {
			ids = append(ids, hit.Message.MessageID)
		}
		return ids
	}
	yes, no := true, false
	all := []string{"in-group", "mine", "address"}
	for name, tc := range map[string]struct {
		query SearchQuery
		want  []string
	}{
		"no accents":           {SearchQuery{Text: "endereco"}, all},
		"accents and capitals": {SearchQuery{Text: "ENDEREÇO"}, all},
		"other accent":         {SearchQuery{Text: "êndéreco"}, all},
		"sent decomposed":      {SearchQuery{Text: "é o café"}, []string{"decomposed"}},
		"asked decomposed":     {SearchQuery{Text: "enderec\u0327o"}, all},
		"part of a word":       {SearchQuery{Text: "dereç"}, all},
		"across lines":         {SearchQuery{Text: " oficina  é "}, []string{"address"}},
		"a comma":              {SearchQuery{Text: "a, 10"}, []string{"address"}},
		"a location":           {SearchQuery{Text: "sao joao"}, []string{"place"}},
		"an address":           {SearchQuery{Text: "rua b"}, []string{"place"}},
		"a contact":            {SearchQuery{Text: "mecanico"}, []string{"card"}},
		"a quoted name":        {SearchQuery{Text: `ana "nina" souza`}, []string{"quoted"}},
		"names are no JSON":    {SearchQuery{Text: `", "`}, []string{}},
		"no name":              {SearchQuery{Text: "null"}, []string{}},
		"a space in a price":   {SearchQuery{Text: "r$ 1.234,50"}, []string{"price"}},
		"a copied price":       {SearchQuery{Text: "R$\u00a01.234,50"}, []string{"price"}},
		"a poll option":        {SearchQuery{Text: "terca"}, []string{"poll"}},
		"a poll question":      {SearchQuery{Text: "que dia?"}, []string{"poll"}},
		"a file name":          {SearchQuery{Text: "orcamento_50%"}, []string{"file"}},
		"percent is no joker":  {SearchQuery{Text: "end%o"}, []string{}},
		"underscore is none":   {SearchQuery{Text: "endere_o"}, []string{}},
		"a pattern is text":    {SearchQuery{Text: `.*`}, []string{}},
		"a broken pattern":     {SearchQuery{Text: `***:([\`}, []string{}},
		"made up by Zappaz":    {SearchQuery{Text: "media album"}, []string{}},
		"in one chat":          {SearchQuery{Text: "endereco", ConversationID: ana}, []string{"mine", "address"}},
		"mine":                 {SearchQuery{Text: "endereco", FromMe: &yes}, []string{"mine"}},
		"of others":            {SearchQuery{Text: "endereco", FromMe: &no}, []string{"in-group", "address"}},
		"since is included":    {SearchQuery{Text: "endereco", Since: start.Add(2 * time.Minute)}, []string{"in-group", "mine"}},
		"until is not":         {SearchQuery{Text: "endereco", Until: start.Add(2 * time.Minute)}, []string{"address"}},
	} {
		if got := find(tc.query); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}

	// Pages, and the position of a result in its chat.
	first, err := store.SearchMessages(t.Context(), sessionID, secret, SearchQuery{Text: "endereco", Limit: 2})
	if err != nil || !first.HasMore || len(first.Data) != 2 || first.NextCursor == nil {
		t.Fatal(err, first)
	}
	if hit := first.Data[0]; hit.Conversation.ID != group || hit.Conversation.DisplayName != "Family" || !hit.Conversation.IsGroup || hit.JID != "1203630001@g.us" {
		t.Fatalf("%+v", hit)
	}
	last, err := store.SearchMessages(t.Context(), sessionID, secret, SearchQuery{Text: "Endereço", Limit: 2, Cursor: *first.NextCursor})
	if err != nil || last.HasMore || len(last.Data) != 1 || last.Data[0].Message.MessageID != "address" {
		t.Fatal(err, last)
	}
	around, err := store.ListMessages(t.Context(), sessionID, ana, secret, MessageQuery{Limit: 1, After: last.Data[0].Position})
	if err != nil || len(around.Data) != 1 || around.Data[0].MessageID != "mine" {
		t.Fatal(err, around)
	}
	for _, query := range []SearchQuery{{Text: "oficina"}, {Text: "endereco", FromMe: &no}, {Text: "endereco", ConversationID: ana}, {Text: "endereco", Since: start}} {
		query.Limit, query.Cursor = 2, *first.NextCursor
		if _, err := store.SearchMessages(t.Context(), sessionID, secret, query); !isCode(err, 400, apperr.CodeBadRequest, "Invalid pagination cursor") {
			t.Fatalf("%+v: %v", query, err)
		}
	}
	if _, err := store.SearchMessages(t.Context(), sessionID, secret, SearchQuery{Text: " \n", Limit: 2}); !isCode(err, 400, apperr.CodeBadRequest, "The text to search is empty") {
		t.Fatal(err)
	}
	if _, err := store.SearchMessages(t.Context(), sessionID, secret, SearchQuery{Text: "a", ConversationID: channel, Limit: 2}); !isCode(err, 404, apperr.CodeConversationNotFound, "Conversation not found") {
		t.Fatal(err)
	}
	// A cursor has at most 4,096 characters, also for the longest text.
	long, err := store.SearchMessages(t.Context(), sessionID, secret, SearchQuery{Text: strings.Repeat("a", 200), Limit: 1})
	if err != nil || !long.HasMore || len(*long.NextCursor) > 4096 {
		t.Fatal(err, long)
	}

	// A session that ignores groups does not show them.
	exec(`INSERT INTO wa_configs (session_id, ignore_groups) VALUES ($1, true) ON CONFLICT (session_id) DO UPDATE SET ignore_groups = true`, sessionID)
	if got := find(SearchQuery{Text: "endereco"}); !slices.Equal(got, []string{"mine", "address"}) {
		t.Fatal(got)
	}
}

func TestSearchMessagesTimeout(t *testing.T) {
	store, pool, sessionID := testStore(t)
	before := searchTimeout
	searchTimeout = 50 * time.Millisecond
	t.Cleanup(func() { searchTimeout = before })
	tx, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := tx.Exec(t.Context(), `LOCK TABLE wa_messages IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	_, err = store.SearchMessages(t.Context(), sessionID, "s", SearchQuery{Text: "a", Limit: 1})
	if !isCode(err, 503, apperr.CodeRequestTimeout, "The search took too long. Search in one chat, or in a shorter time") {
		t.Fatal(err)
	}
}

func TestSearchMessagesWaits(t *testing.T) {
	store, _, sessionID := testStore(t)
	for {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
		release, ok := limits.AcquireSearch(ctx)
		cancel()
		if !ok {
			break
		}
		defer release()
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := store.SearchMessages(ctx, sessionID, "s", SearchQuery{Text: "a", Limit: 1}); !isCode(err, 429, apperr.CodeRateLimited, "Resource capacity exceeded; retry later") {
		t.Fatal(err)
	}
}
