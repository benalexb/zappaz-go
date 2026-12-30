package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestRetrieveStorageHit(t *testing.T) {
	row := insertMedia(t, "document", nil, strPtr("local"), strPtr("k1"))
	store := newMemStore("local")
	store.objs = map[string][]byte{"k1": []byte("cached")}
	var calls atomic.Int32
	svc := row.service(store, 8<<20, func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
		calls.Add(1)
		return Payload{}, errors.New("download")
	})
	file, err := svc.Retrieve(t.Context(), row.sessionID, row.conversationID, row.mediaID, true)
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 0 || store.statCount() != 1 || store.openCount() != 0 {
		t.Fatalf("calls %d stats %d opens %d", calls.Load(), store.statCount(), store.openCount())
	}
	if string(readAll(t, file)) != "cached" || file.Size != 6 {
		t.Fatalf("size %d body %q", file.Size, readAll(t, file))
	}
	if file.MimeType == nil || *file.MimeType != "application/octet-stream" || file.FileName == nil || *file.FileName != "note.bin" {
		t.Fatalf("mime %v name %v", file.MimeType, file.FileName)
	}
	file.Release()
	if _, err := store.Stat(t.Context(), "k1"); err != nil {
		t.Fatal(err)
	}
}

func TestRetrieveStorageNameMismatch(t *testing.T) {
	row := insertMedia(t, "document", nil, strPtr("s3"), strPtr("k1"))
	store := newMemStore("local")
	var calls atomic.Int32
	svc := row.service(store, 8<<20, rejectDownload(&calls))
	_, err := svc.Retrieve(t.Context(), row.sessionID, row.conversationID, row.mediaID, false)
	mustApp(t, err, http.StatusServiceUnavailable, apperr.CodeStorageUnavailable, "Media storage configuration changed")
	if calls.Load() != 0 || store.statCount() != 0 {
		t.Fatalf("calls %d stats %d", calls.Load(), store.statCount())
	}
}

func TestRetrieveStoredTooLarge(t *testing.T) {
	row := insertMedia(t, "document", nil, strPtr("local"), strPtr("big"))
	store := newMemStore("local")
	maxBytes := int64(1 << 20)
	store.objs = map[string][]byte{"big": make([]byte, maxBytes+1)}
	var calls atomic.Int32
	svc := row.service(store, maxBytes, rejectDownload(&calls))
	_, err := svc.Retrieve(t.Context(), row.sessionID, row.conversationID, row.mediaID, false)
	mustApp(t, err, http.StatusRequestEntityTooLarge, apperr.CodePayloadTooLarge, "Media exceeds 1 MiB")
	if calls.Load() != 0 || store.openCount() != 0 {
		t.Fatalf("calls %d opens %d", calls.Load(), store.openCount())
	}
}

func TestRetrieveStorageStatError(t *testing.T) {
	row := insertMedia(t, "document", nil, strPtr("local"), strPtr("k1"))
	store := newMemStore("local")
	statErr := errors.New("disk offline")
	store.statErr = statErr
	var calls atomic.Int32
	svc := row.service(store, 8<<20, rejectDownload(&calls))
	_, err := svc.Retrieve(t.Context(), row.sessionID, row.conversationID, row.mediaID, false)
	mustApp(t, err, http.StatusServiceUnavailable, apperr.CodeStorageUnavailable, "Media storage is unavailable")
	if !errors.Is(err, statErr) {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatal(calls.Load())
	}
}

func TestRetrieveMissingObjectDownloads(t *testing.T) {
	row := insertMedia(t, "document", nil, strPtr("local"), strPtr("absent"))
	row.openSession(t)
	store := newMemStore("local")
	var calls atomic.Int32
	svc := row.service(store, 8<<20, func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
		calls.Add(1)
		return tempPayload(t, []byte("fetched")), nil
	})
	file, err := svc.Retrieve(t.Context(), row.sessionID, row.conversationID, row.mediaID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Release()
	if calls.Load() != 1 || string(readAll(t, file)) != "fetched" {
		t.Fatalf("calls %d", calls.Load())
	}
}

func TestRetrieveSessionNotReady(t *testing.T) {
	row := insertMedia(t, "document", nil, nil, nil)
	var calls atomic.Int32
	svc := row.service(nil, 8<<20, rejectDownload(&calls))
	if _, err := row.pool.Exec(t.Context(), `UPDATE wa_sessions SET enabled = false WHERE id = $1`, row.sessionID); err != nil {
		t.Fatal(err)
	}
	_, err := svc.Retrieve(t.Context(), row.sessionID, row.conversationID, row.mediaID, true)
	mustApp(t, err, http.StatusConflict, apperr.CodeSessionNotEnabled, "Session is disabled")
	if _, err := row.pool.Exec(t.Context(), `UPDATE wa_sessions SET enabled = true, status = 'close' WHERE id = $1`, row.sessionID); err != nil {
		t.Fatal(err)
	}
	_, err = svc.Retrieve(t.Context(), row.sessionID, row.conversationID, row.mediaID, true)
	mustApp(t, err, http.StatusConflict, apperr.CodeSessionNotConnected, "Session is disconnected")
	if calls.Load() != 0 {
		t.Fatal(calls.Load())
	}
}

func TestRetrieveDownloadUnavailable(t *testing.T) {
	buf := logging.Capture(t)
	row := insertMedia(t, "document", nil, nil, nil)
	row.openSession(t)
	const secret = "secret-media-path"
	svc := row.service(nil, 8<<20, func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
		return Payload{}, errors.New("fetch https://cdn.example/" + secret + " expired")
	})
	_, err := svc.Retrieve(t.Context(), row.sessionID, row.conversationID, row.mediaID, false)
	mustApp(t, err, http.StatusNotFound, apperr.CodeMediaUnavailable, "Media is no longer available")
	logged := buf.String()
	if !strings.Contains(logged, "Error fetching media message") || !strings.Contains(logged, "[media URL]") || strings.Contains(logged, secret) {
		t.Fatal(logged)
	}
	if strings.Contains(logged, row.waMessageID) || !strings.Contains(logged, row.messageRowID) {
		t.Fatal(logged)
	}
	limited := apperr.RateLimited("Resource capacity exceeded; retry later")
	svc.Download = func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
		return Payload{}, limited
	}
	_, err = svc.Retrieve(t.Context(), row.sessionID, row.conversationID, row.mediaID, false)
	if !errors.Is(err, limited) {
		t.Fatal(err)
	}
}

