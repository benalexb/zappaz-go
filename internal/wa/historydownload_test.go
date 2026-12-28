package wa

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	"unsafe"

	appev "github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/jackc/pgx/v5/pgconn"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"go.mau.fi/whatsmeow/util/cbcutil"
	"go.mau.fi/whatsmeow/util/hkdfutil"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

// A connect that opens a new whatsmeow client during an import loses no batch: not the ones that are not downloaded
// yet either.
func TestHistoryDownloadsSurviveNewClient(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMeowHistory(t)
		first := m.connect(t)
		release := m.media.hold("h2")
		want := []string{}
		for i := range 10 {
			id := fmt.Sprintf("h%d", i)
			m.notify(t, first, id, i == 9)
			want = append(want, "store "+id)
		}
		synctest.Wait()
		internals(first).DispatchEvent(&events.StreamReplaced{})
		m.connect(t)
		synctest.Wait()
		release()
		time.Sleep(time.Hour) // the bubble's clock: every retry is over
		synctest.Wait()
		if log := m.sink.events(); !slices.Equal(log, want) {
			t.Fatalf("stored %v", log)
		}
		if got := m.progress(t); got.Phase != "complete" || got.Messages != 10 {
			t.Fatalf("progress %+v", got)
		}
	})
}

// A server stop in the middle of an import neither waits for it nor loses a batch. The next start goes on with the
// batch that was cut off, and asks for no finished one again.
func TestHistoryResumesAfterRestart(t *testing.T) {
	for name, stage := range map[string]func(m *meowHistory) (release func()){
		"stop during a download": func(m *meowHistory) func() { return m.media.hold("h1") },
		"stop during an import": func(m *meowHistory) func() {
			release := m.sink.hold(false)
			return func() { release(); m.sink.open() }
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newMeowHistory(t)
				cli := m.connect(t)
				m.notify(t, cli, "h0", false)
				synctest.Wait()
				release := stage(m)
				for i := 1; i < 5; i++ {
					m.notify(t, cli, fmt.Sprintf("h%d", i), i == 4)
				}
				synctest.Wait()
				stopping := time.Now()
				done := make(chan struct{})
				go func() { m.eng.Stop(t.Context()); close(done) }()
				synctest.Wait()
				release()
				<-done
				if took := time.Since(stopping); took > 0 {
					t.Errorf("the stop took %v", took)
				}
				if log := m.sink.events(); !slices.Equal(log, []string{"store h0"}) {
					t.Fatalf("stored before the restart: %v", log)
				}

				m.start()
				m.eng.opener = m
				again := m.connect(t)
				synctest.Wait()
				// The connect is enough: WhatsApp does not announce these batches again.
				want := []string{"store h0", "store h1", "store h2", "store h3", "store h4"}
				if log := m.sink.events(); !slices.Equal(log, want) {
					t.Fatalf("stored %v", log)
				}
				// It sends a message again whose acknowledgement the stop cut off.
				if !m.deliver(t, again, "h0", &waE2E.HistorySyncNotification{DirectPath: proto.String("/v/h0")}) {
					t.Error("the repeated notification was not accepted")
				}
				synctest.Wait()
				if log := m.sink.events(); !slices.Equal(log, want) {
					t.Errorf("after the repeated notification: %v", log)
				}
				if got := m.progress(t); got.Phase != "complete" || got.Messages != 4 {
					t.Errorf("progress %+v", got)
				}
				if left := m.store.waiting(); len(left) != 0 {
					t.Errorf("left %v", left)
				}
				if n := m.media.count("GET h0"); n != 1 {
					t.Errorf("the finished batch was downloaded %d times", n)
				}
			})
		})
	}
}

