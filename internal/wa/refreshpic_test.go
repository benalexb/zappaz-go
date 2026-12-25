package wa

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	waevents "go.mau.fi/whatsmeow/types/events"
)

const (
	pictureJID = "5511900007777@s.whatsapp.net"
	pictureOld = "https://cdn.example/pic-refresh-old.jpg"
	pictureNew = "https://cdn.example/pic-refresh-new.jpg"
)

func TestRefreshProfilePicture(t *testing.T) {
	t.Run("missing runtime", func(t *testing.T) {
		logs := logging.Capture(t)
		store := &picStore{id: "refresh-missing", status: "open", enabled: true}
		eng := NewWith(Deps{Store: store, Sink: &recSink{}, Forward: &recForward{}})
		t.Cleanup(func() { eng.Stop(context.Background()) })
		err := eng.RefreshProfilePicture(t.Context(), "refresh-missing")
		if !errors.Is(err, errSessionNotFound) || err.Error() != "Session not found" {
			t.Fatal(err)
		}
		calls, writes := store.snapshot()
		if calls != 0 || len(writes) != 0 {
			t.Fatalf("calls %d writes %d", calls, len(writes))
		}
		if logs.String() != "" {
			t.Fatal(logs.String())
		}
	})

	t.Run("changed url", func(t *testing.T) {
		eng, store, cli := openPictureRuntime(t, "refresh-changed", pictureJID, nil)
		cli.info = &types.ProfilePictureInfo{URL: pictureNew}
		inv := watchSessions(t, "refresh-changed")
		if err := eng.RefreshProfilePicture(t.Context(), "refresh-changed"); err != nil {
			t.Fatal(err)
		}
		if !cli.full || cli.jid != pictureJID {
			t.Fatalf("full %v jid match %v", cli.full, cli.jid == pictureJID)
		}
		calls, writes := store.snapshot()
		if calls != 1 || len(writes) != 1 || writes[0] == nil || *writes[0] != pictureNew {
			t.Fatalf("calls %d writes %v", calls, writes)
		}
		got := inv()
		if len(got) != 1 || got[0].OwnerID != "owner" || got[0].Origin != nil || got[0].Resource != events.ResourceSessions {
			t.Fatalf("invalidations %#v", got)
		}
		info, ok := eng.Info("refresh-changed")
		if !ok || info.ProfilePictureURL != pictureNew {
			t.Fatalf("picture %q ok %v", info.ProfilePictureURL, ok)
		}
	})

	t.Run("same url", func(t *testing.T) {
		eng, store, cli := openPictureRuntime(t, "refresh-same", pictureJID, strPtr(pictureOld))
		cli.info = &types.ProfilePictureInfo{URL: pictureOld}
		inv := watchSessions(t, "refresh-same")
		if err := eng.RefreshProfilePicture(t.Context(), "refresh-same"); err != nil {
			t.Fatal(err)
		}
		calls, writes := store.snapshot()
		if calls != 1 || len(writes) != 0 {
			t.Fatalf("calls %d writes %d", calls, len(writes))
		}
		if len(inv()) != 0 {
			t.Fatalf("invalidations %#v", inv())
		}
		info, _ := eng.Info("refresh-same")
		if info.ProfilePictureURL != pictureOld {
			t.Fatalf("picture %q", info.ProfilePictureURL)
		}
	})

	t.Run("not set clears a stored url", func(t *testing.T) {
		assertClears(t, "refresh-unset", nil, whatsmeow.ErrProfilePictureNotSet)
	})

	t.Run("not set keeps null", func(t *testing.T) {
		assertKeepsNull(t, "refresh-unset-null", nil, whatsmeow.ErrProfilePictureNotSet)
	})

	t.Run("unauthorized clears a stored url", func(t *testing.T) {
		assertClears(t, "refresh-hidden", nil, whatsmeow.ErrProfilePictureUnauthorized)
	})

	t.Run("empty url clears a stored url", func(t *testing.T) {
		assertClears(t, "refresh-empty", &types.ProfilePictureInfo{URL: ""}, nil)
	})

	t.Run("nil info clears a stored url", func(t *testing.T) {
		assertClears(t, "refresh-nil-info", nil, nil)
	})

	t.Run("stale generation", func(t *testing.T) {
		eng, store, cli := openPictureRuntime(t, "refresh-stale", pictureJID, strPtr(pictureOld))
		cli.info = &types.ProfilePictureInfo{URL: pictureNew}
		rt := eng.runtime("refresh-stale")
		cli.hook = func(context.Context) {
			rt.mu.Lock()
			rt.gen++
			rt.mu.Unlock()
		}
		inv := watchSessions(t, "refresh-stale")
		if err := eng.RefreshProfilePicture(t.Context(), "refresh-stale"); err != nil {
			t.Fatal(err)
		}
		calls, writes := store.snapshot()
		if calls != 0 || len(writes) != 0 || len(inv()) != 0 {
			t.Fatalf("calls %d writes %d inv %d", calls, len(writes), len(inv()))
		}
		info, _ := eng.Info("refresh-stale")
		if info.ProfilePictureURL != pictureOld {
			t.Fatalf("picture %q", info.ProfilePictureURL)
		}
	})

	t.Run("fetch error", func(t *testing.T) {
		eng, store, cli := openPictureRuntime(t, "refresh-err", pictureJID, strPtr(pictureOld))
		cli.err = errors.New("picture down")
		inv := watchSessions(t, "refresh-err")
		err := eng.RefreshProfilePicture(t.Context(), "refresh-err")
		if err == nil || err.Error() != "picture down" {
			t.Fatal(err)
		}
		calls, writes := store.snapshot()
		if calls != 0 || len(writes) != 0 || len(inv()) != 0 {
			t.Fatalf("calls %d writes %d inv %d", calls, len(writes), len(inv()))
		}
	})

	t.Run("inactive runtime", func(t *testing.T) {
		cases := []struct {
			name string
			edit func(*Runtime)
		}{
			{name: "closed", edit: func(rt *Runtime) { rt.status = "close" }},
			{name: "no jid", edit: func(rt *Runtime) { rt.jid = "" }},
			{name: "no client", edit: func(rt *Runtime) { rt.client = nil }},
			{name: "marked", edit: func(rt *Runtime) { rt.marked = true }},
			{name: "logout", edit: func(rt *Runtime) { rt.logout = &logoutOp{done: make(chan struct{})} }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				id := "refresh-skip-" + tc.name
				eng, store, cli := openPictureRuntime(t, id, pictureJID, strPtr(pictureOld))
				cli.info = &types.ProfilePictureInfo{URL: pictureNew}
				rt := eng.runtime(id)
				rt.mu.Lock()
				tc.edit(rt)
				rt.mu.Unlock()
				if err := eng.RefreshProfilePicture(t.Context(), id); err != nil {
					t.Fatal(err)
				}
				calls, writes := store.snapshot()
				if calls != 0 || len(writes) != 0 {
					t.Fatalf("calls %d writes %d", calls, len(writes))
				}
			})
		}
	})

	t.Run("disabled or archived or not open", func(t *testing.T) {
		cases := []struct {
			name string
			edit func(*picStore)
		}{
			{name: "disabled", edit: func(s *picStore) { s.enabled = false }},
			{name: "archived", edit: func(s *picStore) { s.archived = true }},
			{name: "not open", edit: func(s *picStore) { s.status = "close" }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				id := "refresh-row-" + strings.ReplaceAll(tc.name, " ", "-")
				eng, store, cli := openPictureRuntime(t, id, pictureJID, strPtr(pictureOld))
				cli.info = &types.ProfilePictureInfo{URL: pictureNew}
				tc.edit(store)
				inv := watchSessions(t, id)
				if err := eng.RefreshProfilePicture(t.Context(), id); err != nil {
					t.Fatal(err)
				}
				calls, writes := store.snapshot()
				if calls != 1 || len(writes) != 0 || len(inv()) != 0 {
					t.Fatalf("calls %d writes %d inv %d", calls, len(writes), len(inv()))
				}
				info, _ := eng.Info(id)
				if info.ProfilePictureURL != pictureOld {
					t.Fatalf("picture %q", info.ProfilePictureURL)
				}
			})
		}
	})
}

