package sessions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"go.mau.fi/whatsmeow/proto/waAdv"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"
)

const archiveDevice = "5511999999999:7@s.whatsapp.net"

// A session whose first connection failed has a runtime and no client while it waits for the next attempt. Archiving it
// still deletes the login, the messages and the media.
func TestArchiveRefusedSession(t *testing.T) {
	a := newArchiveFixture(t)
	a.loadRefused(t)
	if err := a.svc.Archive(t.Context(), a.id); err != nil {
		t.Fatal(err)
	}
	a.wantArchived(t)
	a.wantCleared(t)
	if got := a.devices.list(); !slices.Equal(got, []string{archiveDevice}) {
		t.Fatalf("deleted devices %v", got)
	}
	if a.engine.Loaded(a.id) {
		t.Fatal("runtime left after the archive")
	}
}

// A disabled session has no runtime. It can still hold data, for example after a cleanup that failed.
func TestArchiveSessionThatWasNeverLoaded(t *testing.T) {
	a := newArchiveFixture(t)
	a.exec(t, `UPDATE wa_sessions SET enabled = false WHERE id = $1`, a.id)
	if err := a.svc.Archive(t.Context(), a.id); err != nil {
		t.Fatal(err)
	}
	a.wantArchived(t)
	a.wantCleared(t)
	if got := a.devices.list(); !slices.Equal(got, []string{archiveDevice}) {
		t.Fatalf("deleted devices %v", got)
	}
	if a.engine.Loaded(a.id) {
		t.Fatal("runtime left after the archive")
	}
}

// A storage failure is returned and the session is not archived. The call works again after the storage
// is back, on the same process and on a new one.
func TestArchiveCleanupFailure(t *testing.T) {
	for name, tc := range map[string]struct{ loaded, enabled, restart bool }{
		"retry":                         {loaded: true, enabled: true},
		"restart before the retry":      {loaded: true, enabled: true, restart: true},
		"never loaded":                  {},
		"never loaded, then a restart":  {restart: true},
		"enabled but not loaded, retry": {enabled: true},
	} {
		t.Run(name, func(t *testing.T) {
			a := newArchiveFixture(t)
			if !tc.enabled {
				a.exec(t, `UPDATE wa_sessions SET enabled = false WHERE id = $1`, a.id)
			}
			if tc.loaded {
				a.loadRefused(t)
			}
			// An unknown storage name makes the cleanup fail before it deletes anything.
			a.exec(t, `INSERT INTO wa_conversation_deletions (conversation_id, session_id, jid, history_before, storages)
				VALUES ('gone', $1, '5511888888888@s.whatsapp.net', now(), '{nope}')`, a.id)
			for range 2 {
				err := a.svc.Archive(t.Context(), a.id)
				var app *apperr.Error
				if !errors.As(err, &app) || app.Code != apperr.CodeStorageUnavailable {
					t.Fatalf("archive %v", err)
				}
				if archived, enabled, status, _ := a.row(t); archived || enabled != tc.enabled || status != "close" {
					t.Fatalf("archived %v enabled %v status %s", archived, enabled, status)
				}
				if a.count(t, "wa_messages") != 1 {
					t.Fatal("messages deleted by a failed cleanup")
				}
				if a.engine.Loaded(a.id) != tc.enabled {
					t.Fatalf("loaded %v", a.engine.Loaded(a.id))
				}
			}
			a.exec(t, `DELETE FROM wa_conversation_deletions WHERE session_id = $1`, a.id)
			if tc.restart {
				a.restart(t)
			}
			if err := a.svc.Archive(t.Context(), a.id); err != nil {
				t.Fatal(err)
			}
			a.wantArchived(t)
			a.wantCleared(t)
		})
	}
}