// A failure that can pass is tried again. The batch keeps its place, and it is deleted from WhatsApp's server only after
// it is imported.
func TestHistoryDownloadRetries(t *testing.T) {
	cases := map[string]func(m *meowHistory, cli *whatsmeow.Client){
		"server error": func(m *meowHistory, _ *whatsmeow.Client) {
			m.media.answer = func(id string, n int) (int, error) {
				if id == "h0" && n <= 12 {
					return http.StatusServiceUnavailable, nil
				}
				return 0, nil
			}
		},
		"network error": func(m *meowHistory, _ *whatsmeow.Client) {
			m.media.answer = func(id string, n int) (int, error) {
				if id == "h0" && n <= 12 {
					return 0, errors.New("connection reset by peer")
				}
				return 0, nil
			}
		},
		"no media connection while the socket is down": func(_ *meowHistory, cli *whatsmeow.Client) {
			conn := setMediaConn(cli, nil)
			time.AfterFunc(20*time.Second, func() { setMediaConn(cli, conn) })
		},
	}
	for name, fail := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newMeowHistory(t)
				cli := m.connect(t)
				synctest.Wait()
				fail(m, cli)
				m.notify(t, cli, "h0", false)
				m.notify(t, cli, "h1", true)
				synctest.Wait()
				if got := m.progress(t); got.Phase != "saving" || len(m.sink.events()) != 0 {
					t.Fatalf("before the retry: %+v, %v", got, m.sink.events())
				}
				time.Sleep(10 * time.Minute)
				synctest.Wait()
				if log := m.sink.events(); !slices.Equal(log, []string{"store h0", "store h1"}) {
					t.Fatalf("stored %v", log)
				}
				if got := m.progress(t); got.Phase != "complete" || got.ErrorID != "" {
					t.Fatalf("progress %+v", got)
				}
				log := m.media.requests()
				if got := log[len(log)-4:]; !slices.Equal(got, []string{"GET h0", "DELETE h0", "GET h1", "DELETE h1"}) {
					t.Errorf("requests %v", log)
				}
			})
		})
	}
}

// A batch that cannot be downloaded is a failed import at once, and the next one goes on. This also holds for the last
// one: the import does not wait for good.
func TestHistoryDownloadFails(t *testing.T) {
	status := func(code int) func(*testing.T, *mediaServer) *waE2E.HistorySyncNotification {
		return func(t *testing.T, s *mediaServer) *waE2E.HistorySyncNotification {
			s.answer = func(id string, _ int) (int, error) {
				if id == "bad" {
					return code, nil
				}
				return 0, nil
			}
			return s.upload(t, "bad", historyData("bad", true))
		}
	}
	cases := map[string]func(*testing.T, *mediaServer) *waE2E.HistorySyncNotification{
		"403": status(http.StatusForbidden), "404": status(http.StatusNotFound), "410": status(http.StatusGone),
		"damaged file": func(t *testing.T, s *mediaServer) *waE2E.HistorySyncNotification {
			notif := s.upload(t, "bad", historyData("bad", true))
			s.files["bad"][0]++
			return notif
		},
		"wrong key": func(t *testing.T, s *mediaServer) *waE2E.HistorySyncNotification {
			notif := s.upload(t, "bad", historyData("bad", true))
			notif.MediaKey = bytes.Repeat([]byte{8}, 32)
			return notif
		},
		"not compressed": func(t *testing.T, s *mediaServer) *waE2E.HistorySyncNotification {
			return s.uploadRaw(t, "bad", []byte("not a zlib stream"))
		},
		"not a batch": func(t *testing.T, s *mediaServer) *waE2E.HistorySyncNotification {
			return s.uploadRaw(t, "bad", deflate(t, []byte{0xff, 0xff, 0xff}))
		},
		"no path": func(*testing.T, *mediaServer) *waE2E.HistorySyncNotification { return &waE2E.HistorySyncNotification{} },
		"path to another host": func(t *testing.T, s *mediaServer) *waE2E.HistorySyncNotification {
			notif := s.upload(t, "bad", historyData("bad", true))
			notif.DirectPath = proto.String("@attacker.example/v/bad")
			return notif
		},
	}
	for name, prepare := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newMeowHistory(t)
				cli := m.connect(t)
				m.notify(t, cli, "h0", false)
				synctest.Wait()
				begin := time.Now()
				if !m.deliver(t, cli, "bad", prepare(t, m.media)) {
					t.Fatal("the notification was not accepted")
				}
				synctest.Wait()
				state := m.eng.SyncState("s")
				if got := m.progress(t); state.Status != "error" || got.Phase != "error" || got.ErrorID == "" || time.Since(begin) != 0 {
					t.Fatalf("status %s, progress %+v after %v", state.Status, got, time.Since(begin))
				}
				m.notify(t, cli, "h1", false)
				synctest.Wait()
				if log := m.sink.events(); !slices.Equal(log, []string{"store h0", "store h1"}) || len(m.store.waiting()) != 0 {
					t.Errorf("stored %v, left %v", log, m.store.waiting())
				}
				if m.media.count("DELETE bad") != 0 {
					t.Error("a batch that was not imported was deleted")
				}
				m.eng.AcknowledgeHistorySyncError("s", m.progress(t).ErrorID)
				if state := m.eng.SyncState("s"); state.Status != "idle" || state.Progress != nil {
					t.Errorf("after the acknowledgement: %s %s", state.Status, state.Progress)
				}
			})
		})
	}
}