func TestRefreshProfileOnConnect(t *testing.T) {
	t.Run("writes after presence", func(t *testing.T) {
		logs := logging.Capture(t)
		id := "refresh-connect"
		eng, store, cli := connectPictureRuntime(t, id)
		cli.info = &types.ProfilePictureInfo{URL: pictureNew}
		inv := watchSessions(t, id)
		cli.emit(&waevents.Connected{})
		waitPicture(t, func() bool {
			_, writes := store.snapshot()
			return len(writes) == 1 && len(inv()) == 2
		})
		calls, writes := store.snapshot()
		if calls != 1 || writes[0] == nil || *writes[0] != pictureNew {
			t.Fatalf("calls %d writes %v", calls, writes)
		}
		info, ok := eng.Info(id)
		if !ok || info.Status != "open" || info.ProfilePictureURL != pictureNew {
			t.Fatalf("status %s picture %q ok %v", info.Status, info.ProfilePictureURL, ok)
		}
		eng.Stop(context.Background())
		text := logs.String()
		if strings.Contains(text, "cdn.example") || strings.Contains(text, "5511900007777") || strings.Contains(text, pictureJID) {
			t.Fatal(text)
		}
	})

	t.Run("error stays connected", func(t *testing.T) {
		logs := logging.Capture(t)
		id := "refresh-connect-err"
		eng, store, cli := connectPictureRuntime(t, id)
		cli.info = &types.ProfilePictureInfo{URL: pictureNew}
		cli.err = errors.New("picture down")
		cli.emit(&waevents.Connected{})
		eng.Stop(context.Background())
		calls, writes := store.snapshot()
		if calls != 0 || len(writes) != 0 {
			t.Fatalf("calls %d writes %d", calls, len(writes))
		}
		info, ok := eng.Info(id)
		if !ok || info.Status != "open" {
			t.Fatalf("status %s ok %v", info.Status, ok)
		}
		text := logs.String()
		if !strings.Contains(text, "Failed to refresh session profile picture") || !strings.Contains(text, id) {
			t.Fatal(text)
		}
		if strings.Contains(text, "cdn.example") || strings.Contains(text, "5511900007777") {
			t.Fatal(text)
		}
	})
}

