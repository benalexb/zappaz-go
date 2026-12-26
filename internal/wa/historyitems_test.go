package wa

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	appev "github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/jackc/pgx/v5/pgconn"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"google.golang.org/protobuf/proto"
)

var (
	errRefused  = &pgconn.PgError{Code: "54000", Message: "index row size exceeds the maximum"}
	errShutdown = &pgconn.PgError{Code: "57P01", Message: "terminating connection"}
	errReadOnly = &pgconn.PgError{Code: "25006", Message: "cannot execute INSERT in a read-only transaction"}
)

// itemSink fails for the contacts, chats and messages that fail returns an error for, and logs the others. Like the
// chat store, it leaves the rest of a list out after an error, and counts an identity conflict instead.
type itemSink struct {
	*historySink
	fail func(item string) error
}

func (s itemSink) item(name string) error {
	if err := s.fail(name); err != nil {
		return fmt.Errorf("insert: %w", err)
	}
	s.logMu.Lock()
	s.log = append(s.log, name)
	s.logMu.Unlock()
	return nil
}

func (s itemSink) StoreMessage(_ context.Context, _ string, env *normalize.Envelope, _ appev.Source, _, _ string) (*StoredRef, error) {
	return &StoredRef{}, s.item("message " + env.Key().ID)
}

func (s itemSink) StoreContacts(_ context.Context, _ string, contacts []ContactChange) (counts BatchCounts, err error) {
	for _, contact := range contacts {
		err := s.item("contact " + contact.ID)
		if identityConflict(err) {
			counts.Conflicts++
			continue
		}
		if err != nil {
			return counts, err
		}
		counts.Processed++
	}
	return counts, nil
}

func (s itemSink) StoreChatSummaries(_ context.Context, _ string, chats []ChatSummary) (counts BatchCounts, err error) {
	for _, chat := range chats {
		err := s.item("chat " + chat.ID)
		if identityConflict(err) {
			counts.Conflicts++
			continue
		}
		if err != nil {
			return counts, err
		}
		counts.Processed++
	}
	return counts, nil
}

func (s itemSink) EnrichContactPhones(context.Context, string, func(context.Context, string) (string, error), []string) error {
	return s.item("phones")
}

// itemsData is the last batch of a history: the group chats c0@g.us to c2@g.us with the messages c0-0 to c2-1, and the
// push names p0 to p2.
func itemsData() *waHistorySync.HistorySync {
	data := historyBatch(true, 100)
	template := data.Conversations[0]
	data.Conversations = nil
	for i := range 3 {
		conv := proto.Clone(template).(*waHistorySync.Conversation)
		conv.ID = proto.String(fmt.Sprintf("c%d@g.us", i))
		conv.Messages = nil
		for j := range 2 {
			item := proto.Clone(template.Messages[0]).(*waHistorySync.HistorySyncMsg)
			item.Message.Key.RemoteJID, item.Message.Key.ID = conv.ID, proto.String(fmt.Sprintf("c%d-%d", i, j))
			conv.Messages = append(conv.Messages, item)
		}
		data.Conversations = append(data.Conversations, conv)
		data.Pushnames = append(data.Pushnames, &waHistorySync.Pushname{ID: proto.String(fmt.Sprintf("p%d", i)), Pushname: proto.String("Ada")})
	}
	data.PhoneNumberToLidMappings = []*waHistorySync.PhoneNumberToLIDMapping{{
		PnJID: proto.String("5511888000001@s.whatsapp.net"), LidJID: proto.String("1001@lid"),
	}}
	return data
}

var allItems = []string{
	"contact p0", "contact p1", "contact p2", "contact 1001@lid", "chat c0@g.us", "chat c1@g.us", "chat c2@g.us",
	"message c0-0", "message c0-1", "message c1-0", "message c1-1", "message c2-0", "message c2-1", "phones",
}

func newItems(t *testing.T, fail func(item string) error) *historyCase {
	t.Helper()
	h := newHistory(t)
	t.Cleanup(func() { h.eng.Stop(context.Background()) })
	h.eng.sink = itemSink{historySink: h.sink, fail: fail}
	h.connect(t, h.cli)
	return h
}