// The production device table, with no runtime and no client to delete the login through.
func TestArchiveDeletesStoredLogin(t *testing.T) {
	a := newArchiveFixture(t)
	sqlDB := stdlib.OpenDBFromPool(a.pool)
	t.Cleanup(func() { _ = sqlDB.Close() })
	container := sqlstore.NewWithDB(sqlDB, "postgres", waLog.Noop)
	device := container.NewDevice()
	jid, err := types.ParseJID(archiveDevice)
	if err != nil {
		t.Fatal(err)
	}
	device.ID = &jid
	device.Account = &waAdv.ADVSignedDeviceIdentity{
		Details: []byte{1}, AccountSignature: make([]byte, 64),
		AccountSignatureKey: make([]byte, 32), DeviceSignature: make([]byte, 64),
	}
	device.Platform = "android"
	if err := container.PutDevice(t.Context(), device); err != nil {
		t.Fatal(err)
	}
	engine := wa.Open(sqlDB, wa.NewStore(a.pool), a.sink)
	t.Cleanup(func() { engine.Stop(context.Background()) })
	svc := New(a.pool, a.media, 20, engine, a.clean)
	a.exec(t, `UPDATE wa_sessions SET enabled = false WHERE id = $1`, a.id)
	if err := svc.Archive(t.Context(), a.id); err != nil {
		t.Fatal(err)
	}
	a.wantArchived(t)
	a.wantCleared(t)
	left, err := container.GetAllDevices(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatalf("%d logins left", len(left))
	}
}

// The runtime that the cleanup of a disabled session needs must not change what an update does meanwhile.
func TestUpdateDuringArchiveOfDisabledSession(t *testing.T) {
	for name, tc := range map[string]struct {
		body    map[string]any
		enabled bool
	}{
		"rename": {body: map[string]any{"displayName": "Vendas"}},
		"enable": {body: map[string]any{"enabled": true}, enabled: true},
	} {
		t.Run(name, func(t *testing.T) {
			a := newArchiveFixture(t)
			a.exec(t, `UPDATE wa_sessions SET enabled = false WHERE id = $1`, a.id)
			clearing, gate := make(chan struct{}), make(chan struct{})
			down := errors.New("storage down")
			a.sink.clear = func() error {
				close(clearing)
				<-gate
				return down
			}
			archived := make(chan error, 1)
			go func() { archived <- a.svc.Archive(context.Background(), a.id) }()
			<-clearing
			// The wait for a QR code ends with the request. No client can dial while the archive runs.
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			_, err := a.svc.Update(ctx, Caller{UserID: a.userID, Role: "ADMIN"}, a.id, tc.body)
			close(gate)
			if archiveErr := <-archived; !errors.Is(archiveErr, down) {
				t.Fatalf("archive %v", archiveErr)
			}
			if !tc.enabled && err != nil {
				t.Fatalf("update %v", err)
			}
			if _, enabled, _, _ := a.row(t); enabled != tc.enabled || a.engine.Loaded(a.id) != tc.enabled {
				t.Fatalf("enabled %v loaded %v", enabled, a.engine.Loaded(a.id))
			}
		})
	}
}

// Connects that race an archive on the real store must not leave a runtime behind.
func TestConnectRacingArchive(t *testing.T) {
	a := newArchiveFixture(t)
	for range 20 {
		a.exec(t, `UPDATE wa_sessions SET enabled = true, archived = false WHERE id = $1`, a.id)
		stop := make(chan struct{})
		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() {
				for {
					select {
					case <-stop:
						return
					default:
						_ = a.engine.Connect(context.Background(), a.id)
					}
				}
			})
		}
		err := a.svc.Archive(t.Context(), a.id)
		close(stop)
		wg.Wait()
		if err != nil {
			t.Fatal(err)
		}
		if a.engine.Loaded(a.id) {
			t.Fatal("an archived session has a runtime")
		}
	}
}

type archiveFixture struct {
	pool    *pgxpool.Pool
	media   config.MediaStorage
	clean   *Cleaner
	engine  *wa.Engine
	devices *archiveDevices
	svc     *Service
	sink    *clearSink
	userID  string
	id      string
	file    string
}