func TestRetrievePersists(t *testing.T) {
	row := insertMedia(t, "document", nil, nil, nil)
	row.openSession(t)
	store := newMemStore("local")
	beforeMedia, beforeMessage, beforeConversation := row.revisions(t)
	var got []events.ChatChange
	stop := events.Default().SubscribeChat(func(change events.ChatChange) {
		if change.SessionID != row.sessionID || change.MediaID != row.mediaID {
			return
		}
		got = append(got, change)
	})
	t.Cleanup(stop)
	svc := row.service(store, 8<<20, func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
		return tempPayload(t, []byte("persisted")), nil
	})
	file, err := svc.Retrieve(t.Context(), row.sessionID, row.conversationID, row.mediaID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Release()
	if string(readAll(t, file)) != "persisted" {
		t.Fatal(string(readAll(t, file)))
	}
	row.waitStored(t)
	mediaRev, messageRev, conversationRev := row.revisions(t)
	if mediaRev != beforeMedia+2 || messageRev != beforeMessage+2 || conversationRev != beforeConversation+2 {
		t.Fatalf("revisions media %d message %d conversation %d", mediaRev, messageRev, conversationRev)
	}
	wantKey, err := StorageKey(row.sessionID, row.conversationID, row.waMessageID)
	if err != nil {
		t.Fatal(err)
	}
	var storage, key, status string
	var persisted *time.Time
	if err := row.pool.QueryRow(t.Context(), `
		SELECT storage, key, storage_status, persisted_at FROM wa_message_media WHERE id = $1`, row.mediaID).
		Scan(&storage, &key, &status, &persisted); err != nil {
		t.Fatal(err)
	}
	if storage != "local" || key != wantKey || status != "ready" || persisted == nil {
		t.Fatalf("storage %s key %s status %s persisted %v", storage, key, status, persisted)
	}
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	for _, change := range got {
		if change.Source != events.SourceUpdate || change.ConversationID != row.conversationID || change.MessageID != row.messageRowID || change.MediaID != row.mediaID {
			t.Fatalf("%+v", change)
		}
	}
}

func TestRetrievePersistenceFailure(t *testing.T) {
	row := insertMedia(t, "document", nil, nil, nil)
	row.openSession(t)
	store := newMemStore("local")
	store.putErr = errors.New("disk full")
	beforeMedia, beforeMessage, beforeConversation := row.revisions(t)
	svc := row.service(store, 8<<20, func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
		return tempPayload(t, []byte("kept")), nil
	})
	file, err := svc.Retrieve(t.Context(), row.sessionID, row.conversationID, row.mediaID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Release()
	row.waitStored(t)
	if string(readAll(t, file)) != "kept" || store.putCount() != 1 {
		t.Fatalf("puts %d", store.putCount())
	}
	mediaRev, messageRev, conversationRev := row.revisions(t)
	if mediaRev != beforeMedia+2 || messageRev != beforeMessage+2 || conversationRev != beforeConversation+2 {
		t.Fatalf("revisions media %d message %d conversation %d", mediaRev, messageRev, conversationRev)
	}
	var status string
	var storage, key *string
	if err := row.pool.QueryRow(t.Context(), `
		SELECT storage_status, storage, key FROM wa_message_media WHERE id = $1`, row.mediaID).
		Scan(&status, &storage, &key); err != nil {
		t.Fatal(err)
	}
	if status != "failed" || storage != nil || key != nil {
		t.Fatalf("status %s storage %v key %v", status, storage, key)
	}
}

func TestRetrieveDeletedDuringDownload(t *testing.T) {
	row := insertMedia(t, "document", nil, nil, nil)
	row.openSession(t)
	store := newMemStore("local")
	var calls atomic.Int32
	var path string
	svc := row.service(store, 8<<20, func(ctx context.Context, _ string, _ *normalize.Envelope, _ int64) (Payload, error) {
		calls.Add(1)
		if _, err := row.pool.Exec(ctx, `UPDATE wa_messages SET deleted_at = now() WHERE id = $1`, row.messageRowID); err != nil {
			return Payload{}, err
		}
		payload := tempPayload(t, []byte("late"))
		path = payload.Path
		return payload, nil
	})
	_, err := svc.Retrieve(t.Context(), row.sessionID, row.conversationID, row.mediaID, false)
	mustApp(t, err, http.StatusNotFound, apperr.CodeNotFound, "Media not found")
	row.waitStored(t)
	if calls.Load() != 1 || store.putCount() != 0 {
		t.Fatalf("calls %d puts %d", calls.Load(), store.putCount())
	}
	if path == "" {
		t.Fatal("missing temp path")
	}
	waitUntil(t, func() bool { _, err := os.Stat(path); return os.IsNotExist(err) })
}

