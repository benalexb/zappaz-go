package media

import (
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
)

const deadLink = "The download link is wrong, has expired or was used up. Create a new one"

func TestDownloadLink(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	clock.Set(t, func() time.Time { return now })
	row := insertMedia(t, "document", nil, strPtr("local"), strPtr("k1"))
	store := newMemStore("local")
	store.objs = map[string][]byte{"k1": []byte("the file")}
	svc := row.service(store, 1<<20, nil)
	create := func() DownloadLink {
		t.Helper()
		link, err := svc.CreateDownload(t.Context(), row.sessionID, row.conversationID, row.mediaID)
		if err != nil {
			t.Fatal(err)
		}
		return link
	}
	refused := func(token string) {
		t.Helper()
		_, err := svc.RetrieveDownload(t.Context(), token)
		mustApp(t, err, http.StatusGone, apperr.CodeNotFound, deadLink)
	}

	// The session is disconnected, and a stored file does not need it.
	link := create()
	if !regexp.MustCompile(`^zappaz_dl_[A-Za-z0-9_-]{43}$`).MatchString(link.Token) || !link.ExpiresAt.Equal(now.Add(5*time.Minute)) {
		t.Fatalf("%+v", link)
	}
	if other := create(); other.Token == link.Token {
		t.Fatal("two links with one token")
	}
	refused("")
	refused(link.Token + "x")
	for range DownloadUses {
		file, err := svc.RetrieveDownload(t.Context(), link.Token)
		if err != nil {
			t.Fatal(err)
		}
		object, err := file.Open(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if body, err := io.ReadAll(object); err != nil || string(body) != "the file" {
			t.Fatal(err, string(body))
		}
		_ = object.Close()
		file.Release()
	}
	refused(link.Token)

	// The last moment, and the first one after it.
	link = create()
	now = now.Add(5*time.Minute - time.Millisecond)
	if _, err := svc.RetrieveDownload(t.Context(), link.Token); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Millisecond)
	refused(link.Token)

	// Links that nobody used go away with the next one.
	create()
	now = now.Add(time.Hour)
	link = create()
	if len(svc.downloads.targets) != 1 {
		t.Fatal(len(svc.downloads.targets))
	}

	// A message that is deleted takes its links with it.
	if _, err := row.pool.Exec(t.Context(), `UPDATE wa_messages SET deleted_at = now() WHERE id = $1`, row.messageRowID); err != nil {
		t.Fatal(err)
	}
	_, err := svc.RetrieveDownload(t.Context(), link.Token)
	mustApp(t, err, http.StatusNotFound, apperr.CodeNotFound, "Media not found")
}

func TestDownloadLinkCountsAtOnce(t *testing.T) {
	var links downloadLinks
	link, err := links.add(downloadTarget{mediaID: "m"})
	if err != nil {
		t.Fatal(err)
	}
	var got atomic.Int32
	var all sync.WaitGroup
	for range 50 {
		all.Go(func() {
			if target, ok := links.use(link.Token); ok && target.mediaID == "m" {
				got.Add(1)
			}
		})
	}
	all.Wait()
	if got.Load() != DownloadUses {
		t.Fatal(got.Load())
	}
}

func TestCreateDownloadRefused(t *testing.T) {
	row := insertMedia(t, "document", nil, nil, nil)
	var calls atomic.Int32
	svc := row.service(nil, 1<<20, func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
		calls.Add(1)
		return Payload{}, errors.New("410")
	})
	create := func(sessionID, conversationID, mediaID string) (DownloadLink, error) {
		return svc.CreateDownload(t.Context(), sessionID, conversationID, mediaID)
	}
	_, err := create(row.sessionID, row.conversationID, row.mediaID)
	mustApp(t, err, http.StatusConflict, apperr.CodeSessionNotConnected, "Session is disconnected")
	for _, args := range [][3]string{{"other", row.conversationID, row.mediaID}, {row.sessionID, "other", row.mediaID}, {row.sessionID, row.conversationID, "other"}} {
		_, err := create(args[0], args[1], args[2])
		mustApp(t, err, http.StatusNotFound, apperr.CodeNotFound, "Media not found")
	}

	// WhatsApp is asked only when the link is used, and each try counts.
	row.openSession(t)
	link, err := create(row.sessionID, row.conversationID, row.mediaID)
	if err != nil || calls.Load() != 0 {
		t.Fatal(err, calls.Load())
	}
	for range DownloadUses {
		_, err = svc.RetrieveDownload(t.Context(), link.Token)
		mustApp(t, err, http.StatusNotFound, apperr.CodeMediaUnavailable, "Media is no longer available")
	}
	_, err = svc.RetrieveDownload(t.Context(), link.Token)
	mustApp(t, err, http.StatusGone, apperr.CodeNotFound, deadLink)
	if calls.Load() != DownloadUses {
		t.Fatal(calls.Load())
	}

	// A file over the limit is refused before there is a link, by the size that the sender declared or the stored one.
	for size, refused := range map[int]bool{1 << 20: false, 1<<20 + 1: true} {
		if _, err := row.pool.Exec(t.Context(), `UPDATE wa_message_media SET size = $2 WHERE id = $1`, row.mediaID, size); err != nil {
			t.Fatal(err)
		}
		_, err := create(row.sessionID, row.conversationID, row.mediaID)
		if refused {
			mustApp(t, err, http.StatusRequestEntityTooLarge, apperr.CodePayloadTooLarge, "Media exceeds 1 MiB")
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := row.pool.Exec(t.Context(), `UPDATE wa_message_media SET storage = 'local', key = 'k1' WHERE id = $1`, row.mediaID); err != nil {
		t.Fatal(err)
	}
	store := newMemStore("local")
	store.objs = map[string][]byte{"k1": make([]byte, 1<<20+1)}
	svc.Store = store
	_, err = create(row.sessionID, row.conversationID, row.mediaID)
	mustApp(t, err, http.StatusRequestEntityTooLarge, apperr.CodePayloadTooLarge, "Media exceeds 1 MiB")
}