func TestRefreshProfilePictureStops(t *testing.T) {
	id := "refresh-stop"
	eng, _, cli := connectPictureRuntime(t, id)
	started := make(chan struct{})
	cli.hook = func(ctx context.Context) {
		close(started)
		<-ctx.Done()
	}
	cli.info = &types.ProfilePictureInfo{URL: pictureNew}
	cli.emit(&waevents.Connected{})
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("refresh did not start")
	}
	done := make(chan struct{})
	go func() {
		eng.Stop(context.Background())
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("stop hung")
	}
}

func TestRefreshProfilePictureRow(t *testing.T) {
	pool := testdb.New(t)
	session := fixtures.Session(t, pool, fixtures.SessionOpts{})
	store := NewStore(pool)
	open := "open"
	setSession(t, pool, session.ID, &open, false, false, false, false)

	if changed := putPicture(t, store, session.ID, strPtr(pictureOld)); !changed || !ptrEqual(sessionPicture(t, pool, session.ID), strPtr(pictureOld)) {
		t.Fatal(changed, sessionPicture(t, pool, session.ID))
	}
	if changed := putPicture(t, store, session.ID, strPtr(pictureOld)); changed {
		t.Fatal("same url wrote")
	}
	if changed := putPicture(t, store, session.ID, strPtr(pictureNew)); !changed || !ptrEqual(sessionPicture(t, pool, session.ID), strPtr(pictureNew)) {
		t.Fatal(changed, sessionPicture(t, pool, session.ID))
	}
	if changed := putPicture(t, store, session.ID, nil); !changed || sessionPicture(t, pool, session.ID) != nil {
		t.Fatal(changed, sessionPicture(t, pool, session.ID))
	}
	if changed := putPicture(t, store, session.ID, nil); changed || sessionPicture(t, pool, session.ID) != nil {
		t.Fatal(changed, sessionPicture(t, pool, session.ID))
	}
	if changed := putPicture(t, store, session.ID, strPtr(pictureOld)); !changed {
		t.Fatal(changed)
	}
	setSession(t, pool, session.ID, nil, false, true, false, false)
	if changed := putPicture(t, store, session.ID, strPtr(pictureNew)); changed || !ptrEqual(sessionPicture(t, pool, session.ID), strPtr(pictureOld)) {
		t.Fatal("disabled", changed, sessionPicture(t, pool, session.ID))
	}
	setSession(t, pool, session.ID, nil, true, true, true, true)
	if changed := putPicture(t, store, session.ID, strPtr(pictureNew)); changed || !ptrEqual(sessionPicture(t, pool, session.ID), strPtr(pictureOld)) {
		t.Fatal("archived", changed, sessionPicture(t, pool, session.ID))
	}
	closed := "close"
	setSession(t, pool, session.ID, &closed, true, true, false, true)
	if changed := putPicture(t, store, session.ID, strPtr(pictureNew)); changed || !ptrEqual(sessionPicture(t, pool, session.ID), strPtr(pictureOld)) {
		t.Fatal("closed", changed, sessionPicture(t, pool, session.ID))
	}
	setSession(t, pool, session.ID, &open, false, false, false, false)
	if changed := putPicture(t, store, session.ID, strPtr(pictureNew)); !changed || !ptrEqual(sessionPicture(t, pool, session.ID), strPtr(pictureNew)) {
		t.Fatal("reopened", changed, sessionPicture(t, pool, session.ID))
	}
}