func TestRetrieveConcurrentCallers(t *testing.T) {
	row := insertMedia(t, "document", nil, nil, nil)
	row.openSession(t)
	payload, path := tempPayloadPath(t, []byte("shared-bytes"))
	var calls atomic.Int32
	gate := make(chan struct{})
	var closeGate sync.Once
	unblock := func() { closeGate.Do(func() { close(gate) }) }
	t.Cleanup(unblock)
	svc := row.service(nil, 8<<20, func(ctx context.Context, _ string, _ *normalize.Envelope, _ int64) (Payload, error) {
		if calls.Add(1) == 1 {
			select {
			case <-gate:
			case <-ctx.Done():
				return Payload{}, ctx.Err()
			}
		}
		return payload, nil
	})
	type result struct {
		file *File
		err  error
	}
	results := make(chan result, 2)
	go func() {
		file, err := svc.Retrieve(t.Context(), row.sessionID, row.conversationID, row.mediaID, true)
		results <- result{file, err}
	}()
	waitUntil(t, func() bool { return calls.Load() == 1 })
	go func() {
		file, err := svc.Retrieve(t.Context(), row.sessionID, row.conversationID, row.mediaID, true)
		results <- result{file, err}
	}()
	waitUntil(t, func() bool { return row.callers() == 2 })
	unblock()
	first := <-results
	second := <-results
	if first.err != nil || second.err != nil {
		t.Fatal(first.err, second.err)
	}
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
	if string(readAll(t, first.file)) != "shared-bytes" || string(readAll(t, second.file)) != "shared-bytes" {
		t.Fatal("body")
	}
	first.file.Release()
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if string(readAll(t, second.file)) != "shared-bytes" {
		t.Fatal("gone after first release")
	}
	second.file.Release()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

type retrieved struct {
	file *File
	err  error
}

func (f mediaFixture) retrieve(ctx context.Context, svc *Service) <-chan retrieved {
	done := make(chan retrieved, 1)
	go func() {
		file, err := svc.Retrieve(ctx, f.sessionID, f.conversationID, f.mediaID, true)
		done <- retrieved{file, err}
	}()
	return done
}

// One download for two clients. Whichever leaves, the other gets the file, and the one that leaves does not wait.
func TestRetrieveCallerLeaves(t *testing.T) {
	for _, tc := range []struct {
		name  string
		leave int
	}{{"the first", 0}, {"the second", 1}} {
		t.Run(tc.name, func(t *testing.T) {
			row := insertMedia(t, "video", nil, nil, nil)
			row.openSession(t)
			payload, path := tempPayloadPath(t, []byte("the video"))
			var calls atomic.Int32
			gate := make(chan struct{})
			svc := row.service(nil, 8<<20, func(ctx context.Context, _ string, _ *normalize.Envelope, _ int64) (Payload, error) {
				calls.Add(1)
				select {
				case <-gate:
					return payload, nil
				case <-ctx.Done():
					return Payload{}, ctx.Err()
				}
			})
			var done [2]<-chan retrieved
			var cancel [2]context.CancelFunc
			for i := range done {
				var ctx context.Context
				ctx, cancel[i] = context.WithCancel(t.Context())
				defer cancel[i]()
				done[i] = row.retrieve(ctx, svc)
				waitUntil(t, func() bool { return row.callers() == i+1 })
			}
			cancel[tc.leave]()
			left := <-done[tc.leave] // the gate is still closed
			mustApp(t, left.err, http.StatusRequestTimeout, apperr.CodeRequestTimeout, "The request ended before the file was ready")
			if !errors.Is(left.err, context.Canceled) {
				t.Fatal(left.err)
			}
			close(gate)
			stayed := <-done[1-tc.leave]
			if stayed.err != nil {
				t.Fatal(stayed.err)
			}
			if got := string(readAll(t, stayed.file)); got != "the video" || calls.Load() != 1 {
				t.Fatal(got, calls.Load())
			}
			stayed.file.Release()
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal(err)
			}
		})
	}
}

// When the last client leaves, the download is canceled. One that ends anyway leaves no temp file behind, and does not
// get in the way of the next client.
func TestRetrieveAllCallersLeave(t *testing.T) {
	row := insertMedia(t, "video", nil, nil, nil)
	row.openSession(t)
	late, latePath := tempPayloadPath(t, []byte("too late"))
	var calls atomic.Int32
	canceled := make(chan struct{})
	gate := make(chan struct{})
	svc := row.service(nil, 8<<20, func(ctx context.Context, _ string, _ *normalize.Envelope, _ int64) (Payload, error) {
		if calls.Add(1) > 1 {
			return tempPayload(t, []byte("the video")), nil
		}
		<-ctx.Done()
		close(canceled)
		<-gate
		return late, nil
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	first, second := row.retrieve(ctx, svc), row.retrieve(ctx, svc)
	waitUntil(t, func() bool { return row.callers() == 2 && calls.Load() == 1 })
	cancel()
	for _, done := range []<-chan retrieved{first, second} {
		if got := <-done; !errors.Is(got.err, context.Canceled) {
			t.Fatal(got.err)
		}
	}
	<-canceled
	next := <-row.retrieve(t.Context(), svc)
	if next.err != nil {
		t.Fatal(next.err)
	}
	close(gate)
	waitUntil(t, func() bool { _, err := os.Stat(latePath); return os.IsNotExist(err) })
	if got := string(readAll(t, next.file)); got != "the video" || calls.Load() != 2 {
		t.Fatal(got, calls.Load())
	}
	next.file.Release()
}

// The storage counts as a caller: the copy is completed after the clients have their file, or have left.
func TestRetrieveLeftWhileStoring(t *testing.T) {
	logs := logging.Capture(t)
	row := insertMedia(t, "video", nil, nil, nil)
	row.openSession(t)
	store := newGatedStore()
	payload, path := tempPayloadPath(t, []byte("the video"))
	var calls atomic.Int32
	svc := row.service(store, 8<<20, func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
		calls.Add(1)
		return payload, nil
	})
	first := <-row.retrieve(t.Context(), svc)
	if first.err != nil {
		t.Fatal(first.err)
	}
	<-store.entered
	if got, status := string(readAll(t, first.file)), row.storageStatus(t); got != "the video" || status != "pending" {
		t.Fatal(got, status)
	}
	first.file.Release()
	// Somebody who comes now shares the file that is being stored.
	second := <-row.retrieve(t.Context(), svc)
	if second.err != nil || string(readAll(t, second.file)) != "the video" || calls.Load() != 1 {
		t.Fatal(second.err, calls.Load())
	}
	second.file.Release()
	// The upload can take long, so it must not keep a chat from being deleted.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := WithConversationMediaLock(ctx, row.pool, row.sessionID, row.conversationID, func(context.Context, pgx.Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	close(store.gate)
	row.waitStored(t)
	if status := row.storageStatus(t); status != "ready" || store.putCount() != 1 {
		t.Fatal(status, store.putCount())
	}
	waitUntil(t, func() bool { _, err := os.Stat(path); return os.IsNotExist(err) })
	if logged := logs.String(); strings.Contains(logged, `"level":"ERROR"`) {
		t.Fatal(logged)
	}
}

// A copy must not outlive its message, also when the message goes while the copy is made.
func TestRetrieveDeletedWhileStoring(t *testing.T) {
	for _, tc := range []struct {
		name string
		back bool
		want int // objects
	}{
		{"deleted", false, 0},
		// A new login brings the message back. Its media row is new, but the key is the same, so the object can be the
		// copy of that row.
		{"back again", true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := insertMedia(t, "video", nil, nil, nil)
			row.openSession(t)
			store := newGatedStore()
			svc := row.service(store, 8<<20, func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
				return tempPayload(t, []byte("the video")), nil
			})
			first := <-row.retrieve(t.Context(), svc)
			if first.err != nil {
				t.Fatal(first.err)
			}
			defer first.file.Release()
			<-store.entered
			query := `UPDATE wa_messages SET deleted_at = now() WHERE id = $1`
			if tc.back {
				query = `DELETE FROM wa_message_media WHERE message_id = $1`
			}
			if _, err := row.pool.Exec(t.Context(), query, row.messageRowID); err != nil {
				t.Fatal(err)
			}
			second := <-row.retrieve(t.Context(), svc)
			mustApp(t, second.err, http.StatusNotFound, apperr.CodeNotFound, "Media not found")
			close(store.gate)
			row.waitStored(t)
			if n := store.objects(); n != tc.want {
				t.Fatal(n)
			}
		})
	}
}