// newArchiveFixture stores an enabled, closed session with a login, one message and one media file.
func newArchiveFixture(t *testing.T) *archiveFixture {
	t.Helper()
	a := &archiveFixture{pool: testdb.New(t), media: config.MediaStorage{Driver: "fs", Path: t.TempDir()}, devices: &archiveDevices{}}
	user := fixtures.User(t, a.pool, fixtures.UserOpts{})
	a.userID = user.ID
	a.id = fixtures.Session(t, a.pool, fixtures.SessionOpts{UserID: user.ID}).ID
	fixtures.Message(t, a.pool, a.id, fixtures.Conversation(t, a.pool, a.id).ID)
	a.exec(t, `UPDATE wa_sessions SET status = 'close', enabled = true, jid = '5511999999999@s.whatsapp.net', device_jid = $2 WHERE id = $1`, a.id, archiveDevice)
	prefix, err := sessionPrefix(a.id)
	if err != nil {
		t.Fatal(err)
	}
	a.file = filepath.Join(a.media.Path, prefix, "conversation", "file")
	if err := os.MkdirAll(filepath.Dir(a.file), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.clean = NewCleaner(a.pool, a.media)
	a.sink = &clearSink{Cleaner: a.clean}
	a.start(t)
	return a
}

func (a *archiveFixture) start(t *testing.T) {
	t.Helper()
	engine := wa.NewWith(wa.Deps{
		Store: wa.NewStore(a.pool), Devices: a.devices, Opener: downOpener{}, Sink: a.sink,
	})
	t.Cleanup(func() { engine.Stop(context.Background()) })
	a.engine = engine
	a.svc = New(a.pool, a.media, 20, engine, a.clean)
}

// restart drops everything in memory and loads the stored sessions as the server does.
func (a *archiveFixture) restart(t *testing.T) {
	t.Helper()
	a.engine.Stop(context.Background())
	a.start(t)
	if err := a.engine.Start(t.Context(), t.Context()); err != nil {
		t.Fatal(err)
	}
}

// loadRefused loads the session. Its first connection fails, and the next attempt is a minute away.
func (a *archiveFixture) loadRefused(t *testing.T) {
	t.Helper()
	row, err := wa.NewStore(a.pool).Get(t.Context(), a.id)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.engine.Load(t.Context(), row); !errors.Is(err, errDown) {
		t.Fatalf("load %v", err)
	}
	if status, ok := a.engine.Status(a.id); !ok || status != "connecting" {
		t.Fatalf("status %s loaded %v", status, ok)
	}
}

func (a *archiveFixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := a.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (a *archiveFixture) row(t *testing.T) (archived, enabled bool, status string, device *string) {
	t.Helper()
	err := a.pool.QueryRow(t.Context(), `SELECT archived, enabled, COALESCE(status, ''), device_jid FROM wa_sessions WHERE id = $1`, a.id).
		Scan(&archived, &enabled, &status, &device)
	if err != nil {
		t.Fatal(err)
	}
	return archived, enabled, status, device
}

func (a *archiveFixture) count(t *testing.T, table string) int {
	t.Helper()
	var n int
	if err := a.pool.QueryRow(t.Context(), `SELECT count(*) FROM `+table+` WHERE session_id = $1`, a.id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (a *archiveFixture) wantArchived(t *testing.T) {
	t.Helper()
	archived, enabled, status, device := a.row(t)
	if !archived || enabled || status != "close" || device != nil {
		t.Fatalf("archived %v enabled %v status %s device linked %v", archived, enabled, status, device != nil)
	}
}

func (a *archiveFixture) wantCleared(t *testing.T) {
	t.Helper()
	if n := a.count(t, "wa_messages"); n != 0 {
		t.Fatalf("%d messages left", n)
	}
	if _, err := os.Stat(a.file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("media file left: %v", err)
	}
}

var errDown = errors.New("whatsapp is down")

// downOpener leaves a loaded session without a client.
type downOpener struct{}

func (downOpener) Open(context.Context, string, string, func() (string, bool), func(error) bool) (wa.Client, string, error) {
	return nil, "", errDown
}

// clearSink is the part of the message sink that a logout uses.
type clearSink struct {
	wa.MessageSink
	*Cleaner
	clear func() error // replaces the cleanup
}

func (s *clearSink) ClearSessionMessages(ctx context.Context, id string) error {
	if s.clear != nil {
		return s.clear()
	}
	return s.Cleaner.ClearSessionMessages(ctx, id)
}

type archiveDevices struct {
	mu      sync.Mutex
	deleted []string
}

func (d *archiveDevices) IDs(context.Context) ([]string, error) { return nil, nil }

func (d *archiveDevices) Delete(_ context.Context, id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.deleted = append(d.deleted, id)
	return nil
}

func (d *archiveDevices) list() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.deleted)
}