// A passing failure that does not pass ends too.
func TestHistoryDownloadAttemptsAreLimited(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newHistory(t)
		t.Cleanup(func() { h.eng.Stop(context.Background()) })
		h.connect(t, h.cli)
		tries := map[string]int{}
		h.cli.onDownload(func(_ context.Context, id string) error {
			tries[id]++
			if id == "a1" {
				return whatsmeow.ErrIQTimedOut
			}
			return nil
		})
		begin := time.Now()
		h.emit(h.cli, "a1", false)
		h.emit(h.cli, "a2", true)
		time.Sleep(time.Hour)
		synctest.Wait()
		if tries["a1"] != historyAttempts || tries["a2"] != 1 {
			t.Errorf("attempts %v after %v", tries, time.Since(begin))
		}
		if log, got := h.sink.events(), h.progress(t); !slices.Equal(log, []string{"store a2"}) || got.Phase != "error" {
			t.Errorf("stored %v, progress %+v", log, got)
		}

		// The server went down in each attempt at this one.
		h.emit(h.cli, "a3", false)
		if err := h.store.AddHistoryBatch(t.Context(), "s", "device", "crash", nil, false); err != nil {
			t.Fatal(err)
		}
		crash := h.store.batches[len(h.store.batches)-1]
		crash.Notification, crash.attempts = h.store.raw(t, batch("a4", false)), historyAttempts
		h.emit(h.cli, "a5", false)
		if log := h.sink.events(); !slices.Equal(log, []string{"store a2", "store a3", "store a5"}) || tries["a4"] != 0 {
			t.Errorf("stored %v, attempts %v", log, tries)
		}
	})
}

// When whatsmeow can never store its part of a batch, the batch still gets into the chats.
func TestHistoryImportWithoutWhatsmeowsPart(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newHistory(t)
		t.Cleanup(func() { h.eng.Stop(context.Background()) })
		h.connect(t, h.cli)
		tries := 0
		h.cli.onDownload(func(context.Context, string) error { tries++; return errLostPart })
		h.emit(h.cli, "a1", true)
		if log := h.sink.events(); len(log) != 0 {
			t.Errorf("stored before the last attempt: %v", log)
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if log, got := h.sink.events(), h.progress(t); tries != historyAttempts || !slices.Equal(log, []string{"store a1"}) || got.Phase != "complete" {
			t.Errorf("stored %v after %d attempts, progress %+v", log, tries, got)
		}
		if left, gone := h.store.waiting(), h.cli.deletions(); len(left) != 0 || !slices.Equal(gone, []string{"a1"}) {
			t.Errorf("left %v, deleted %v", left, gone)
		}
	})
}

// A hanging download is cut off and tried again.
func TestHistoryDownloadTimeout(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newHistory(t)
		t.Cleanup(func() { h.eng.Stop(context.Background()) })
		h.connect(t, h.cli)
		tries := 0
		h.cli.onDownload(func(ctx context.Context, _ string) error {
			if tries++; tries > 1 {
				return nil
			}
			<-ctx.Done()
			return ctx.Err()
		})
		h.emit(h.cli, "a1", true)
		time.Sleep(historyDownloadTimeout + historyDelay)
		synctest.Wait()
		if got := h.progress(t); got.Phase != "complete" || got.Messages != 1 || tries != 2 {
			t.Fatalf("progress %+v, attempts %d", got, tries)
		}
	})
}

// Without a connection the import waits. It does not use up its attempts, and it uses the next client.
func TestHistoryWaitsForConnection(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newHistory(t)
		t.Cleanup(func() { h.eng.Stop(context.Background()) })
		h.connect(t, h.cli)
		h.cli.emit(&events.StreamReplaced{})
		h.cli.onDownload(func(context.Context, string) error {
			t.Error("a closed client was used")
			return nil
		})
		h.emit(h.cli, "a1", true)
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		if log := h.sink.events(); len(log) != 0 {
			t.Fatalf("stored %v", log)
		}
		next := newFake(true)
		h.connect(t, next)
		synctest.Wait()
		if got := h.progress(t); got.Phase != "complete" || got.Messages != 1 || !slices.Equal(next.deletions(), []string{"a1"}) {
			t.Fatalf("progress %+v, deleted %v", got, next.deletions())
		}
	})
}