// With too many files being stored, a client waits for a place, as a brake, but not for long.
func TestRetrieveManyStoring(t *testing.T) {
	old := storingPlaceTimeout
	defer func() { storingPlaceTimeout = old }()
	for _, tc := range []struct {
		name    string
		timeout time.Duration
		free    bool
		leave   bool
		want    string
	}{
		{"a place in time", time.Minute, true, false, "ready"},
		{"no place in time", 300 * time.Millisecond, false, false, "not_saved"},
		{"client leaves", time.Minute, false, true, "not_saved"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			storingPlaceTimeout = tc.timeout
			for range maxStoring {
				storingPlaces <- struct{}{}
			}
			busy := maxStoring
			defer func() {
				for range busy {
					<-storingPlaces
				}
			}()
			row := insertMedia(t, "video", nil, nil, nil)
			row.openSession(t)
			store := newMemStore("local")
			payload, path := tempPayloadPath(t, []byte("the video"))
			svc := row.service(store, 8<<20, func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
				return payload, nil
			})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := row.retrieve(ctx, svc)
			select {
			case got := <-done:
				t.Fatal("did not wait", got.err)
			case <-time.After(200 * time.Millisecond):
			}
			retrievalsMu.Lock()
			r := retrievals[retrieveKey(row.sessionID, row.conversationID, row.mediaID)]
			retrievalsMu.Unlock()
			if tc.free {
				<-storingPlaces
				busy--
			}
			if tc.leave {
				cancel()
			}
			got := <-done
			if tc.leave {
				mustApp(t, got.err, http.StatusRequestTimeout, apperr.CodeRequestTimeout, "The request ended before the file was ready")
			} else {
				if got.err != nil || string(readAll(t, got.file)) != "the video" {
					t.Fatal(got.err)
				}
				got.file.Release()
			}
			<-r.ended
			waitUntil(t, func() bool { _, err := os.Stat(path); return os.IsNotExist(err) })
			if status := row.storageStatus(t); status != tc.want || store.putCount() != map[bool]int{true: 1}[tc.free] {
				t.Fatal(status, store.putCount())
			}
			if len(storingPlaces) != busy {
				t.Fatal(len(storingPlaces), busy)
			}
		})
	}
}

