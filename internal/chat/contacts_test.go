package chat

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestParseContactQuery(t *testing.T) {
	got, err := ParseContactQuery(nil)
	if err != nil || got.Limit != 50 || got.Q != "" || got.Cursor != "" {
		t.Fatal(got, err)
	}
	got, err = ParseContactQuery(url.Values{"limit": {"10"}, "q": {"Ana"}, "cursor": {"abc"}})
	if err != nil || got.Limit != 10 || got.Q != "Ana" || got.Cursor != "abc" {
		t.Fatal(got, err)
	}
	_, err = ParseContactQuery(url.Values{"limit": {"0"}, "q": {strings.Repeat("a", 201)}, "cursor": {strings.Repeat("c", 4097)}})
	issues := issuesOf(t, err)
	if len(issues) != 3 || issues[0].Message != "Too small: expected number to be >=1" || issues[1].Path != "cursor" || issues[2].Path != "q" {
		t.Fatal(issues)
	}
}

func TestParseSaveContact(t *testing.T) {
	// bun zod 4.6: email() accepts a@b.co, a+b@c.com, a.b@c.d.com, "" and null;
	// rejects nope, ab.co, a@b, a@b.co. and 用户@example.com. Message is "Invalid email address".
	// validate.Strict sorts unknown keys; zod keeps JSON key order.
	got, err := ParseSaveContact(map[string]any{
		"name": "  Ana  ", "email": "  a@b.co  ", "annotations": "  hi  ",
		"phoneNumber": "+55 (11) 98888-7777",
	})
	if err != nil || got.Name != "Ana" || got.PhoneNumber != "5511988887777" || got.Email == nil || *got.Email != "a@b.co" || got.Annotations == nil || *got.Annotations != "hi" {
		t.Fatal(got, err)
	}
	got, err = ParseSaveContact(map[string]any{
		"name": "Ana", "email": "   ", "annotations": nil, "phoneNumber": "\u00a05511999999999",
	})
	if err != nil || got.Email != nil || got.Annotations != nil || got.PhoneNumber != "5511999999999" {
		t.Fatal(got, err)
	}
	got, err = ParseSaveContact(map[string]any{"name": "Ana", "phoneNumber": " 1234567 "})
	if err != nil || got.PhoneNumber != "1234567" || got.Email != nil {
		t.Fatal(got, err)
	}
	long := strings.Repeat("a", 249) + "@b.co"
	got, err = ParseSaveContact(map[string]any{"name": "Ana", "email": long, "phoneNumber": "1234567"})
	if err != nil || got.Email == nil || *got.Email != long {
		t.Fatal(err, len(long))
	}
	for _, email := range []string{"nope", "ab.co", "a@b", "a@b.co.", "用户@example.com"} {
		_, err = ParseSaveContact(map[string]any{"name": "Ana", "email": email, "phoneNumber": "1234567"})
		issues := issuesOf(t, err)
		if len(issues) != 1 || issues[0].Path != "email" || issues[0].Code != "invalid_format" || issues[0].Message != "Invalid email address" {
			t.Fatal(email, issues)
		}
	}
	_, err = ParseSaveContact(map[string]any{"name": "Ana", "email": strings.Repeat("a", 250) + "@b.co", "phoneNumber": "1234567"})
	issues := issuesOf(t, err)
	if len(issues) != 1 || issues[0].Path != "email" || issues[0].Message != "Too big: expected string to have <=254 characters" {
		t.Fatal(issues)
	}
	_, err = ParseSaveContact(map[string]any{"name": "Ana", "phoneNumber": strings.Repeat(" ", 34) + "1234567"})
	issues = issuesOf(t, err)
	if len(issues) != 1 || issues[0].Path != "phoneNumber" || issues[0].Message != "Too big: expected string to have <=40 characters" {
		t.Fatal(issues)
	}
	_, err = ParseSaveContact(map[string]any{"name": "Ana", "phoneNumber": "0123456789"})
	issues = issuesOf(t, err)
	if len(issues) != 1 || issues[0].Message != "Enter the phone number with country code and area code" {
		t.Fatal(issues)
	}
	_, err = ParseSaveContact(map[string]any{"phoneNumber": "1234567"})
	issues = issuesOf(t, err)
	if len(issues) != 1 || issues[0].Path != "name" || issues[0].Message != "Invalid input: expected string, received undefined" {
		t.Fatal(issues)
	}
	_, err = ParseSaveContact(map[string]any{"name": json.Number("1"), "phoneNumber": "1234567"})
	issues = issuesOf(t, err)
	if len(issues) != 1 || issues[0].Message != "Invalid input: expected string, received number" {
		t.Fatal(issues)
	}
	_, err = ParseSaveContact(map[string]any{
		"name": " ", "email": "nope", "annotations": strings.Repeat("a", 5001), "phoneNumber": "12", "extra": true,
	})
	issues = issuesOf(t, err)
	want := []string{
		"name Too small: expected string to have >=1 characters",
		"email Invalid email address",
		"annotations Too big: expected string to have <=5000 characters",
		"phoneNumber Enter the phone number with country code and area code",
		` Unrecognized key: "extra"`,
	}
	if len(issues) != len(want) {
		t.Fatal(issues)
	}
	for i, issue := range issues {
		if issue.Path+" "+issue.Message != want[i] {
			t.Fatalf("%d %s %s", i, issue.Path, issue.Message)
		}
	}
	_, err = ParseSaveContact(map[string]any{"name": "Ana", "phoneNumber": "1234567", "zed": 1, "extra": 1})
	issues = issuesOf(t, err)
	if len(issues) != 1 || issues[0].Message != `Unrecognized keys: "extra", "zed"` {
		t.Fatal(issues)
	}
}

