package httpapi

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
)

func TestDownloadRoute(t *testing.T) {
	logs := logging.Capture(t)
	pool := testdb.New(t)
	store, err := media.New(config.MediaStorage{Path: t.TempDir()}, "fs")
	if err != nil {
		t.Fatal(err)
	}
	svc := &media.Service{Pool: pool, Store: store, MaxBytes: 1 << 20}
	srv := New(sessionTestConfig(), pool, WithChat(chat.New(pool)), WithMedia(svc))
	t.Cleanup(srv.Close)
	session := fixtures.Session(t, pool, fixtures.SessionOpts{})
	conversation := fixtures.Conversation(t, pool, session.ID)
	message := fixtures.Message(t, pool, session.ID, conversation.ID)
	key, err := media.StorageKey(session.ID, conversation.ID, message.MessageID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Put(t.Context(), key, strings.NewReader("stored-bytes"), 12, "text/html"); err != nil {
		t.Fatal(err)
	}
	storage := store.Name()
	mediaID := insertChatMedia(t, pool, session.ID, conversation.ID, message.ID, &storage, &key)
	if _, err := pool.Exec(t.Context(), `UPDATE wa_message_media SET mime_type = 'text/html', file_name = 'página.html' WHERE id = $1`, mediaID); err != nil {
		t.Fatal(err)
	}
	link, err := svc.CreateDownload(t.Context(), session.ID, conversation.ID, mediaID)
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, token, byteRange string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, DownloadPath+token, nil)
		if byteRange != "" {
			req.Header.Set("Range", byteRange)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// None of these uses up a download.
	for _, method := range []string{http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete} {
		if got := call(method, link.Token, ""); got.Code != http.StatusNotFound || !strings.Contains(got.Body.String(), "ROUTE_NOT_FOUND") {
			t.Errorf("%s: %d %s", method, got.Code, got.Body)
		}
	}
	got := call(http.MethodGet, link.Token, "")
	head := got.Header()
	if got.Code != http.StatusOK || got.Body.String() != "stored-bytes" || head.Get("Cache-Control") != "private, no-store" || head.Get("RateLimit-Limit") != "100" {
		t.Fatalf("%d %s %v", got.Code, got.Body, head)
	}
	// A page from a stranger must not run on the address of the app.
	if head.Get("Content-Type") != "application/octet-stream" || head.Get("Content-Disposition") != "attachment; filename*=UTF-8''p%C3%A1gina.html" || head.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal(head)
	}
	if got = call(http.MethodGet, link.Token, "bytes=7-"); got.Code != http.StatusPartialContent || !bytes.Equal(got.Body.Bytes(), []byte("bytes")) {
		t.Fatalf("%d %s", got.Code, got.Body)
	}
	if got = call(http.MethodGet, link.Token, ""); got.Code != http.StatusOK {
		t.Fatalf("%d %s", got.Code, got.Body)
	}
	for _, token := range []string{link.Token, "zappaz_dl_wrong", "%ff"} {
		if got = call(http.MethodGet, token, ""); got.Code != http.StatusNotFound || !strings.Contains(got.Body.String(), "The download link is wrong, has expired or was used up") {
			t.Errorf("%s: %d %s", token, got.Code, got.Body)
		}
	}
	if text := logs.String(); strings.Contains(text, link.Token) || !strings.Contains(text, `"path":"`+DownloadPath+`[REDACTED]"`) {
		t.Fatal(text)
	}
}