// Each end of the login cuts a running download off at once. Nothing is stored after it, and no worker is left:
// the engine is not stopped, so synctest would report it.
func TestHistoryDownloadEndsWithLogin(t *testing.T) {
	emit := func(evt any) func(*meowHistory, *whatsmeow.Client) error {
		return func(_ *meowHistory, cli *whatsmeow.Client) error {
			internals(cli).DispatchEvent(evt)
			return nil
		}
	}
	unload := func(mode UnloadMode) func(*meowHistory, *whatsmeow.Client) error {
		return func(m *meowHistory, _ *whatsmeow.Client) error { return m.eng.Unload(context.Background(), "s", mode) }
	}
	cases := map[string]struct {
		run    func(m *meowHistory, cli *whatsmeow.Client) error
		clears bool
	}{
		"logout": {clears: true, run: func(m *meowHistory, _ *whatsmeow.Client) error {
			return m.eng.Logout(context.Background(), "s")
		}},
		"remote logout":  {clears: true, run: emit(&events.LoggedOut{Reason: events.ConnectFailureLoggedOut})},
		"temporary ban":  {run: emit(&events.TemporaryBan{})},
		"locked account": {run: emit(&events.LoggedOut{OnConnect: true, Reason: events.ConnectFailureMainDeviceGone})},
		"banned account": {run: emit(&events.LoggedOut{OnConnect: true, Reason: events.ConnectFailureUnknownLogout})},
		"disable":        {clears: true, run: unload(UnloadDisable)},
		"delete":         {run: unload(UnloadDelete)},
		"archive":        {clears: true, run: func(m *meowHistory, _ *whatsmeow.Client) error { return m.archive(context.Background()) }},
		"stored device missing": {run: func(m *meowHistory, cli *whatsmeow.Client) error {
			internals(cli).DispatchEvent(&events.StreamReplaced{})
			m.missing = true
			return m.eng.Connect(context.Background(), "s")
		}},
		"stop": {run: func(m *meowHistory, _ *whatsmeow.Client) error { m.eng.Stop(context.Background()); return nil }},
	}
	for name, end := range cases {
		for state, fail := range map[string]func(*mediaServer){
			"download": func(s *mediaServer) { s.hold("h1") },
			"wait for the next attempt": func(s *mediaServer) {
				s.answer = func(id string, _ int) (int, error) {
					if id == "h1" {
						return http.StatusRequestTimeout, nil // whatsmeow does not repeat it itself
					}
					return 0, nil
				}
			},
		} {
			t.Run(name+" during a "+state, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					m := newMeowHistory(t)
					cli := m.connect(t)
					fail(m.media)
					for i := range 4 {
						m.notify(t, cli, fmt.Sprintf("h%d", i), i == 3)
					}
					synctest.Wait()
					begin := time.Now()
					if err := end.run(m, cli); err != nil {
						t.Fatal(err)
					}
					if took := time.Since(begin); took != 0 {
						t.Errorf("it took %v", took)
					}
					synctest.Wait()
					late := m.media.upload(t, "late", historyData("late", false))
					if accepted := m.deliver(t, cli, "late", late); accepted == (name == "stop") {
						t.Errorf("a late notification: accepted %v", accepted)
					}
					time.Sleep(time.Hour)
					synctest.Wait()
					want := []string{"store h0"}
					if end.clears {
						want = append(want, "clear")
					}
					if log := m.sink.events(); !slices.Equal(log, want) {
						t.Errorf("log %v, want %v", log, want)
					}
					left := 0
					if name == "stop" {
						left = 3
					}
					if got := m.store.waiting(); len(got) != left {
						t.Errorf("left %v", got)
					}
				})
			})
		}
	}
}

