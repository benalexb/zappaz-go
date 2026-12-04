package waapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMediaBytesStored(t *testing.T) {
	pool := testdb.New(t)
	disk := testDisk(t)
	body := []byte("stored-media-bytes")
	mime := "image/png"
	name := "pic.png"
	row := seedStored(t, pool, disk, body, &mime, &name, true, "local")
	h := mediaService(t, pool, disk)
	router := mountMedia(h, testAuth)
	url := mediaURL(row.sessionID, row.waID, "binary")

	rec := callMedia(router, http.MethodGet, url, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if !bytes.Equal(rec.Body.Bytes(), body) {
		t.Fatalf("body %q", rec.Body.Bytes())
	}
	if rec.Header().Get("Content-Type") != "image/png" {
		t.Fatal(rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("Content-Length") != strconv.Itoa(len(body)) {
		t.Fatal(rec.Header().Get("Content-Length"))
	}
	if rec.Header().Get("Content-Disposition") != "inline; filename*=UTF-8''pic.png" {
		t.Fatal(rec.Header().Get("Content-Disposition"))
	}

	rec = callMedia(router, http.MethodGet, mediaURL(row.sessionID, row.rowID, "binary"), true)
	requireHTTPError(t, rec, http.StatusNotFound, "NOT_FOUND", "Media unavailable or expired")

	rec = callMedia(router, http.MethodGet, mediaURL(row.sessionID, row.waID, "base64"), true)
	assertBase64(t, rec, body, &mime, &name)

	rec = callMedia(router, http.MethodHead, url, true)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("head %d %q", rec.Code, rec.Body.Bytes())
	}
	if rec.Header().Get("Content-Length") != strconv.Itoa(len(body)) {
		t.Fatal(rec.Header().Get("Content-Length"))
	}
	if rec.Header().Get("Content-Type") != "image/png" {
		t.Fatal(rec.Header().Get("Content-Type"))
	}
}

func TestMediaBytesMissing(t *testing.T) {
	pool := testdb.New(t)
	disk := testDisk(t)
	h := mediaService(t, pool, disk)
	router := mountMedia(h, testAuth)
	session := fixtures.Session(t, pool, fixtures.SessionOpts{})
	conv := fixtures.Conversation(t, pool, session.ID)
	msg := fixtures.Message(t, pool, session.ID, conv.ID)

	rec := callMedia(router, http.MethodGet, mediaURL(session.ID, "missing-wa-id", "binary"), true)
	requireHTTPError(t, rec, http.StatusNotFound, "NOT_FOUND", "Media unavailable or expired")

	rec = callMedia(router, http.MethodGet, mediaURL(session.ID, msg.MessageID, "base64"), true)
	requireHTTPError(t, rec, http.StatusNotFound, "NOT_FOUND", "Media unavailable or expired")
}

func TestMediaBytesGuardIsCaller(t *testing.T) {
	pool := testdb.New(t)
	h := mediaService(t, pool, testDisk(t))
	router := mountMedia(h, testAuth)
	url := "/api/v1/session/missing/message/missing/media/binary"

	rec := callMedia(router, http.MethodGet, url, false)
	if rec.Code != http.StatusUnauthorized || strings.Contains(rec.Body.String(), "Media unavailable") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	rec = callMedia(router, http.MethodHead, url, false)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("head %d %s", rec.Code, rec.Body.String())
	}
	rec = callMedia(router, http.MethodGet, url, true)
	requireHTTPError(t, rec, http.StatusNotFound, "NOT_FOUND", "Media unavailable or expired")
}

func TestMediaBytesMIME(t *testing.T) {
	pool := testdb.New(t)
	disk := testDisk(t)
	h := mediaService(t, pool, disk)
	router := mountMedia(h, testAuth)

	jpeg := []byte{0xFF, 0xD8, 0xFF, 0x00, 'Z', 'A', 'P'}
	emptyMIME := ""
	blob := "blob"
	row := seedStored(t, pool, disk, jpeg, &emptyMIME, &blob, false, "local")
	rec := callMedia(router, http.MethodGet, mediaURL(row.sessionID, row.waID, "base64"), true)
	assertBase64(t, rec, jpeg, strPtr("image/jpeg"), &blob)

	unknown := []byte{0x00, 0x01, 0x02, 0x03}
	note := "note.txt"
	row = seedStored(t, pool, disk, unknown, nil, &note, false, "local")
	rec = callMedia(router, http.MethodGet, mediaURL(row.sessionID, row.waID, "base64"), true)
	assertBase64(t, rec, unknown, strPtr("text/plain"), &note)

	kept := "application/octet-stream"
	hello := []byte("hello")
	row = seedStored(t, pool, disk, hello, &kept, &note, false, "local")
	rec = callMedia(router, http.MethodGet, mediaURL(row.sessionID, row.waID, "base64"), true)
	assertBase64(t, rec, hello, &kept, &note)

	secret := "secret-name.bin"
	row = seedStored(t, pool, disk, unknown, nil, &secret, false, "local")
	buf := logging.Capture(t)
	rec = callMedia(router, http.MethodGet, mediaURL(row.sessionID, row.waID, "base64"), true)
	assertBase64(t, rec, unknown, nil, &secret)
	logged := buf.String()
	if !strings.Contains(logged, "Media MIME type is unknown") || !strings.Contains(logged, row.sessionID) || !strings.Contains(logged, row.rowID) {
		t.Fatal(logged)
	}
	if strings.Contains(logged, "secret-name") || strings.Contains(logged, "http") {
		t.Fatal(logged)
	}
}

func TestMediaBytesErrors(t *testing.T) {
	pool := testdb.New(t)
	disk := testDisk(t)
	mime := "image/png"
	name := "a.png"
	row := seedStored(t, pool, disk, []byte("abc"), &mime, &name, false, "local")
	duplicateWAID(t, pool, row.sessionID, row.waID)
	router := mountMedia(mediaService(t, pool, disk), testAuth)
	rec := callMedia(router, http.MethodGet, mediaURL(row.sessionID, row.waID, "binary"), true)
	requireHTTPError(t, rec, http.StatusConflict, "AMBIGUOUS_MESSAGE_ID", "AMBIGUOUS_MESSAGE_ID: specify the conversation")

	changed := seedStored(t, pool, nil, nil, &mime, &name, false, "s3")
	rec = callMedia(router, http.MethodGet, mediaURL(changed.sessionID, changed.waID, "binary"), true)
	requireHTTPError(t, rec, http.StatusServiceUnavailable, "STORAGE_UNAVAILABLE", "Media storage configuration changed")

	broken := seedStored(t, pool, nil, nil, &mime, &name, false, "local")
	brokenRouter := mountMedia(mediaService(t, pool, errOpen{}), testAuth)
	rec = callMedia(brokenRouter, http.MethodGet, mediaURL(broken.sessionID, broken.waID, "base64"), true)
	requireHTTPError(t, rec, http.StatusInternalServerError, "INTERNAL_SERVER_ERROR", "Internal server error")
	if strings.Contains(rec.Body.String(), "disk read failed") {
		t.Fatal(rec.Body.String())
	}
}

func TestMediaBytesRoutes(t *testing.T) {
	r := chi.NewRouter()
	r.Get("/api/v1/session/{sessionId}/message/text", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	MountMedia(r, testAuth, MediaHandler{})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/session/s/message/text", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

type storedMedia struct {
	sessionID string
	rowID     string
	waID      string
}

func seedStored(t *testing.T, pool *pgxpool.Pool, disk media.Storage, body []byte, mime, fileName *string, group bool, storageName string) storedMedia {
	t.Helper()
	session := fixtures.Session(t, pool, fixtures.SessionOpts{})
	conv := fixtures.Conversation(t, pool, session.ID)
	if group {
		if _, err := pool.Exec(t.Context(), `UPDATE wa_conversations SET is_group = true WHERE id = $1`, conv.ID); err != nil {
			t.Fatal(err)
		}
	}
	msg := fixtures.Message(t, pool, session.ID, conv.ID)
	mediaID := uuid.NewString()
	key := "obj/" + mediaID
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_message_media (
			id, session_id, conversation_id, message_id, kind, mime_type, file_name, storage, key
		) VALUES ($1,$2,$3,$4,'document',$5,$6,$7,$8)`,
		mediaID, session.ID, conv.ID, msg.ID, mime, fileName, storageName, key); err != nil {
		t.Fatal(err)
	}
	if disk != nil {
		payload := body
		if payload == nil {
			payload = []byte{}
		}
		if err := disk.Put(t.Context(), key, bytes.NewReader(payload), int64(len(payload)), "application/octet-stream"); err != nil {
			t.Fatal(err)
		}
	}
	return storedMedia{sessionID: session.ID, rowID: msg.ID, waID: msg.MessageID}
}

func duplicateWAID(t *testing.T, pool *pgxpool.Pool, sessionID, waID string) {
	t.Helper()
	convID := uuid.NewString()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, is_group)
		VALUES ($1, $2, $3, false)`, convID, sessionID, convID+"@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_messages (id, session_id, conversation_id, message_id, raw_content)
		VALUES ($1, $2, $3, $4, '{}')`, uuid.NewString(), sessionID, convID, waID); err != nil {
		t.Fatal(err)
	}
}

func mediaService(t *testing.T, pool *pgxpool.Pool, disk media.Storage) MediaHandler {
	t.Helper()
	return MediaHandler{
		Messages: chat.New(pool),
		Media: &media.Service{
			Pool:     pool,
			Store:    disk,
			MaxBytes: 8 << 20,
			Download: func(context.Context, string, *normalize.Envelope, int64) (media.Payload, error) {
				t.Errorf("download")
				return media.Payload{}, errors.New("download")
			},
		},
	}
}

func testDisk(t *testing.T) media.Storage {
	t.Helper()
	disk, err := media.New(config.MediaStorage{Path: t.TempDir()}, "fs")
	if err != nil {
		t.Fatal(err)
	}
	return disk
}

func mountMedia(h MediaHandler, guard func(http.Handler) http.Handler) http.Handler {
	r := chi.NewRouter()
	MountMedia(r, guard, h)
	return r
}

func testAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Test-Auth") != "yes" {
			http.Error(w, "missing test auth", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func callMedia(h http.Handler, method, url string, auth bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, url, nil)
	if auth {
		req.Header.Set("X-Test-Auth", "yes")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func mediaURL(sessionID, messageID, kind string) string {
	return "/api/v1/session/" + sessionID + "/message/" + messageID + "/media/" + kind
}

func assertBase64(t *testing.T, rec *httptest.ResponseRecorder, body []byte, mime, fileName *string) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "application/json" {
		t.Fatal(rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("Content-Length") != "" {
		t.Fatal(rec.Header().Get("Content-Length"))
	}
	dec := json.NewDecoder(bytes.NewReader(rec.Body.Bytes()))
	dec.DisallowUnknownFields()
	var got struct {
		Status string `json:"status"`
		Data   struct {
			Media    string  `json:"media"`
			MimeType *string `json:"mimeType"`
			FileName *string `json:"fileName"`
		} `json:"data"`
	}
	if err := dec.Decode(&got); err != nil {
		t.Fatal(err, rec.Body.String())
	}
	if got.Status != "success" || !bytes.Equal(mustDecode(t, got.Data.Media), body) || !samePtr(got.Data.MimeType, mime) || !samePtr(got.Data.FileName, fileName) {
		t.Fatalf("status %s mime %v name %v body %s", got.Status, got.Data.MimeType, got.Data.FileName, rec.Body.String())
	}
}

func mustDecode(t *testing.T, raw string) []byte {
	t.Helper()
	decoded, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		t.Fatal(err)
	}
	return decoded
}

func samePtr(got, want *string) bool {
	if got == nil || want == nil {
		return got == nil && want == nil
	}
	return *got == *want
}

func strPtr(value string) *string { return &value }

type errOpen struct{}

func (errOpen) Name() string { return "local" }

func (errOpen) Put(context.Context, string, io.Reader, int64, string) error { return nil }

func (errOpen) Stat(context.Context, string) (media.ObjectInfo, error) {
	return media.ObjectInfo{Size: 1}, nil
}

func (errOpen) Open(context.Context, string) (media.Object, error) {
	return nil, errors.New("disk read failed")
}

func (errOpen) Delete(context.Context, string) error { return nil }

func (errOpen) DeletePrefix(context.Context, string) error { return nil }

func (errOpen) List(context.Context, func(media.ObjectInfo) error) error { return nil }