// The lock of a session can be held for seconds. The copies that wait for it must leave connections for everybody else.
func TestStoringLeavesConnections(t *testing.T) {
	first := insertMedia(t, "video", nil, nil, nil)
	cfg := first.pool.Config()
	cfg.MaxConns = 20 // as in production
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	first.pool = pool
	first.openSession(t)
	rows := []mediaFixture{first}
	for range 9 {
		rows = append(rows, first.another(t))
	}
	store := newMemStore("local")
	svc := first.service(store, 8<<20, func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
		return tempPayload(t, []byte("the video")), nil
	})
	used := func() int32 { return first.pool.Stat().AcquiredConns() }
	hold := func(lock func(func(context.Context, pgx.Tx) error) error, busy func()) {
		t.Helper()
		if err := lock(func(context.Context, pgx.Tx) error {
			busy()
			waitUntil(t, func() bool { return len(storingTx) == cap(storingTx) })
			time.Sleep(200 * time.Millisecond)
			if n := used(); n > int32(cap(storingTx))+1 { //nolint:gosec // 4
				t.Errorf("%d connections", n)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	// The first step of the copies.
	hold(func(fn func(context.Context, pgx.Tx) error) error {
		return svc.chatTx(t.Context(), first.sessionID, fn)
	}, func() {
		for _, row := range rows {
			got := <-row.retrieve(t.Context(), svc)
			if got.err != nil {
				t.Fatal(got.err)
			}
			got.file.Release()
		}
	})
	for _, row := range rows {
		row.waitStored(t)
		if status := row.storageStatus(t); status != "ready" {
			t.Fatal(status)
		}
	}
	// The last one, behind the deletion of the chat.
	settled := make(chan error, len(rows))
	hold(func(fn func(context.Context, pgx.Tx) error) error {
		return WithConversationMediaLock(t.Context(), first.pool, first.sessionID, first.conversationID, fn)
	}, func() {
		for range rows {
			go func() {
				settled <- svc.settle(t.Context(), first.sessionID, first.conversationID, func(context.Context, pgx.Tx) error { return nil })
			}()
		}
		// Who waits for a connection can still be canceled.
		waitUntil(t, func() bool { return len(storingTx) == cap(storingTx) })
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		if err := svc.storeTx(ctx, first.sessionID, nil); !errors.Is(err, context.DeadlineExceeded) {
			t.Error(err)
		}
	})
	for range rows {
		if err := <-settled; err != nil {
			t.Fatal(err)
		}
	}
	// Previews are written under the same lock.
	hold(func(fn func(context.Context, pgx.Tx) error) error {
		return svc.chatTx(t.Context(), first.sessionID, fn)
	}, func() {
		for _, row := range rows {
			go func() {
				_, err := svc.writeThumb(t.Context(), row.sessionID, row.conversationID, mediaRow{id: row.mediaID, messageRowID: row.messageRowID}, Thumb{Base64: "eA==", MIME: "image/jpeg"})
				settled <- err
			}()
		}
	})
	for range rows {
		if err := <-settled; err != nil {
			t.Fatal(err)
		}
	}
	if len(storingTx) != 0 {
		t.Fatal(len(storingTx))
	}
}

// The process ends only when all database connections are back, so a canceled copy cannot wait for a lock for long.
func TestStopStoringBehindLock(t *testing.T) {
	row := insertMedia(t, "video", nil, nil, nil)
	row.openSession(t)
	store := newGatedStore()
	svc := row.service(store, 8<<20, func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
		return tempPayload(t, []byte("the video")), nil
	})
	got := <-row.retrieve(t.Context(), svc)
	if got.err != nil {
		t.Fatal(got.err)
	}
	got.file.Release()
	<-store.entered
	err := WithConversationMediaLock(t.Context(), row.pool, row.sessionID, row.conversationID, func(context.Context, pgx.Tx) error {
		close(store.gate)
		waitUntil(t, func() bool { return len(storingTx) == 1 && store.putCount() == 1 })
		start := time.Now()
		const grace = settleTimeout + time.Second
		StopStoring(grace)
		if took := time.Since(start); took < grace+settleTimeout || took > 2*grace-100*time.Millisecond || !row.stored() {
			t.Error(took, row.stored())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if status := row.storageStatus(t); status != "failed" {
		t.Fatal(status)
	}
}

// lateStore has the object although Put fails, as when the answer of S3 is lost.
type lateStore struct {
	*gatedStore
}

func (s lateStore) Put(ctx context.Context, key string, r io.Reader, size int64, mime string) error {
	err := s.gatedStore.Put(ctx, key, r, size, mime)
	if err == nil {
		return errors.New("connection reset")
	}
	return errors.Join(err, s.memStore.Put(context.WithoutCancel(ctx), key, r, size, mime))
}

// A failed or canceled upload can still have left the object, which must not outlive the message either.
func TestRetrieveDeletedAndFailed(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		row := insertMedia(t, "video", nil, nil, nil)
		row.openSession(t)
		store := lateStore{newGatedStore()}
		svc := row.service(store, 8<<20, func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
			return tempPayload(t, []byte("the video")), nil
		})
		got := <-row.retrieve(t.Context(), svc)
		if got.err != nil {
			t.Fatal(got.err)
		}
		got.file.Release()
		<-store.entered
		if _, err := row.pool.Exec(t.Context(), `UPDATE wa_messages SET deleted_at = now() WHERE id = $1`, row.messageRowID); err != nil {
			t.Fatal(err)
		}
		if canceled {
			StopStoring(0)
		} else {
			close(store.gate)
		}
		row.waitStored(t)
		if store.putCount() != 1 || store.objects() != 0 {
			t.Fatal(canceled, store.putCount(), store.objects())
		}
	}
}

// A client can also leave while its rights are checked, before or after the download. That is no error of the server.
func TestRetrieveLeftDuringChecks(t *testing.T) {
	for _, tc := range []struct {
		table  string
		listed bool
	}{{"wa_conversations", true}, {"wa_message_media", false}} {
		row := insertMedia(t, "video", nil, nil, nil)
		row.openSession(t)
		store := newGatedStore()
		svc := row.service(store, 8<<20, func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
			return tempPayload(t, []byte("the video")), nil
		})
		first := <-row.retrieve(t.Context(), svc)
		if first.err != nil {
			t.Fatal(first.err)
		}
		<-store.entered
		err := pgx.BeginFunc(t.Context(), row.pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(t.Context(), "LOCK TABLE "+tc.table+" IN ACCESS EXCLUSIVE MODE"); err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			defer cancel()
			_, err := svc.Retrieve(ctx, row.sessionID, row.conversationID, row.mediaID, tc.listed)
			mustApp(t, err, http.StatusRequestTimeout, apperr.CodeRequestTimeout, "The request ended before the file was ready")
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if n := row.callers(); n != 2 { // the first client and the storage
			t.Fatal(n)
		}
		first.file.Release()
		close(store.gate)
		row.waitStored(t)
	}
}

// When the server stops, what is being stored gets a moment, and is then canceled in an orderly way.
func TestStopStoring(t *testing.T) {
	StopStoring(time.Hour) // nothing to wait for
	for _, tc := range []struct {
		name  string
		grace time.Duration
		open  bool
		want  string
	}{{"in time", 5 * time.Second, true, "ready"}, {"too slow", 50 * time.Millisecond, false, "failed"}} {
		t.Run(tc.name, func(t *testing.T) {
			row := insertMedia(t, "video", nil, nil, nil)
			row.openSession(t)
			store := newGatedStore()
			payload, path := tempPayloadPath(t, []byte("the video"))
			svc := row.service(store, 8<<20, func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
				return payload, nil
			})
			got := <-row.retrieve(t.Context(), svc)
			if got.err != nil {
				t.Fatal(got.err)
			}
			got.file.Release()
			<-store.entered
			if tc.open {
				time.AfterFunc(100*time.Millisecond, func() { close(store.gate) })
			}
			StopStoring(tc.grace)
			row.waitStored(t)
			if status := row.storageStatus(t); status != tc.want {
				t.Fatal(status)
			}
			waitUntil(t, func() bool { _, err := os.Stat(path); return os.IsNotExist(err) })
		})
	}
}

// Another writer can hold the lock of the session for a while, such as the job that deletes old messages.
func TestPersistFailedWhileBusy(t *testing.T) {
	old := storeTxTimeout
	defer func() { storeTxTimeout = old }()
	for _, tc := range []struct {
		name    string
		timeout time.Duration
		want    string
	}{{"waits", old, "failed"}, {"gives up", 50 * time.Millisecond, "pending"}} {
		t.Run(tc.name, func(t *testing.T) {
			storeTxTimeout = tc.timeout
			logs := logging.Capture(t)
			row := insertMedia(t, "document", nil, nil, nil)
			row.setStatus(t, "pending")
			svc := row.service(newMemStore("local"), 8<<20, nil)
			done := make(chan struct{})
			err := svc.chatTx(t.Context(), row.sessionID, func(context.Context, pgx.Tx) error {
				go func() {
					defer close(done)
					svc.persistFailed(t.Context(), row.sessionID, row.conversationID, mediaRow{id: row.mediaID, messageRowID: row.messageRowID}, errors.New("disk full"))
				}()
				time.Sleep(500 * time.Millisecond)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			<-done
			if status := row.storageStatus(t); status != tc.want {
				t.Fatal(status)
			}
			if logged := strings.Contains(logs.String(), "Media status was not saved"); logged != (tc.want == "pending") {
				t.Fatal(logs.String())
			}
		})
	}
}

// A commit that was canceled can have succeeded. Then the file is stored, and must not be reported as failed.
func TestPersistFailedKeepsOthers(t *testing.T) {
	for _, status := range []string{"ready", "not_saved"} {
		row := insertMedia(t, "document", nil, nil, nil)
		row.setStatus(t, status)
		svc := row.service(newMemStore("local"), 8<<20, nil)
		svc.persistFailed(t.Context(), row.sessionID, row.conversationID, mediaRow{id: row.mediaID, messageRowID: row.messageRowID}, errors.New("disk full"))
		if got := row.storageStatus(t); got != status {
			t.Fatal(got)
		}
	}
}

func (f mediaFixture) setStatus(t *testing.T, status string) {
	t.Helper()
	if _, err := f.pool.Exec(t.Context(), `UPDATE wa_message_media SET storage_status = $2 WHERE id = $1`, f.mediaID, status); err != nil {
		t.Fatal(err)
	}
}

// A client that leaves while the storage is asked for the file is no error of the server.
func TestOpenAfterLeaving(t *testing.T) {
	row := insertMedia(t, "document", nil, strPtr("local"), strPtr("k1"))
	store := newMemStore("local")
	store.objs = map[string][]byte{"k1": []byte("cached")}
	file, err := row.service(store, 8<<20, nil).Retrieve(t.Context(), row.sessionID, row.conversationID, row.mediaID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Release()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = file.Open(ctx)
	mustApp(t, err, http.StatusRequestTimeout, apperr.CodeRequestTimeout, "The request ended before the file was ready")
	if _, err := file.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// Everyone who scrolls past a photo cancels a request, which is no error of the storage.
func TestRetrieveLeftDuringStat(t *testing.T) {
	logs := logging.Capture(t)
	row := insertMedia(t, "document", nil, strPtr("s3"), strPtr("k1"))
	asked, ended := make(chan struct{}, 1), make(chan struct{})
	var once sync.Once
	svc := row.service(newS3Server(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		<-r.Context().Done()
		once.Do(func() { close(ended) })
	}), false), 8<<20, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := row.retrieve(ctx, svc)
	<-asked
	retrievalsMu.Lock()
	r := retrievals[retrieveKey(row.sessionID, row.conversationID, row.mediaID)]
	retrievalsMu.Unlock()
	cancel()
	<-done
	<-ended
	<-r.done
	if logged := logs.String(); r.err == nil || strings.Contains(logged, "unavailable") {
		t.Fatal(r.err, logged)
	}
}

// The download runs outside the goroutine of a request, where nothing else would catch a panic.
func TestRetrievePanic(t *testing.T) {
	buf := logging.Capture(t)
	row := insertMedia(t, "document", nil, nil, nil)
	row.openSession(t)
	svc := row.service(nil, 8<<20, func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
		panic("broken file")
	})
	if got := <-row.retrieve(t.Context(), svc); got.file != nil || got.err == nil || strings.Contains(got.err.Error(), "broken") {
		t.Fatal(got.file, got.err)
	}
	if logged := buf.String(); !strings.Contains(logged, "Media retrieval panic") || !strings.Contains(logged, "TestRetrievePanic") {
		t.Fatal(logged)
	}
	svc.Download = func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
		return tempPayload(t, []byte("fine")), nil
	}
	got := <-row.retrieve(t.Context(), svc)
	if got.err != nil {
		t.Fatal(got.err)
	}
	got.file.Release()
}

// The end of the download and the callers that leave race for the temp file. It is removed exactly once.
func TestRetrievalRemovesOnce(t *testing.T) {
	t.Parallel()
	for range 2000 {
		var removed atomic.Int32
		gate := make(chan struct{})
		key := uuid.NewString()
		var callers sync.WaitGroup
		var ended <-chan struct{}
		for range 3 {
			r := joinRetrieval(t.Context(), key, func(context.Context) (*fileShare, error) {
				<-gate
				return &fileShare{remove: func() { removed.Add(1) }}, nil
			})
			callers.Go(func() {
				<-gate
				r.leave()
			})
			ended = r.done
		}
		close(gate)
		callers.Wait()
		<-ended
		waitUntil(t, func() bool { return removed.Load() > 0 })
		if n := removed.Load(); n != 1 {
			t.Fatal(n)
		}
	}
}

// t.Fatal in a fake download ends the goroutine without a result.
func TestRetrievalWithoutResult(t *testing.T) {
	t.Parallel()
	r := joinRetrieval(t.Context(), uuid.NewString(), func(context.Context) (*fileShare, error) {
		runtime.Goexit()
		return nil, nil
	})
	defer r.leave()
	<-r.done
	if r.err == nil || r.share != nil {
		t.Fatal(r.share, r.err)
	}
}

func TestSaveMissingThumbnail(t *testing.T) {
	row := insertMedia(t, "image", strPtr(""), nil, nil)
	row.openSession(t)
	beforeMedia, beforeMessage, beforeConversation := row.revisions(t)
	body := pngBytes(t)
	svc := row.service(nil, 8<<20, func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
		return tempPayload(t, body), nil
	})
	file, err := svc.Retrieve(t.Context(), row.sessionID, row.conversationID, row.mediaID, true)
	if err != nil {
		t.Fatal(err)
	}
	file.Release()
	var thumb, mime string
	var width, height, mediaRev int
	if err := row.pool.QueryRow(t.Context(), `
		SELECT thumbnail_base64, thumbnail_mime_type, thumbnail_width, thumbnail_height, revision
		FROM wa_message_media WHERE id = $1`, row.mediaID).Scan(&thumb, &mime, &width, &height, &mediaRev); err != nil {
		t.Fatal(err)
	}
	if thumb == "" || mime != "image/jpeg" || width < 1 || height < 1 || len(thumb) > 4096 {
		t.Fatalf("thumb %d %s %dx%d", len(thumb), mime, width, height)
	}
	_, messageRev, conversationRev := row.revisions(t)
	if mediaRev != beforeMedia+1 || messageRev != beforeMessage+1 || conversationRev != beforeConversation {
		t.Fatalf("revisions media %d message %d conversation %d", mediaRev, messageRev, conversationRev)
	}
}

type mediaFixture struct {
	pool           *pgxpool.Pool
	sessionID      string
	conversationID string
	messageRowID   string
	waMessageID    string
	mediaID        string
}

func insertMedia(t *testing.T, kind string, thumb, storage, key *string) mediaFixture {
	t.Helper()
	pool := testdb.New(t)
	session := fixtures.Session(t, pool, fixtures.SessionOpts{})
	conversation := fixtures.Conversation(t, pool, session.ID)
	message := fixtures.Message(t, pool, session.ID, conversation.ID)
	row := mediaFixture{
		pool:           pool,
		sessionID:      session.ID,
		conversationID: conversation.ID,
		messageRowID:   message.ID,
		waMessageID:    message.MessageID,
		mediaID:        uuid.NewString(),
	}
	row.insert(t, kind, thumb, storage, key)
	return row
}

// another is a second file in the same chat.
func (f mediaFixture) another(t *testing.T) mediaFixture {
	t.Helper()
	message := fixtures.Message(t, f.pool, f.sessionID, f.conversationID)
	f.messageRowID, f.waMessageID, f.mediaID = message.ID, message.MessageID, uuid.NewString()
	f.insert(t, "video", nil, nil, nil)
	return f
}

func (f mediaFixture) insert(t *testing.T, kind string, thumb, storage, key *string) {
	t.Helper()
	mime := "application/octet-stream"
	name := "note.bin"
	if kind == "image" {
		mime = "image/png"
		name = "photo.png"
	}
	if _, err := f.pool.Exec(t.Context(), `
		INSERT INTO wa_message_media (
			id, session_id, conversation_id, message_id, kind, mime_type, file_name,
			thumbnail_base64, storage, key
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		f.mediaID, f.sessionID, f.conversationID, f.messageRowID, kind, mime, name, thumb, storage, key); err != nil {
		t.Fatal(err)
	}
}

func (f mediaFixture) openSession(t *testing.T) {
	t.Helper()
	if _, err := f.pool.Exec(t.Context(), `UPDATE wa_sessions SET enabled = true, status = 'open' WHERE id = $1`, f.sessionID); err != nil {
		t.Fatal(err)
	}
}

func (f mediaFixture) service(store Storage, maxBytes int64, download DownloadFunc) *Service {
	return &Service{Pool: f.pool, Store: store, MaxBytes: maxBytes, Download: download}
}

func (f mediaFixture) revisions(t *testing.T) (media, message, conversation int) {
	t.Helper()
	if err := f.pool.QueryRow(t.Context(), `SELECT revision FROM wa_message_media WHERE id = $1`, f.mediaID).Scan(&media); err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(t.Context(), `SELECT revision FROM wa_messages WHERE id = $1`, f.messageRowID).Scan(&message); err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(t.Context(), `SELECT revision FROM wa_conversations WHERE id = $1`, f.conversationID).Scan(&conversation); err != nil {
		t.Fatal(err)
	}
	return media, message, conversation
}

func rejectDownload(calls *atomic.Int32) DownloadFunc {
	return func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
		calls.Add(1)
		return Payload{}, errors.New("download")
	}
}

func tempPayload(t *testing.T, body []byte) Payload {
	t.Helper()
	payload, _ := tempPayloadPath(t, body)
	return payload
}

func tempPayloadPath(t *testing.T, body []byte) (Payload, string) {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "media-*")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	path := f.Name()
	return Payload{Path: path, Size: int64(len(body)), MIME: "application/octet-stream", Remove: func() { _ = os.Remove(path) }}, path
}

func readAll(t *testing.T, file *File) []byte {
	t.Helper()
	obj, err := file.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(obj)
	if closeErr := obj.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func mustApp(t *testing.T, err error, status int, code apperr.Code, message string) {
	t.Helper()
	var app *apperr.Error
	if !errors.As(err, &app) {
		t.Fatalf("%v", err)
	}
	if app.Status != status || app.Code != code || app.Message != message {
		t.Fatalf("status %d code %s message %q", app.Status, app.Code, app.Message)
	}
}

func strPtr(value string) *string { return &value }

func pngBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 80, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 80; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 200, G: 40, B: 40, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func waitUntil(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ready() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out")
}

// callers counts who wait for the retrieval in progress.
func (f mediaFixture) callers() int {
	retrievalsMu.Lock()
	defer retrievalsMu.Unlock()
	if r := retrievals[retrieveKey(f.sessionID, f.conversationID, f.mediaID)]; r != nil {
		return r.callers
	}
	return 0
}

func (f mediaFixture) stored() bool {
	retrievalsMu.Lock()
	defer retrievalsMu.Unlock()
	return retrievals[retrieveKey(f.sessionID, f.conversationID, f.mediaID)] == nil
}

// waitStored waits for the copy, which is made after the answer.
func (f mediaFixture) waitStored(t *testing.T) {
	t.Helper()
	waitUntil(t, f.stored)
}

type memStore struct {
	mu      sync.Mutex
	name    string
	objs    map[string][]byte
	statErr error
	putErr  error
	stats   int
	opens   int
	puts    int
}

func newMemStore(name string) *memStore {
	return &memStore{name: name, objs: map[string][]byte{}}
}

func (s *memStore) Name() string { return s.name }

func (s *memStore) Put(ctx context.Context, key string, r io.Reader, size int64, _ string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	if s.putErr != nil {
		s.puts++
		err := s.putErr
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()
	body, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	if size >= 0 && int64(len(body)) != size {
		return fmt.Errorf("size %d != %d", len(body), size)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objs[key] = append([]byte(nil), body...)
	s.puts++
	return nil
}

func (s *memStore) Stat(ctx context.Context, key string) (ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return ObjectInfo{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats++
	if s.statErr != nil {
		return ObjectInfo{}, s.statErr
	}
	body, ok := s.objs[key]
	if !ok {
		return ObjectInfo{}, ErrNotExist
	}
	return ObjectInfo{Key: key, Size: int64(len(body))}, nil
}

func (s *memStore) Open(ctx context.Context, key string) (Object, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.opens++
	body, ok := s.objs[key]
	if !ok {
		return nil, ErrNotExist
	}
	return memObject{Reader: bytes.NewReader(append([]byte(nil), body...))}, nil
}

func (s *memStore) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objs, key)
	return nil
}

func (s *memStore) objects() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.objs)
}

func (s *memStore) DeletePrefix(context.Context, string) error { return nil }

func (s *memStore) List(context.Context, func(ObjectInfo) error) error { return nil }

func (s *memStore) statCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

func (s *memStore) openCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.opens
}

func (s *memStore) putCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.puts
}

type memObject struct{ *bytes.Reader }

func (memObject) Close() error { return nil }

// TestRetrievePendingWhileStoring reads the row back while Put is blocked. A
// slow store must leave the row visibly pending, with its first ChatChange
// already published, before it turns ready.
func TestRetrievePendingWhileStoring(t *testing.T) {
	row := insertMedia(t, "document", nil, nil, nil)
	row.openSession(t)
	store := newGatedStore()
	var release sync.Once
	open := func() { release.Do(func() { close(store.gate) }) }
	t.Cleanup(open)
	var mu sync.Mutex
	var changes int
	stop := events.Default().SubscribeChat(func(change events.ChatChange) {
		if change.MediaID != row.mediaID {
			return
		}
		mu.Lock()
		changes++
		mu.Unlock()
	})
	t.Cleanup(stop)
	svc := row.service(store, 8<<20, func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
		return tempPayload(t, []byte("slow")), nil
	})
	type result struct {
		file *File
		err  error
	}
	done := make(chan result, 1)
	go func() {
		file, err := svc.Retrieve(t.Context(), row.sessionID, row.conversationID, row.mediaID, false)
		done <- result{file, err}
	}()
	select {
	case <-store.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Put not reached")
	}
	if status := row.storageStatus(t); status != "pending" {
		t.Fatalf("status while storing %q", status)
	}
	mu.Lock()
	early := changes
	mu.Unlock()
	if early != 1 {
		t.Fatalf("changes while storing %d", early)
	}
	open()
	got := <-done
	if got.err != nil {
		t.Fatal(got.err)
	}
	defer got.file.Release()
	if string(readAll(t, got.file)) != "slow" {
		t.Fatal("body")
	}
	row.waitStored(t)
	if status := row.storageStatus(t); status != "ready" {
		t.Fatalf("status after storing %q", status)
	}
}

func (f mediaFixture) storageStatus(t *testing.T) string {
	t.Helper()
	var status *string
	if err := f.pool.QueryRow(t.Context(), `SELECT storage_status FROM wa_message_media WHERE id = $1`, f.mediaID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status == nil {
		return ""
	}
	return *status
}

// gatedStore holds Put until the test opens the gate.
type gatedStore struct {
	*memStore
	entered chan struct{}
	gate    chan struct{}
}

func newGatedStore() *gatedStore {
	return &gatedStore{memStore: newMemStore("local"), entered: make(chan struct{}), gate: make(chan struct{})}
}

func (s *gatedStore) Put(ctx context.Context, key string, r io.Reader, size int64, mime string) error {
	close(s.entered)
	select {
	case <-s.gate:
	case <-ctx.Done():
		return ctx.Err()
	}
	return s.memStore.Put(ctx, key, r, size, mime)
}