func TestParseUpdateContact(t *testing.T) {
	got, err := ParseUpdateContact(map[string]any{"name": "  Ana  "})
	if err != nil || got.Name != "Ana" || got.SetEmail || got.SetAnnotations {
		t.Fatal(got, err)
	}
	got, err = ParseUpdateContact(map[string]any{"name": "Ana", "email": nil, "annotations": "  "})
	if err != nil || !got.SetEmail || got.Email != nil || !got.SetAnnotations || got.Annotations != nil {
		t.Fatal(got, err)
	}
	got, err = ParseUpdateContact(map[string]any{"name": "Ana", "email": "a+b@c.com"})
	if err != nil || !got.SetEmail || got.Email == nil || *got.Email != "a+b@c.com" || got.SetAnnotations {
		t.Fatal(got, err)
	}
	_, err = ParseUpdateContact(map[string]any{})
	issues := issuesOf(t, err)
	if len(issues) != 1 || issues[0].Path != "name" {
		t.Fatal(issues)
	}
	_, err = ParseUpdateContact(map[string]any{"name": "Ana", "phoneNumber": "1234567"})
	issues = issuesOf(t, err)
	if len(issues) != 1 || issues[0].Message != `Unrecognized key: "phoneNumber"` {
		t.Fatal(issues)
	}
	_, err = ParseUpdateContact(map[string]any{"name": "Ana", "email": "nope"})
	issues = issuesOf(t, err)
	if len(issues) != 1 || issues[0].Message != "Invalid email address" {
		t.Fatal(issues)
	}
}

