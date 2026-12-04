package httpapi

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMediaContent(t *testing.T) {
	pool := testdb.New(t)
	cfg := sessionTestConfig()
	accounts := auth.New(pool, cfg, WriteError, t.Context())
	store, err := media.New(config.MediaStorage{Path: t.TempDir()}, "fs")
	if err != nil {
		t.Fatal(err)
	}
	var downloads atomic.Int32
	svc := &media.Service{
		Pool:     pool,
		Store:    store,
		MaxBytes: 8 << 20,
		Download: func(context.Context, string, *normalize.Envelope, int64) (media.Payload, error) {
			downloads.Add(1)
			return media.Payload{}, errors.New("download")
		},
	}
	r := chi.NewRouter()
	r.Handle("/api/auth/*", accounts)
	MountMediaContent(r, accounts, newLimiter(t.Context()), svc)

	insertAccount(t, pool, "media-content@example.com", "password1", "USER")
	signIn := libraryCall(t, r, http.MethodPost, "/api/auth/sign-in/email", `{"email":"media-content@example.com","password":"password1"}`, nil)
	if signIn.Code != http.StatusOK {
		t.Fatalf("sign-in %d %s", signIn.Code, signIn.Body)
	}
	cookies := signIn.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("no cookie")
	}
	cookie := cookies[0]

	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: accountID(t, pool, "media-content@example.com")})
	conversation := fixtures.Conversation(t, pool, session.ID)
	message := fixtures.Message(t, pool, session.ID, conversation.ID)
	key, err := media.StorageKey(session.ID, conversation.ID, message.MessageID)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("stored-bytes")
	if err := store.Put(t.Context(), key, bytes.NewReader(payload), int64(len(payload)), "application/octet-stream"); err != nil {
		t.Fatal(err)
	}
	storage := store.Name()
	mediaID := insertChatMedia(t, pool, session.ID, conversation.ID, message.ID, &storage, &key)
	path := mediaContentPath(session.ID, conversation.ID, mediaID)

	anon := mediaContentCall(t, r, http.MethodGet, path, nil, "")
	if anon.Code != http.StatusUnauthorized {
		t.Fatalf("anon %d %s", anon.Code, anon.Body)
	}

	got := mediaContentCall(t, r, http.MethodGet, path, cookie, "")
	length := strconv.Itoa(len(payload))
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), payload) || got.Header().Get("Content-Type") != "application/octet-stream" || got.Header().Get("Accept-Ranges") != "bytes" || got.Header().Get("Content-Length") != length {
		t.Fatalf("get %d len %s type %q ranges %q body %q", got.Code, got.Header().Get("Content-Length"), got.Header().Get("Content-Type"), got.Header().Get("Accept-Ranges"), got.Body.Bytes())
	}
	if got.Header().Get("Content-Disposition") != "attachment; filename*=UTF-8''note.bin" {
		t.Fatalf("disposition %q", got.Header().Get("Content-Disposition"))
	}

	groupID := uuid.NewString()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, is_group, created_at, updated_at)
		VALUES ($1, $2, '120363000000000001@g.us', true, now(), now())`, groupID, session.ID); err != nil {
		t.Fatal(err)
	}
	groupMessage := fixtures.Message(t, pool, session.ID, groupID)
	groupMedia := insertChatMedia(t, pool, session.ID, groupID, groupMessage.ID, nil, nil)
	group := mediaContentCall(t, r, http.MethodGet, mediaContentPath(session.ID, groupID, groupMedia), cookie, "")
	if group.Code != http.StatusNotFound || !strings.Contains(group.Body.String(), "Media not found") {
		t.Fatalf("group %d %s", group.Code, group.Body)
	}

	head := mediaContentCall(t, r, http.MethodHead, path, cookie, "")
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != length {
		t.Fatalf("head %d len %q body %q", head.Code, head.Header().Get("Content-Length"), head.Body.Bytes())
	}
	if head.Header().Get("Content-Type") != got.Header().Get("Content-Type") || head.Header().Get("Accept-Ranges") != got.Header().Get("Accept-Ranges") {
		t.Fatalf("head type %q ranges %q", head.Header().Get("Content-Type"), head.Header().Get("Accept-Ranges"))
	}

	ranged := mediaContentCall(t, r, http.MethodGet, path, cookie, "bytes=0-0")
	if ranged.Code != http.StatusPartialContent || !bytes.Equal(ranged.Body.Bytes(), payload[:1]) {
		t.Fatalf("range %d body %q", ranged.Code, ranged.Body.Bytes())
	}
	if downloads.Load() != 0 {
		t.Fatalf("downloads %d", downloads.Load())
	}
}

func TestMountedMediaRoutes(t *testing.T) {
	pool := testdb.New(t)
	cfg := sessionTestConfig()
	cfg.MediaMaxFileSizeBytes = 8 << 20
	cfg.MediaMaxFileSizeMB = 8
	store, err := media.New(config.MediaStorage{Path: t.TempDir()}, "fs")
	if err != nil {
		t.Fatal(err)
	}
	svc := &media.Service{
		Pool: pool, Store: store, MaxBytes: cfg.MediaMaxFileSizeBytes,
		Download: func(context.Context, string, *normalize.Envelope, int64) (media.Payload, error) {
			return media.Payload{}, errors.New("download")
		},
	}
	srv := New(cfg, pool, WithChat(chat.New(pool)), WithMedia(svc))
	t.Cleanup(srv.Close)

	insertAccount(t, pool, "media-mount@example.com", "password1", "USER")
	cookie := sessionSignIn(t, srv, "media-mount@example.com")

	anon := sessionCall(t, srv, http.MethodGet, "/api/v1/media/limits", "", nil, "")
	if anon.Code != http.StatusUnauthorized {
		t.Fatalf("limits anon %d %s", anon.Code, anon.Body)
	}
	limits := sessionCall(t, srv, http.MethodGet, "/api/v1/media/limits", "", cookie, "")
	if limits.Code != http.StatusOK || !strings.Contains(limits.Body.String(), `"maxFileSizeBytes":8388608`) || !strings.Contains(limits.Body.String(), `"maxFileSizeMb":8`) {
		t.Fatalf("limits %d %s", limits.Code, limits.Body)
	}

	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: accountID(t, pool, "media-mount@example.com")})
	var status *string
	if err := pool.QueryRow(t.Context(), `SELECT status FROM wa_sessions WHERE id = $1`, session.ID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != nil && *status == "open" {
		t.Fatal("fixture session is open; the route would not prove the connected guard is absent")
	}
	conversation := fixtures.Conversation(t, pool, session.ID)
	message := fixtures.Message(t, pool, session.ID, conversation.ID)
	key, err := media.StorageKey(session.ID, conversation.ID, message.MessageID)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("mounted-bytes")
	if err := store.Put(t.Context(), key, bytes.NewReader(payload), int64(len(payload)), "image/png"); err != nil {
		t.Fatal(err)
	}
	storage := store.Name()
	mime := "image/png"
	name := "pic.png"
	mediaID := uuid.NewString()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_message_media (
			id, session_id, conversation_id, message_id, kind, mime_type, file_name, storage, key
		) VALUES ($1,$2,$3,$4,'image',$5,$6,$7,$8)`,
		mediaID, session.ID, conversation.ID, message.ID, mime, name, storage, key); err != nil {
		t.Fatal(err)
	}

	content := sessionCall(t, srv, http.MethodGet, mediaContentPath(session.ID, conversation.ID, mediaID), "", cookie, "")
	if content.Code != http.StatusOK || !bytes.Equal(content.Body.Bytes(), payload) {
		t.Fatalf("content %d %s", content.Code, content.Body)
	}
	binaryPath := "/api/v1/session/" + session.ID + "/message/" + message.MessageID + "/media/binary"
	binary := sessionCall(t, srv, http.MethodGet, binaryPath, "", cookie, "")
	if binary.Code != http.StatusOK || !bytes.Equal(binary.Body.Bytes(), payload) || strings.Contains(binary.Body.String(), "Session not connected") {
		t.Fatalf("binary %d %s", binary.Code, binary.Body)
	}
	missing := sessionCall(t, srv, http.MethodGet, mediaContentPath(session.ID, conversation.ID, mediaID), "", nil, "")
	if missing.Code != http.StatusUnauthorized {
		t.Fatalf("content anon %d %s", missing.Code, missing.Body)
	}
}

func insertChatMedia(t *testing.T, pool *pgxpool.Pool, sessionID, conversationID, messageRowID string, storage, key *string) string {
	t.Helper()
	mediaID := uuid.NewString()
	mime := "application/octet-stream"
	name := "note.bin"
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_message_media (
			id, session_id, conversation_id, message_id, kind, mime_type, file_name,
			thumbnail_base64, storage, key
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		mediaID, sessionID, conversationID, messageRowID, "document", mime, name, nil, storage, key); err != nil {
		t.Fatal(err)
	}
	return mediaID
}

func mediaContentPath(sessionID, conversationID, mediaID string) string {
	return "/api/v1/session/" + sessionID + "/conversations/" + conversationID + "/media/" + mediaID + "/content"
}

func mediaContentCall(t *testing.T, h http.Handler, method, path string, cookie *http.Cookie, spec string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if spec != "" {
		req.Header.Set("Range", spec)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	checkResponseSchema(t, method, path, rec)
	return rec
}