// With full history sync turned off, whatsmeow still gets every batch for its own tables, as before. Nothing is imported
// or shown.
func TestHistoryDownloadsWithoutFullSync(t *testing.T) {
	for name, status := range map[string]int{"found": 0, "gone": http.StatusGone} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newMeowHistory(t)
				row := m.store.rows["s"]
				row.Config.SyncFullHistory = false
				m.store.rows["s"] = row
				fwd := &nameForward{}
				m.eng.SetForwarder(fwd)
				m.media.answer = func(string, int) (int, error) { return status, nil }
				cli := m.connect(t)
				synctest.Wait()
				lids := &lidRecorder{}
				cli.Store.LIDs = lids
				data := historyData("h0", true)
				data.PhoneNumberToLidMappings = []*waHistorySync.PhoneNumberToLIDMapping{{
					PnJID: proto.String("5511888000001@s.whatsapp.net"), LidJID: proto.String("1001@lid"),
				}}
				if !m.deliver(t, cli, "h0", m.media.upload(t, "h0", data)) {
					t.Fatal("not accepted")
				}
				synctest.Wait()
				wantLIDs, wantLog := 1, []string{"GET h0", "DELETE h0"}
				if status != 0 {
					wantLIDs, wantLog = 0, []string{"GET h0"}
				}
				if log := m.media.requests(); !slices.Equal(log, wantLog) || lids.n != wantLIDs {
					t.Errorf("requests %v, %d LID mappings", log, lids.n)
				}
				if state := m.eng.SyncState("s"); state.Status != "idle" || state.Progress != nil {
					t.Errorf("state %s %s", state.Status, state.Progress)
				}
				if log := m.sink.events(); len(log) != 0 || fwd.has("messaging-history.set") || len(m.store.waiting()) != 0 {
					t.Errorf("log %v, events %v, left %v", log, fwd.names(), m.store.waiting())
				}
			})
		})
	}
}

// A notification that cannot be stored is not acknowledged, so WhatsApp sends it again. One that it sends twice is
// imported once.
func TestHistoryNotificationIsStoredFirst(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newHistory(t)
		t.Cleanup(func() { h.eng.Stop(context.Background()) })
		h.connect(t, h.cli)
		h.store.failAdd(errStore)
		if h.cli.emit(batch("a1", false)) {
			t.Error("acknowledged without being stored")
		}
		h.store.failAdd(nil)
		for range 2 {
			if !h.cli.emit(batch("a1", false)) {
				t.Error("not acknowledged")
			}
			synctest.Wait()
		}
		// Only our own account sends notifications.
		foreign := batch("evil", false)
		foreign.Info.IsFromMe = false
		h.cli.emit(foreign)
		synctest.Wait()
		if log := h.sink.events(); !slices.Equal(log, []string{"store a1"}) || !slices.Equal(h.cli.deletions(), []string{"a1"}) {
			t.Errorf("log %v, deleted %v", log, h.cli.deletions())
		}
	})
}

// Full sync can be turned off during an import. Nothing more is imported then, and the web app must not show that it
// waits for more.
func TestHistoryFullSyncTurnedOff(t *testing.T) {
	t.Parallel()
	for name, waiting := range map[string]int{"between two batches": 0, "with batches waiting": 3} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHistory(t)
				t.Cleanup(func() { h.eng.Stop(context.Background()) })
				h.connect(t, h.cli)
				h.emit(h.cli, "a0", false)
				release := h.sink.hold(false)
				for i := range waiting {
					h.cli.emit(batch(fmt.Sprintf("b%d", i), i == waiting-1))
				}
				synctest.Wait()
				if state := h.eng.SyncState("s"); state.Status != "syncing" {
					t.Fatalf("state %s %s", state.Status, state.Progress)
				}
				cfg := h.eng.runtime("s").config()
				cfg.SyncFullHistory = false
				h.eng.Reconfigure("s", cfg, "")
				release()
				h.sink.open()
				time.Sleep(time.Hour)
				synctest.Wait()
				if state := h.eng.SyncState("s"); state.Status != "idle" || state.Progress != nil {
					t.Errorf("state %s %s", state.Status, state.Progress)
				}
				if left := h.store.waiting(); len(left) != 0 {
					t.Errorf("waiting %v", left)
				}
			})
		})
	}
}

// whatsmeow has sent a receipt before the handler runs, so a stop and a short outage must not lose the notification.
func TestHistoryNotificationSurvivesInterruption(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		interrupt func(h *historyCase)
		left      []string
	}{
		"stop": {func(h *historyCase) { h.eng.Stop(context.Background()) }, []string{"N-a1"}},
		"database restart": {func(h *historyCase) {
			h.store.failAdd(&pgconn.PgError{Code: "57P01"})
			time.Sleep(3 * time.Second)
			h.store.failAdd(nil)
		}, []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHistory(t)
				t.Cleanup(func() { h.eng.Stop(context.Background()) })
				h.connect(t, h.cli)
				synctest.Wait()
				h.eng.store = slowStore{h.eng.store}
				accepted := make(chan bool, 1)
				go func() { accepted <- h.cli.emit(batch("a1", true)) }()
				synctest.Wait()
				tt.interrupt(h)
				if !<-accepted {
					t.Error("not accepted")
				}
				synctest.Wait()
				if left := h.store.waiting(); !slices.Equal(left, tt.left) {
					t.Errorf("waiting %v", left)
				}
			})
		})
	}
}