func TestListSavedContacts(t *testing.T) {
	store, pool, sessionID := testStore(t)
	secret := "test-secret"
	ann := "01900000-0000-7000-8000-000000000005"
	bea := "01900000-0000-7000-8000-000000000004"
	cora := "01900000-0000-7000-8000-000000000003"
	dora := "01900000-0000-7000-8000-000000000002"
	eve := "01900000-0000-7000-8000-000000000001"
	zedLow := "01900000-0000-7000-8000-000000000010"
	zedHigh := "01900000-0000-7000-8000-000000000011"
	percent := "01900000-0000-7000-8000-000000000021"
	plain := "01900000-0000-7000-8000-000000000022"
	under := "01900000-0000-7000-8000-000000000023"
	underX := "01900000-0000-7000-8000-000000000024"
	pushed := "01900000-0000-7000-8000-000000000025"
	named := "01900000-0000-7000-8000-000000000026"
	phoned := "01900000-0000-7000-8000-000000000027"
	onlyJID := "01900000-0000-7000-8000-000000000028"
	lidded := "01900000-0000-7000-8000-000000000029"
	hidden := "01900000-0000-7000-8000-000000000031"
	unsavedAnn := "01900000-0000-7000-8000-000000000032"
	seedSavedContact(t, pool, sessionID, ann, "551100000005@s.whatsapp.net", "", "", true, "Ann Page", "", "")
	seedSavedContact(t, pool, sessionID, bea, "551100000004@s.whatsapp.net", "", "", true, "Bea Page", "", "")
	seedSavedContact(t, pool, sessionID, cora, "551100000003@s.whatsapp.net", "", "", true, "Cora Page", "", "")
	seedSavedContact(t, pool, sessionID, dora, "551100000002@s.whatsapp.net", "", "", true, "Dora Page", "", "")
	seedSavedContact(t, pool, sessionID, eve, "551100000001@s.whatsapp.net", "", "", true, "Eve Page", "", "")
	seedSavedContact(t, pool, sessionID, zedLow, "551100000010@s.whatsapp.net", "", "", true, "Zed", "", "")
	seedSavedContact(t, pool, sessionID, zedHigh, "551100000011@s.whatsapp.net", "", "", true, "Zed", "", "")
	seedSavedContact(t, pool, sessionID, percent, "551100000021@s.whatsapp.net", "", "", true, "100%", "", "")
	seedSavedContact(t, pool, sessionID, plain, "551100000022@s.whatsapp.net", "", "", true, "100X", "", "")
	seedSavedContact(t, pool, sessionID, under, "551100000023@s.whatsapp.net", "", "", true, "a_b", "", "")
	seedSavedContact(t, pool, sessionID, underX, "551100000024@s.whatsapp.net", "", "", true, "axb", "", "")
	seedSavedContact(t, pool, sessionID, pushed, "551100000025@s.whatsapp.net", "", "", true, "", "", "Pushy")
	seedSavedContact(t, pool, sessionID, named, "551100000026@s.whatsapp.net", "", "", true, "", "Named", "")
	seedSavedContact(t, pool, sessionID, phoned, "551100000027@s.whatsapp.net", "551100009999", "", true, "", "", "")
	seedSavedContact(t, pool, sessionID, onlyJID, "551100008888@s.whatsapp.net", "", "", true, "", "", "")
	seedSavedContact(t, pool, sessionID, lidded, "551100000029@s.whatsapp.net", "", "424242@lid", true, "Lidia", "", "")
	seedSavedContact(t, pool, sessionID, hidden, "551100000031@s.whatsapp.net", "", "", false, "Hidden", "", "")
	seedSavedContact(t, pool, sessionID, unsavedAnn, "551100000032@s.whatsapp.net", "", "", false, "Ann Page", "", "")
	other := fixtures.Session(t, pool, fixtures.SessionOpts{})
	seedSavedContact(t, pool, other.ID, "01900000-0000-7000-8000-000000000041", "551100000041@s.whatsapp.net", "", "", true, "Ann Page", "", "")

	pages := [][]string{{ann, bea}, {cora, dora}, {eve}}
	cursor := ""
	for i, want := range pages {
		page, err := store.ListContacts(t.Context(), sessionID, secret, ContactQuery{Limit: 2, Cursor: cursor, Q: "Page"})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(savedIDs(page.Data), ",") != strings.Join(want, ",") {
			t.Fatalf("page %d %v", i, savedIDs(page.Data))
		}
		last := i == len(pages)-1
		if page.HasMore != !last {
			t.Fatalf("page %d hasMore %v", i, page.HasMore)
		}
		if last {
			if page.NextCursor != nil {
				t.Fatal(*page.NextCursor)
			}
			continue
		}
		if page.NextCursor == nil {
			t.Fatal("missing cursor")
		}
		_, value, err := DecodeCursor(secret, *page.NextCursor, []any{"saved-contacts", sessionID, "Page"})
		if err != nil || value == nil || *value != page.Data[len(page.Data)-1].DisplayName {
			t.Fatal(err, value, page.Data[len(page.Data)-1].DisplayName)
		}
		cursor = *page.NextCursor
	}
	first, err := store.ListContacts(t.Context(), sessionID, secret, ContactQuery{Limit: 1, Q: "Zed"})
	if err != nil || len(first.Data) != 1 || first.Data[0].ID != zedLow || !first.HasMore || first.NextCursor == nil {
		t.Fatal(err, savedIDs(first.Data), first.HasMore)
	}
	if first.Data[0].DisplayName != "Zed" {
		t.Fatal(first.Data[0].DisplayName)
	}
	second, err := store.ListContacts(t.Context(), sessionID, secret, ContactQuery{Limit: 1, Q: "Zed", Cursor: *first.NextCursor})
	if err != nil || len(second.Data) != 1 || second.Data[0].ID != zedHigh || second.HasMore || second.NextCursor != nil {
		t.Fatal(err, savedIDs(second.Data), second.HasMore)
	}

	all, err := store.ListContacts(t.Context(), sessionID, secret, ContactQuery{Limit: 50, Q: ""})
	if err != nil || len(all.Data) != 16 || all.HasMore {
		t.Fatal(err, len(all.Data), all.HasMore)
	}
	seen := map[string]bool{}
	for _, row := range all.Data {
		seen[row.ID] = true
		if !row.IsSaved {
			t.Fatal(row.ID)
		}
	}
	if seen[hidden] || seen[unsavedAnn] || seen["01900000-0000-7000-8000-000000000041"] {
		t.Fatal(seen)
	}
	assertOne := func(q, id string) {
		t.Helper()
		page, err := store.ListContacts(t.Context(), sessionID, secret, ContactQuery{Limit: 50, Q: q})
		if err != nil || len(page.Data) != 1 || page.Data[0].ID != id {
			t.Fatalf("%s %v %v", q, err, savedIDs(page.Data))
		}
	}
	assertOne("100%", percent)
	assertOne("a_b", under)
	assertOne("pushy", pushed)
	assertOne("named", named)
	assertOne("551100009999", phoned)
	assertOne("000888", onlyJID)
	assertOne("424242@lid", lidded)
	assertOne("ann page", ann)
	none, err := store.ListContacts(t.Context(), sessionID, secret, ContactQuery{Limit: 50, Q: "Hidden"})
	if err != nil || len(none.Data) != 0 {
		t.Fatal(err, savedIDs(none.Data))
	}
	name := "Ann Page"
	foreign, err := EncodeCursor(secret, []any{"saved-contacts", sessionID, "other"}, ann, &name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ListContacts(t.Context(), sessionID, secret, ContactQuery{Limit: 50, Cursor: foreign}); !isInvalidCursor(err) {
		t.Fatal(err)
	}
	otherSession, err := EncodeCursor(secret, []any{"saved-contacts", other.ID, ""}, ann, &name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ListContacts(t.Context(), sessionID, secret, ContactQuery{Limit: 50, Cursor: otherSession}); !isInvalidCursor(err) {
		t.Fatal(err)
	}
	if _, err := store.ListContacts(t.Context(), sessionID, secret, ContactQuery{Limit: 50, Cursor: "nope"}); !isInvalidCursor(err) {
		t.Fatal(err)
	}
}

func TestSaveUpdateUnsaveContact(t *testing.T) {
	store, pool, sessionID := testStore(t)
	created, err := store.SaveContact(t.Context(), sessionID, SaveContactInput{Name: "Nova", PhoneNumber: "5511999990002"})
	if err != nil {
		t.Fatal(err)
	}
	if created.Revision != 2 || !created.IsSaved || created.DisplayName != "Nova" || created.JID != "5511999990002@s.whatsapp.net" || created.PhoneNumber == nil || *created.PhoneNumber != "5511999990002" || created.Email != nil || created.LocalName == nil || *created.LocalName != "Nova" {
		t.Fatalf("%+v", created)
	}
	phone := "5511999990001"
	jid := phone + "@s.whatsapp.net"
	id := seedContactRow(t, pool, sessionID, jid, phone, "", false, "", "WA", "Push", "old@x.co", "", time.Unix(10, 0).UTC())
	if _, err := pool.Exec(t.Context(), `UPDATE wa_contacts SET annotations = 'old' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	conv := seedConversation(t, pool, sessionID, id, jid)
	group := uuid.NewString()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, contact_id, jid, is_group, created_at, updated_at)
		VALUES ($1,$2,$3,'120363000000@g.us',true,$4,$4)`, group, sessionID, id, time.Unix(10, 0).UTC()); err != nil {
		t.Fatal(err)
	}
	otherPhone := "5511999990003"
	otherID := seedContactRow(t, pool, sessionID, otherPhone+"@s.whatsapp.net", otherPhone, "", false, "", "", "", "keep@x.co", "", time.Unix(11, 0).UTC())
	if _, err := pool.Exec(t.Context(), `UPDATE wa_contacts SET annotations = 'note' WHERE id = $1`, otherID); err != nil {
		t.Fatal(err)
	}
	otherConv := seedConversation(t, pool, sessionID, otherID, otherPhone+"@s.whatsapp.net")
	unsaved := seedContact(t, pool, sessionID, "5511999990004@s.whatsapp.net", "5511999990004", "", time.Unix(12, 0).UTC())
	changes := collect(t, sessionID)

	saved, err := store.SaveContact(t.Context(), sessionID, SaveContactInput{Name: "Ana", PhoneNumber: phone})
	if err != nil {
		t.Fatal(err)
	}
	if saved.ID != id || saved.Revision != 2 || !saved.IsSaved || saved.DisplayName != "Ana" || saved.LocalName == nil || *saved.LocalName != "Ana" || saved.Name == nil || *saved.Name != "WA" || saved.Email != nil || saved.Annotations != nil {
		t.Fatalf("%+v", saved)
	}
	assertContactFields(t, pool, id, "Ana", "", "", true)
	if count(t, pool, `SELECT revision FROM wa_conversations WHERE id = $1`, conv) != 2 || count(t, pool, `SELECT revision FROM wa_conversations WHERE id = $1`, group) != 2 {
		t.Fatal("revision")
	}
	got := changes()
	if len(got) != 2 || got[0].ContactID != id || got[0].ConversationID != "" || got[1].ConversationID != conv || got[1].ContactID != "" {
		t.Fatalf("%+v", got)
	}
	if _, err := store.SaveContact(t.Context(), sessionID, SaveContactInput{Name: "Outra", PhoneNumber: phone}); !isConflict(err, apperr.CodeContactPhoneTaken, "This phone number is already saved in the contacts of this session") {
		t.Fatal(err)
	}
	assertContactFields(t, pool, id, "Ana", "", "", true)
	if len(changes()) != 2 {
		t.Fatalf("%+v", changes())
	}

	renamed, err := store.UpdateContact(t.Context(), sessionID, id, UpdateContactInput{Name: "Bia"})
	if err != nil {
		t.Fatal(err)
	}
	if renamed.Revision != 3 || !renamed.IsSaved || renamed.DisplayName != "Bia" || renamed.Email != nil || renamed.Name == nil || *renamed.Name != "WA" {
		t.Fatalf("%+v", renamed)
	}
	noted, err := store.UpdateContact(t.Context(), sessionID, id, UpdateContactInput{Name: "Bia", SetEmail: true, Email: strPtr("a@b.co"), SetAnnotations: true, Annotations: strPtr("nota")})
	if err != nil || noted.Email == nil || *noted.Email != "a@b.co" || noted.Annotations == nil || *noted.Annotations != "nota" || noted.Revision != 4 {
		t.Fatalf("%+v %v", noted, err)
	}
	cleared, err := store.UpdateContact(t.Context(), sessionID, id, UpdateContactInput{Name: "Bia", SetEmail: true, SetAnnotations: true})
	if err != nil || cleared.Email != nil || cleared.Annotations != nil || !cleared.IsSaved || cleared.Revision != 5 {
		t.Fatalf("%+v %v", cleared, err)
	}
	if _, err := store.UpdateContact(t.Context(), sessionID, unsaved, UpdateContactInput{Name: "Nope"}); !isNotFound(err, apperr.CodeContactNotFound, "Contact not found") {
		t.Fatal(err)
	}
	if _, err := store.UpdateContact(t.Context(), sessionID, "01900000-0000-7000-8000-000000000099", UpdateContactInput{Name: "Nope"}); !isNotFound(err, apperr.CodeContactNotFound, "Contact not found") {
		t.Fatal(err)
	}

	put, err := store.SaveExistingContact(t.Context(), sessionID, otherID, UpdateContactInput{Name: "Local"})
	if err != nil {
		t.Fatal(err)
	}
	if put.ID != otherID || !put.IsSaved || put.LocalName == nil || *put.LocalName != "Local" || put.Email == nil || *put.Email != "keep@x.co" || put.Annotations == nil || *put.Annotations != "note" || put.Revision != 2 {
		t.Fatalf("%+v", put)
	}
	if count(t, pool, `SELECT revision FROM wa_conversations WHERE id = $1`, otherConv) != 2 {
		t.Fatal("put revision")
	}
	if _, err := store.SaveExistingContact(t.Context(), sessionID, "01900000-0000-7000-8000-000000000098", UpdateContactInput{Name: "Missing"}); !isNotFound(err, apperr.CodeContactNotFound, "Contact not found") {
		t.Fatal(err)
	}

	removed, err := store.DeleteContact(t.Context(), sessionID, id)
	if err != nil {
		t.Fatal(err)
	}
	if removed.IsSaved || removed.LocalName != nil || removed.Email != nil || removed.Annotations != nil || removed.DisplayName != "WA" || removed.Revision != 6 {
		t.Fatalf("%+v", removed)
	}
	assertContactFields(t, pool, id, "", "", "", false)
	if count(t, pool, `SELECT revision FROM wa_conversations WHERE id = $1`, conv) != 6 || count(t, pool, `SELECT revision FROM wa_conversations WHERE id = $1`, group) != 6 {
		t.Fatal("delete revision")
	}
	if _, err := store.DeleteContact(t.Context(), sessionID, id); !isNotFound(err, apperr.CodeContactNotFound, "Contact not found") {
		t.Fatal(err)
	}
	if _, err := store.DeleteContact(t.Context(), sessionID, unsaved); !isNotFound(err, apperr.CodeContactNotFound, "Contact not found") {
		t.Fatal(err)
	}
	if _, err := store.UpdateContact(t.Context(), sessionID, id, UpdateContactInput{Name: "Again"}); !isNotFound(err, apperr.CodeContactNotFound, "Contact not found") {
		t.Fatal(err)
	}
	for _, change := range changes() {
		if change.ConversationID == group || change.SessionID != sessionID {
			t.Fatalf("%+v", change)
		}
	}
	listed, err := store.ListContacts(t.Context(), sessionID, "secret", ContactQuery{Limit: 50, Q: ""})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range listed.Data {
		if row.ID == id {
			t.Fatal("unsaved still listed")
		}
	}
	if len(listed.Data) != 2 {
		t.Fatal(savedIDs(listed.Data))
	}
}

func seedSavedContact(t *testing.T, pool *pgxpool.Pool, sessionID, id, jid, phone, lid string, saved bool, local, name, push string) {
	t.Helper()
	_, err := pool.Exec(t.Context(), `
		INSERT INTO wa_contacts (
			id, session_id, jid, phone_number, lid, is_saved, local_name, name, push_name, revision, created_at, updated_at
		) VALUES (
			$1,$2,$3, NULLIF($4, ''), NULLIF($5, ''), $6, NULLIF($7, ''), NULLIF($8, ''), NULLIF($9, ''), 1, now(), now()
		)`, id, sessionID, jid, phone, lid, saved, local, name, push)
	if err != nil {
		t.Fatal(err)
	}
}

func assertContactFields(t *testing.T, pool *pgxpool.Pool, id, local, email, annotations string, saved bool) {
	t.Helper()
	var gotLocal, gotEmail, gotAnnotations *string
	var gotSaved bool
	err := pool.QueryRow(t.Context(), `SELECT local_name, email, annotations, is_saved FROM wa_contacts WHERE id = $1`, id).Scan(&gotLocal, &gotEmail, &gotAnnotations, &gotSaved)
	if err != nil {
		t.Fatal(err)
	}
	if gotSaved != saved || !sameOpt(gotLocal, local) || !sameOpt(gotEmail, email) || !sameOpt(gotAnnotations, annotations) {
		t.Fatalf("local %v email %v annotations %v saved %v", gotLocal, gotEmail, gotAnnotations, gotSaved)
	}
}

func sameOpt(got *string, want string) bool {
	if want == "" {
		return got == nil
	}
	return got != nil && *got == want
}

func strPtr(value string) *string { return &value }

func savedIDs(rows []ContactDTO) []string {
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = row.ID
	}
	return out
}

func issuesOf(t *testing.T, err error) []apperr.Issue {
	t.Helper()
	var app *apperr.Error
	if !errors.As(err, &app) {
		t.Fatal(err)
	}
	return app.Issues
}

func isConflict(err error, code apperr.Code, message string) bool {
	var app *apperr.Error
	return errors.As(err, &app) && app.Status == 409 && app.Code == code && app.Message == message
}
