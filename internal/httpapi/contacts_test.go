package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func TestContactRoutes(t *testing.T) {
	pool := testdb.New(t)
	cfg := sessionTestConfig()
	accounts := auth.New(pool, cfg, WriteError, t.Context())
	router := chi.NewRouter()
	router.Handle("/api/auth/*", accounts)
	MountContacts(router, accounts, newLimiter(t.Context()), chat.New(pool), cfg.ClientSecret)

	insertAccount(t, pool, "contacts@example.com", "password1", "USER")
	cookie := contactSignIn(t, router, "contacts@example.com")
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: accountID(t, pool, "contacts@example.com")})
	base := "/api/v1/session/" + session.ID + "/contacts"

	missing := contactCall(t, router, http.MethodGet, "/api/v1/session/missing/contacts", "", cookie)
	if missing.Code != http.StatusUnauthorized || !strings.Contains(missing.Body.String(), "Unknown session") {
		t.Fatalf("missing %d %s", missing.Code, missing.Body)
	}
	badLimit := contactCall(t, router, http.MethodGet, base+"?limit=0", "", cookie)
	if badLimit.Code != http.StatusBadRequest || !strings.Contains(badLimit.Body.String(), "Too small: expected number to be >=1") {
		t.Fatalf("limit %d %s", badLimit.Code, badLimit.Body)
	}
	empty := contactCall(t, router, http.MethodGet, base, "", cookie)
	if empty.Code != http.StatusOK || !strings.Contains(empty.Body.String(), `"data":[]`) || !strings.Contains(empty.Body.String(), `"nextCursor":null`) {
		t.Fatalf("empty %d %s", empty.Code, empty.Body)
	}
	badID := contactCall(t, router, http.MethodPatch, base+"/nope", `{`, cookie)
	if badID.Code != http.StatusBadRequest || !strings.Contains(badID.Body.String(), `"path":"contactId"`) || !strings.Contains(badID.Body.String(), "Invalid UUID") || strings.Contains(badID.Body.String(), "Invalid JSON") {
		t.Fatalf("bad id %d %s", badID.Code, badID.Body)
	}
	badPut := contactCall(t, router, http.MethodPut, base+"/nope", `{`, cookie)
	if badPut.Code != http.StatusBadRequest || !strings.Contains(badPut.Body.String(), "Invalid UUID") || strings.Contains(badPut.Body.String(), "Invalid JSON") {
		t.Fatalf("bad put %d %s", badPut.Code, badPut.Body)
	}
	badDelete := contactCall(t, router, http.MethodDelete, base+"/nope", "", cookie)
	if badDelete.Code != http.StatusBadRequest || !strings.Contains(badDelete.Body.String(), "Invalid UUID") {
		t.Fatalf("bad delete %d %s", badDelete.Code, badDelete.Body)
	}

	validID := "01900000-0000-7000-8000-000000000099"
	badJSON := contactCall(t, router, http.MethodPatch, base+"/"+validID, `{`, cookie)
	if badJSON.Code != http.StatusBadRequest || !strings.Contains(badJSON.Body.String(), "Invalid JSON") {
		t.Fatalf("json %d %s", badJSON.Code, badJSON.Body)
	}
	badPhone := contactCall(t, router, http.MethodPost, base, `{"name":"Ana","phoneNumber":"0123"}`, cookie)
	if badPhone.Code != http.StatusBadRequest || !strings.Contains(badPhone.Body.String(), "Informe o telefone com código do país e DDD") {
		t.Fatalf("phone %d %s", badPhone.Code, badPhone.Body)
	}

	created := contactCall(t, router, http.MethodPost, base, `{"name":"  Ana  ","email":"  a@b.co  ","annotations":"   ","phoneNumber":"+55 (11) 98888-7777"}`, cookie)
	if created.Code != http.StatusCreated {
		t.Fatalf("create %d %s", created.Code, created.Body)
	}
	body := decodeContact(t, created.Body.String())
	if body.Status != "success" || !body.Data.IsSaved || body.Data.DisplayName != "Ana" || body.Data.PhoneNumber == nil || *body.Data.PhoneNumber != "5511988887777" || body.Data.Email == nil || *body.Data.Email != "a@b.co" || body.Data.Annotations != nil {
		t.Fatalf("%+v", body.Data)
	}
	again := contactCall(t, router, http.MethodPost, base, `{"name":"Ana","phoneNumber":"5511988887777"}`, cookie)
	if again.Code != http.StatusConflict || !strings.Contains(again.Body.String(), "Este telefone já está salvo nos contatos desta sessão") {
		t.Fatalf("conflict %d %s", again.Code, again.Body)
	}

	patched := contactCall(t, router, http.MethodPatch, base+"/"+body.Data.ID, `{"name":"Bia"}`, cookie)
	if patched.Code != http.StatusOK {
		t.Fatalf("patch %d %s", patched.Code, patched.Body)
	}
	updated := decodeContact(t, patched.Body.String())
	if updated.Data.DisplayName != "Bia" || updated.Data.Email == nil || *updated.Data.Email != "a@b.co" || !updated.Data.IsSaved {
		t.Fatalf("%+v", updated.Data)
	}
	cleared := contactCall(t, router, http.MethodPatch, base+"/"+body.Data.ID, `{"name":"Bia","email":""}`, cookie)
	if cleared.Code != http.StatusOK {
		t.Fatalf("clear %d %s", cleared.Code, cleared.Body)
	}
	clearedBody := decodeContact(t, cleared.Body.String())
	if clearedBody.Data.Email != nil || !clearedBody.Data.IsSaved {
		t.Fatalf("%+v", clearedBody.Data)
	}

	unsaved := uuid.NewString()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_contacts (id, session_id, jid, phone_number, email, annotations, revision, created_at, updated_at)
		VALUES ($1,$2,$3,$4,'keep@x.co','note',1,now(),now())`, unsaved, session.ID, "5511999990008@s.whatsapp.net", "5511999990008"); err != nil {
		t.Fatal(err)
	}
	miss := contactCall(t, router, http.MethodPatch, base+"/"+unsaved, `{"name":"Nope"}`, cookie)
	if miss.Code != http.StatusNotFound || !strings.Contains(miss.Body.String(), "Contato não encontrado") {
		t.Fatalf("unsaved patch %d %s", miss.Code, miss.Body)
	}
	put := contactCall(t, router, http.MethodPut, base+"/"+unsaved, `{"name":"Local"}`, cookie)
	if put.Code != http.StatusOK {
		t.Fatalf("put %d %s", put.Code, put.Body)
	}
	putBody := decodeContact(t, put.Body.String())
	if !putBody.Data.IsSaved || putBody.Data.LocalName == nil || *putBody.Data.LocalName != "Local" || putBody.Data.Email == nil || *putBody.Data.Email != "keep@x.co" || putBody.Data.Annotations == nil || *putBody.Data.Annotations != "note" {
		t.Fatalf("%+v", putBody.Data)
	}
	removed := contactCall(t, router, http.MethodDelete, base+"/"+body.Data.ID, "", cookie)
	if removed.Code != http.StatusOK {
		t.Fatalf("delete %d %s", removed.Code, removed.Body)
	}
	removedBody := decodeContact(t, removed.Body.String())
	if removedBody.Data.IsSaved || removedBody.Data.LocalName != nil || removedBody.Data.Email != nil || removedBody.Data.Annotations != nil {
		t.Fatalf("%+v", removedBody.Data)
	}
	gone := contactCall(t, router, http.MethodDelete, base+"/"+body.Data.ID, "", cookie)
	if gone.Code != http.StatusNotFound || !strings.Contains(gone.Body.String(), "Contato não encontrado") {
		t.Fatalf("gone %d %s", gone.Code, gone.Body)
	}
	listed := contactCall(t, router, http.MethodGet, base+"?q=", "", cookie)
	if listed.Code != http.StatusOK || strings.Contains(listed.Body.String(), body.Data.ID) || !strings.Contains(listed.Body.String(), unsaved) {
		t.Fatalf("list %d %s", listed.Code, listed.Body)
	}
}

func contactSignIn(t *testing.T, h http.Handler, email string) *http.Cookie {
	t.Helper()
	res := contactCall(t, h, http.MethodPost, "/api/auth/sign-in/email", `{"email":"`+email+`","password":"password1"}`, nil)
	if res.Code != http.StatusOK {
		t.Fatalf("sign-in %d %s", res.Code, res.Body)
	}
	cookies := res.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("no cookie")
	}
	return cookies[0]
}

func contactCall(t *testing.T, h http.Handler, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("Origin", "http://localhost:3001")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	checkResponseSchema(t, method, path, rec)
	return rec
}

type contactResponse struct {
	Status string          `json:"status"`
	Data   chat.ContactDTO `json:"data"`
}

func decodeContact(t *testing.T, raw string) contactResponse {
	t.Helper()
	var body contactResponse
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatal(err, raw)
	}
	return body
}