// An item that is refused costs only that item. The import shows as failed, once, and is over.
func TestHistoryItemRefused(t *testing.T) {
	for name, refused := range map[string][]string{
		"contact":         {"contact p1"},
		"chat":            {"chat c0@g.us"},
		"message":         {"message c1-0"},
		"last message":    {"message c2-1"},
		"phone lookup":    {"phones"},
		"several":         {"contact p0", "chat c1@g.us", "message c0-0", "message c2-0"},
		"all of them":     allItems,
		"all in one kind": {"message c0-0", "message c0-1", "message c1-0", "message c1-1", "message c2-0", "message c2-1"},
	} {
		t.Run(name, func(t *testing.T) {
			logs := captureLogAt(t, slog.LevelWarn)
			synctest.Test(t, func(t *testing.T) {
				h := newItems(t, func(item string) error {
					if slices.Contains(refused, item) {
						return errRefused
					}
					return nil
				})
				begin := time.Now()
				h.cli.emit(historyEvent("a1", itemsData()))
				synctest.Wait()
				want := slices.DeleteFunc(slices.Clone(allItems), func(item string) bool { return slices.Contains(refused, item) })
				if log := h.sink.events(); !slices.Equal(log, want) {
					t.Errorf("stored %v, want %v", log, want)
				}
				stored := func(kind string) (n int) {
					for _, item := range want {
						if strings.HasPrefix(item, kind) {
							n++
						}
					}
					return n
				}
				got := h.progress(t)
				if got.Phase != "error" || got.ErrorID == "" || got.Messages != stored("message") || got.Contacts != stored("contact") || got.Conversations != stored("chat") {
					t.Errorf("progress %+v", got)
				}
				if left := h.store.waiting(); len(left) != 0 || time.Since(begin) != 0 || !slices.Equal(h.cli.deletions(), []string{"a1"}) {
					t.Errorf("left %v after %v, deleted %v", left, time.Since(begin), h.cli.deletions())
				}

				h.eng.AcknowledgeHistorySyncError("s", got.ErrorID)
				if state := h.eng.SyncState("s"); state.Status != "idle" || state.Progress != nil {
					t.Errorf("after the acknowledgement: %s %s", state.Status, state.Progress)
				}
				h.eng.sink = h.sink
				h.emit(h.cli, "a2", false)
				if got := h.progress(t); got.Phase != "complete" || got.Messages != 1 {
					t.Errorf("next batch: %+v", got)
				}
			})
			out := logs.String()
			if strings.Count(out, "\n") != 1 || !strings.Contains(out, fmt.Sprintf("%d items were not stored", len(refused))) {
				t.Errorf("log:\n%s", out)
			}
		})
	}
}

// An identity conflict of a contact or a chat is only a number in the result of the sink. It has to fail the import as
// well.
func TestHistoryItemConflict(t *testing.T) {
	for _, conflict := range []string{"contact p1", "chat c0@g.us", "message c1-0"} {
		t.Run(conflict, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newItems(t, func(item string) error {
					if item == conflict {
						return apperr.New(http.StatusConflict, apperr.CodeContactIdentityConflict, "conflict")
					}
					return nil
				})
				h.cli.emit(historyEvent("a1", itemsData()))
				synctest.Wait()
				if log := h.sink.events(); len(log) != len(allItems)-1 || slices.Contains(log, conflict) {
					t.Errorf("stored %v", log)
				}
				if got := h.progress(t); got.Phase != "error" || got.ErrorID == "" || len(h.store.waiting()) != 0 {
					t.Errorf("progress %+v, left %v", got, h.store.waiting())
				}
			})
		})
	}
}

// A failure that passes stops the batch, also after a refused item, and also when it hits the last step. The batch is
// imported again, and only the refused item is missing.
func TestHistoryItemWaitsForDatabase(t *testing.T) {
	for _, away := range []string{"contact p1", "chat c1@g.us", "message c1-0", "phones"} {
		for name, err := range map[string]error{"shutdown": errShutdown, "timeout": context.DeadlineExceeded, "read-only": errReadOnly} {
			t.Run(away+" "+name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					var down atomic.Bool
					down.Store(true)
					h := newItems(t, func(item string) error {
						switch {
						case item == "contact p0":
							return errRefused
						case item == away && down.Load():
							return err
						}
						return nil
					})
					h.cli.emit(historyEvent("a1", itemsData()))
					synctest.Wait()
					before := slices.Index(allItems, away)
					if log := h.sink.events(); !slices.Equal(log, allItems[1:before]) {
						t.Errorf("went on after the failure: %v", log)
					}
					if got := h.progress(t); got.Phase != "saving" || got.ErrorID != "" || len(h.store.waiting()) != 1 || len(h.cli.deletions()) != 0 {
						t.Errorf("progress %+v, left %v", got, h.store.waiting())
					}
					down.Store(false)
					time.Sleep(historyDelay)
					synctest.Wait()
					if log := h.sink.events(); !slices.Equal(log, slices.Concat(allItems[1:before], allItems[1:])) {
						t.Errorf("stored %v", log)
					}
					if got := h.progress(t); got.Phase != "error" || len(h.store.waiting()) != 0 {
						t.Errorf("progress %+v, left %v", got, h.store.waiting())
					}
				})
			})
		}
	}
}

// A stop in the middle of a batch is no refused item: the batch stays for the next start.
func TestHistoryItemsStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var h *historyCase
		h = newItems(t, func(item string) error {
			if item != "message c0-1" {
				return nil
			}
			go h.eng.Stop(context.Background())
			<-h.eng.runtime("s").parent.Done()
			return errors.Join(errRefused, context.Canceled)
		})
		h.cli.emit(historyEvent("a1", itemsData()))
		synctest.Wait()
		if log := h.sink.events(); len(log) != 8 || len(h.store.waiting()) != 1 {
			t.Errorf("stored %v, left %v", log, h.store.waiting())
		}
		if state := h.eng.SyncState("s"); state.Status == "error" {
			t.Errorf("state %s %s", state.Status, state.Progress)
		}
	})
}