// slowStore needs a moment for each write of a notification.
type slowStore struct{ Store }

func (s slowStore) AddHistoryBatch(ctx context.Context, sessionID, deviceJID, messageID string, notification []byte, onDemand bool) error {
	select {
	case <-ctx.Done():
	case <-time.After(100 * time.Millisecond):
	}
	return s.Store.AddHistoryBatch(ctx, sessionID, deviceJID, messageID, notification, onDemand)
}

// An archive that gives up while it waits for a dial keeps the login. A notification that comes meanwhile must not be
// lost with an acknowledgement.
func TestHistoryNotificationDuringClaimedLogout(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newHistory(t)
		t.Cleanup(func() { h.eng.Stop(context.Background()) })
		h.connect(t, h.cli)
		rt := h.eng.runtime("s")
		op, _ := rt.claimLogout()
		if h.cli.emit(batch("a1", false)) {
			t.Error("acknowledged and dropped")
		}
		rt.finishLogout(op, nil)
		h.emit(h.cli, "a1", true)
		if got := h.progress(t); got.Phase != "complete" || got.Messages != 1 {
			t.Errorf("progress %+v", got)
		}
	})
}

// The database can be away for a moment during an import. The batch is imported again, and its webhook event is not
// repeated.
func TestHistoryImportRetries(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newHistory(t)
		t.Cleanup(func() { h.eng.Stop(context.Background()) })
		fwd := &nameForward{}
		h.eng.SetForwarder(fwd)
		h.connect(t, h.cli)
		h.sink.failWith(&pgconn.PgError{Code: "57P01"}) // the server is shutting down
		h.emit(h.cli, "a1", true)
		if got := h.progress(t); got.Phase != "saving" || len(h.cli.deletions()) != 0 {
			t.Fatalf("progress %+v, deleted %v", got, h.cli.deletions())
		}
		h.sink.failWith(nil)
		time.Sleep(historyDelay)
		synctest.Wait()
		if got := h.progress(t); got.Phase != "complete" || got.Messages != 1 {
			t.Errorf("progress %+v", got)
		}
		n := 0
		for _, name := range fwd.names() {
			if name == "messaging-history.set" {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%d webhook events", n)
		}
	})
}

// whatsmeow stores its part of a batch before the import goes on. A logout ends that too, so nothing is written to the
// tables of a device that it deletes.
func TestHistoryStorageEndsWithLogin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMeowHistory(t)
		cli := m.connect(t)
		synctest.Wait()
		lids := &slowLIDs{}
		cli.Store.LIDs = lids
		data := historyData("h0", true)
		data.PhoneNumberToLidMappings = []*waHistorySync.PhoneNumberToLIDMapping{{
			PnJID: proto.String("5511888000001@s.whatsapp.net"), LidJID: proto.String("1001@lid"),
		}}
		m.deliver(t, cli, "h0", m.media.upload(t, "h0", data))
		synctest.Wait()
		if !lids.writing.Load() || len(m.sink.events()) != 0 {
			t.Fatalf("writing %v, log %v", lids.writing.Load(), m.sink.events())
		}
		if err := m.eng.Logout(context.Background(), "s"); err != nil {
			t.Fatal(err)
		}
		if lids.writing.Load() {
			t.Error("whatsmeow still writes after the logout")
		}
	})
}

// slowLIDs needs an hour for a write, unless its context ends.
type slowLIDs struct {
	store.NoopStore
	writing atomic.Bool
}

func (s *slowLIDs) PutManyLIDMappings(ctx context.Context, _ []store.LIDMapping) error {
	s.writing.Store(true)
	defer s.writing.Store(false)
	select {
	case <-ctx.Done():
	case <-time.After(time.Hour):
	}
	return ctx.Err()
}

// While the database is away, the worker of each queue asks for the next batch only now and then.
func TestHistoryQueueErrorPauses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHistory(t)
		t.Cleanup(func() { h.eng.Stop(context.Background()) })
		queue := &brokenQueue{Store: h.eng.store}
		h.eng.store = queue
		h.connect(t, h.cli)
		time.Sleep(time.Minute)
		if n := queue.calls.Load(); n < 10 || n > 40 {
			t.Errorf("%d queries in a minute for two queues", n)
		}
	})
}

type brokenQueue struct {
	Store
	calls atomic.Int32
}

func (q *brokenQueue) NextHistoryBatch(context.Context, string, string, bool) (*HistoryBatch, error) {
	q.calls.Add(1)
	return nil, errStore
}