func assertClears(t *testing.T, id string, info *types.ProfilePictureInfo, fetchErr error) {
	t.Helper()
	eng, store, cli := openPictureRuntime(t, id, pictureJID, strPtr(pictureOld))
	cli.info = info
	cli.err = fetchErr
	inv := watchSessions(t, id)
	if err := eng.RefreshProfilePicture(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	calls, writes := store.snapshot()
	if calls != 1 || len(writes) != 1 || writes[0] != nil {
		t.Fatalf("calls %d writes %v", calls, writes)
	}
	if len(inv()) != 1 {
		t.Fatalf("invalidations %d", len(inv()))
	}
	got, _ := eng.Info(id)
	if got.ProfilePictureURL != "" {
		t.Fatalf("picture %q", got.ProfilePictureURL)
	}
}

func assertKeepsNull(t *testing.T, id string, info *types.ProfilePictureInfo, fetchErr error) {
	t.Helper()
	eng, store, cli := openPictureRuntime(t, id, pictureJID, nil)
	cli.info = info
	cli.err = fetchErr
	inv := watchSessions(t, id)
	if err := eng.RefreshProfilePicture(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	calls, writes := store.snapshot()
	if calls != 1 || len(writes) != 0 || len(inv()) != 0 {
		t.Fatalf("calls %d writes %d inv %d", calls, len(writes), len(inv()))
	}
}

func openPictureRuntime(t *testing.T, id, jid string, current *string) (*Engine, *picStore, *picClient) {
	t.Helper()
	cli := &picClient{fakeClient: newFake(true)}
	cli.user = jid
	store := newPicStore(id, current)
	eng := NewWith(Deps{Store: store, Opener: &fakeOpener{cli: cli}, Sink: &recSink{}, Forward: &recForward{}})
	t.Cleanup(func() { eng.Stop(context.Background()) })
	rt := eng.add(Row{ID: id, UserID: "owner", Enabled: true, Status: "open", JID: jid, Config: Config{ClientConnectionName: "ZappaZ"}})
	rt.mu.Lock()
	rt.status = "open"
	rt.jid = jid
	rt.client = cli
	if current != nil {
		rt.picture = *current
	}
	rt.mu.Unlock()
	return eng, store, cli
}

func connectPictureRuntime(t *testing.T, id string) (*Engine, *picStore, *picClient) {
	t.Helper()
	cli := &picClient{fakeClient: newFake(true)}
	cli.user = pictureJID
	store := newPicStore(id, nil)
	store.status = "open"
	eng := NewWith(Deps{Store: store, Opener: &fakeOpener{cli: cli}, Sink: &recSink{}, Forward: &recForward{}})
	t.Cleanup(func() { eng.Stop(context.Background()) })
	if err := eng.Connect(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	return eng, store, cli
}

func newPicStore(id string, current *string) *picStore {
	return &picStore{
		memStore: memStore{rows: map[string]Row{
			id: {ID: id, UserID: "owner", Enabled: true, Status: "close", DisplayName: "n", Config: Config{ClientConnectionName: "ZappaZ"}},
		}},
		id: id, status: "open", enabled: true, picture: cloneString(current),
	}
}

func watchSessions(t *testing.T, id string) func() []events.AppInvalidation {
	t.Helper()
	var mu sync.Mutex
	var got []events.AppInvalidation
	stop := events.Default().SubscribeApp(func(inv events.AppInvalidation) {
		if inv.Resource != events.ResourceSessions || inv.SessionID != id {
			return
		}
		mu.Lock()
		got = append(got, inv)
		mu.Unlock()
	})
	t.Cleanup(stop)
	return func() []events.AppInvalidation {
		mu.Lock()
		defer mu.Unlock()
		return append([]events.AppInvalidation(nil), got...)
	}
}

func waitPicture(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ready() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("picture refresh did not finish")
}

func putPicture(t *testing.T, store Store, id string, url *string) bool {
	t.Helper()
	changed, err := store.UpdatePicture(t.Context(), id, url)
	if err != nil {
		t.Fatal(err)
	}
	return changed
}

func setSession(t *testing.T, pool *pgxpool.Pool, id string, status *string, enabled, setEnabled, archived, setArchived bool) {
	t.Helper()
	err := dbq.New(pool).UpdateWASessionFields(t.Context(), dbq.UpdateWASessionFieldsParams{
		SetEnabled: setEnabled, Enabled: enabled,
		SetArchived: setArchived, Archived: archived,
		SetStatus: status != nil, Status: status,
		Now: clock.Now(), ID: id,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func sessionPicture(t *testing.T, pool *pgxpool.Pool, id string) *string {
	t.Helper()
	row, err := dbq.New(pool).GetPublicSession(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return row.ProfilePictureUrl
}

func ptrEqual(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func cloneString(s *string) *string {
	if s == nil {
		return nil
	}
	v := *s
	return &v
}

type picClient struct {
	*fakeClient
	info *types.ProfilePictureInfo
	err  error
	full bool
	jid  string
	hook func(context.Context)
}

func (c *picClient) GetProfilePictureInfo(ctx context.Context, jid types.JID, params *whatsmeow.GetProfilePictureParams) (*types.ProfilePictureInfo, error) {
	c.full = params != nil && !params.Preview
	c.jid = jid.String()
	if c.hook != nil {
		c.hook(ctx)
	}
	if c.err != nil {
		return nil, c.err
	}
	return c.info, nil
}

type picStore struct {
	memStore
	mu       sync.Mutex
	id       string
	status   string
	enabled  bool
	archived bool
	picture  *string
	calls    int
	writes   []*string
}

func (s *picStore) UpdatePicture(_ context.Context, id string, url *string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if id != s.id || s.status != "open" || !s.enabled || s.archived || ptrEqual(s.picture, url) {
		return false, nil
	}
	s.picture = cloneString(url)
	s.writes = append(s.writes, cloneString(url))
	return true, nil
}

func (s *picStore) snapshot() (int, []*string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*string, len(s.writes))
	copy(out, s.writes)
	return s.calls, out
}