// A panic in one batch is a failed import. The server and the next batch go on.
func TestHistoryBatchPanics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHistory(t)
		t.Cleanup(func() { h.eng.Stop(context.Background()) })
		h.eng.sink = panicSink{h.sink}
		h.connect(t, h.cli)
		h.emit(h.cli, "boom", false)
		h.emit(h.cli, "a1", true)
		if log := h.sink.events(); !slices.Equal(log, []string{"store a1"}) || len(h.store.waiting()) != 0 {
			t.Errorf("log %v, waiting %v", log, h.store.waiting())
		}
		if state := h.eng.SyncState("s"); state.Status != "error" {
			t.Errorf("state %s %s", state.Status, state.Progress)
		}
	})
}

type panicSink struct{ *historySink }

func (s panicSink) StoreMessage(ctx context.Context, sessionID string, env *normalize.Envelope, source appev.Source, own, request string) (*StoredRef, error) {
	if env.Key().ID == "boom" {
		panic("boom")
	}
	return s.historySink.StoreMessage(ctx, sessionID, env, source, own, request)
}

type lidRecorder struct {
	store.NoopStore
	n int
}

func (r *lidRecorder) PutManyLIDMappings(_ context.Context, mappings []store.LIDMapping) error {
	r.n += len(mappings)
	return nil
}

// meowHistory is a historyCase with real whatsmeow clients. They have no socket, and media is a fake server.
type meowHistory struct {
	*historyCase
	media   *mediaServer
	next    *whatsmeow.Client
	missing bool // the stored device is gone
}

func newMeowHistory(t *testing.T) *meowHistory {
	t.Helper()
	m := &meowHistory{historyCase: newHistory(t), media: &mediaServer{files: map[string][]byte{}}}
	m.eng.opener = m
	t.Cleanup(func() { m.eng.Stop(context.Background()) })
	return m
}

// Open goes through the production opener, so the client has the production settings.
func (m *meowHistory) Open(ctx context.Context, id, device string, payload func() (string, bool), reconnect func(error) bool) (Client, string, error) {
	opened, _, err := (&meowOpener{container: newDeviceContainer(nil), socketTimeout: time.Second}).Open(ctx, id, "", payload, reconnect)
	if err != nil {
		return nil, "", err
	}
	stored := opened.(*meowClient).cli.Store
	stored.ID = &types.JID{User: "1555", Device: 1, Server: types.DefaultUserServer}
	quiet := &store.NoopStore{}
	stored.SetAllStores(quiet)
	stored.LIDs, stored.Container = quiet, quiet
	if m.missing {
		device = ""
	}
	return m.offline(opened.(*meowClient)), device, nil
}

// offline makes a client the next one, without a socket and with the fake media server.
func (m *meowHistory) offline(opened *meowClient) Client {
	cli := opened.cli
	cli.Log = waLog.Noop
	cli.SetMediaHTTPClient(&http.Client{Transport: m.media})
	setMediaConn(cli, &whatsmeow.MediaConn{TTL: 1 << 30, FetchedAt: time.Now(), Hosts: []whatsmeow.MediaConnHost{{Hostname: "media.test"}}})
	m.next = cli
	return offlineClient{opened}
}

func (m *meowHistory) connect(t *testing.T) *whatsmeow.Client {
	t.Helper()
	if err := m.eng.Connect(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	internals(m.next).DispatchEvent(&events.Connected{})
	return m.next
}

// notify uploads a batch and delivers its notification the way whatsmeow does after it decrypted a message.
func (m *meowHistory) notify(t *testing.T, cli *whatsmeow.Client, id string, complete bool) {
	t.Helper()
	if !m.deliver(t, cli, id, m.media.upload(t, id, historyData(id, complete))) {
		t.Fatalf("%s was not processed", id)
	}
}

func (m *meowHistory) deliver(t *testing.T, cli *whatsmeow.Client, id string, notif *waE2E.HistorySyncNotification) bool {
	t.Helper()
	info := &types.MessageInfo{
		MessageSource: types.MessageSource{Chat: cli.Store.ID.ToNonAD(), Sender: cli.Store.ID.ToNonAD(), IsFromMe: true},
		ID:            "N-" + id, Category: "peer",
	}
	return !internals(cli).HandleDecryptedMessage(cli.BackgroundEventCtx, info, &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_HISTORY_SYNC_NOTIFICATION.Enum(), HistorySyncNotification: notif,
	}}, 0)
}

// internals lets a test deliver what would come from the socket.
func internals(cli *whatsmeow.Client) *whatsmeow.DangerousInternalClient {
	return cli.DangerousInternals() //nolint:staticcheck // SA1019: marked deprecated as a warning; the only way in without a socket
}

// offlineClient does not dial and has no device in a database.
type offlineClient struct{ *meowClient }

func (offlineClient) Connect() error               { return nil }
func (offlineClient) Logout(context.Context) error { return nil }
func (offlineClient) Delete(context.Context) error { return nil }

// setMediaConn stands in for the answer to whatsmeow's media_conn query, which needs a socket.
func setMediaConn(cli *whatsmeow.Client, conn *whatsmeow.MediaConn) (old *whatsmeow.MediaConn) {
	value := reflect.ValueOf(cli).Elem()
	lock := (*sync.Mutex)(unsafe.Pointer(value.FieldByName("mediaConnLock").UnsafeAddr()))
	cache := (**whatsmeow.MediaConn)(unsafe.Pointer(value.FieldByName("mediaConnCache").UnsafeAddr()))
	lock.Lock()
	defer lock.Unlock()
	old, *cache = *cache, conn
	return old
}

// mediaServer is WhatsApp's media server as an http.RoundTripper, because a real connection does not work with synctest.
type mediaServer struct {
	mu    sync.Mutex
	files map[string][]byte
	gates map[string]chan struct{}
	log   []string // "GET h1", "DELETE h1"
	// answer replaces the response to the nth GET of a file, from 1. Status 0 is the normal answer.
	answer func(id string, n int) (status int, err error)
}

// upload encrypts a batch as the phone does.
func (s *mediaServer) upload(t *testing.T, id string, data *waHistorySync.HistorySync) *waE2E.HistorySyncNotification {
	t.Helper()
	raw, err := proto.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return s.uploadRaw(t, id, deflate(t, raw))
}

func (s *mediaServer) uploadRaw(t *testing.T, id string, plain []byte) *waE2E.HistorySyncNotification {
	t.Helper()
	key := bytes.Repeat([]byte{7}, 32)
	expanded := hkdfutil.SHA256(key, nil, []byte(whatsmeow.MediaHistory), 112)
	file, err := cbcutil.Encrypt(expanded[16:48], expanded[:16], plain)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, expanded[48:80])
	mac.Write(expanded[:16])
	mac.Write(file)
	file = append(file, mac.Sum(nil)[:10]...)
	s.mu.Lock()
	s.files[id] = file
	s.mu.Unlock()
	plainSum, fileSum := sha256.Sum256(plain), sha256.Sum256(file)
	return &waE2E.HistorySyncNotification{
		DirectPath: proto.String("/v/" + id + "?ccb=1"), MediaKey: key, FileSHA256: plainSum[:], FileEncSHA256: fileSum[:],
		EncHandle: proto.String(id),
	}
}

func deflate(t *testing.T, raw []byte) []byte {
	t.Helper()
	var out bytes.Buffer
	w := zlib.NewWriter(&out)
	if _, err := w.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// hold makes the downloads of id wait until release is called or their request ends.
func (s *mediaServer) hold(id string) (release func()) {
	gate := make(chan struct{})
	s.mu.Lock()
	if s.gates == nil {
		s.gates = map[string]chan struct{}{}
	}
	s.gates[id] = gate
	s.mu.Unlock()
	return func() { close(gate) }
}

func (s *mediaServer) RoundTrip(req *http.Request) (*http.Response, error) {
	id := path.Base(req.URL.Path)
	if req.Method == http.MethodDelete {
		id = req.URL.Query().Get("e_handle")
	}
	id, _, _ = strings.Cut(id, "&")
	s.mu.Lock()
	entry := req.Method + " " + id
	s.log = append(s.log, entry)
	n := 0
	for _, got := range s.log {
		if got == entry {
			n++
		}
	}
	file, gate, answer := s.files[id], s.gates[id], s.answer
	if req.Method == http.MethodDelete {
		delete(s.files, id)
	}
	s.mu.Unlock()
	if req.Method == http.MethodGet && gate != nil {
		select {
		case <-gate:
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	}
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	status := http.StatusOK
	if file == nil {
		status = http.StatusNotFound
	}
	if req.Method == http.MethodGet && answer != nil {
		code, err := answer(id, n)
		if err != nil {
			return nil, err
		}
		if code != 0 {
			status = code
		}
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(file)), Request: req}, nil
}

func (s *mediaServer) count(request string) int {
	n := 0
	for _, got := range s.requests() {
		if got == request {
			n++
		}
	}
	return n
}

func (s *mediaServer) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.log)
}
