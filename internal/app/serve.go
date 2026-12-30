package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/benalexb/zappaz-go/internal/ai"
	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/httpapi"
	"github.com/benalexb/zappaz-go/internal/jobs"
	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/benalexb/zappaz-go/internal/realtime"
	"github.com/benalexb/zappaz-go/internal/sessions"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/benalexb/zappaz-go/internal/waapi"
	"github.com/benalexb/zappaz-go/internal/webhooks"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Run loads configuration, then serves until SIGINT or SIGTERM. A second signal exits 1.
func Run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	slog.SetDefault(logging.New(cfg))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sig := make(chan os.Signal, 2)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sig)
	go func() {
		<-sig
		cancel()
		<-sig
		os.Exit(1)
	}()
	return Serve(ctx, cfg)
}

// Serve migrates, bootstraps the administrator and serves until ctx ends, then shuts down
// in the §8.12 order: HTTP, realtime sockets (1001), jobs, WhatsApp, the webhook drain.
func Serve(ctx context.Context, cfg *config.Config) error { return serve(ctx, cfg, wa.Open, listen) }

func listen(port int) (net.Listener, error) {
	// The listener outlives the context of serve: a signal during startup still goes through the ordered shutdown.
	var lc net.ListenConfig
	return lc.Listen(context.Background(), "tcp", fmt.Sprintf(":%d", port))
}

// serve takes the engine's constructor and the listen call, so that tests can replace the WhatsApp client and choose
// when listening fails.
func serve(ctx context.Context, cfg *config.Config, open func(*sql.DB, wa.Store, wa.MessageSink) *wa.Engine, listen func(port int) (net.Listener, error)) error {
	openCtx, openCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	pool, sqlDB, err := db.Open(openCtx, cfg.DatabaseURL)
	openCancel()
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer pool.Close()
	defer func() { _ = sqlDB.Close() }()

	migrateCtx, migrateCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	err = db.Migrate(migrateCtx, sqlDB, logging.WhatsmeowLogger(""))
	migrateCancel()
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	bootCtx, bootCancel := context.WithTimeout(context.Background(), time.Minute)
	err = auth.Bootstrap(bootCtx, pool, cfg)
	bootCancel()
	if err != nil {
		return err
	}

	// After everything else, also when a step below fails: a slow storage must not delay the server that waits for the
	// sessions.
	defer media.StopStoring(storingGrace)
	// Released after the engine has stopped, also when a step below fails.
	lock := db.NewInstanceLock(pool)
	defer lock.Release()
	clean := sessions.NewCleaner(pool, cfg.MediaStorage)
	store := chat.New(pool)
	engine := open(sqlDB, wa.NewStore(pool), engineSink{chat: store, clear: clean})
	defer stopEngine(engine)
	disp := newWebhookDispatcher(pool, engine, cfg.MediaRequestBodyBytes)
	defer stopWebhooks(disp)
	engine.SetForwarder(disp)
	engine.WatchSessions(func(ctx context.Context, id string) {
		if err := disp.Reload(ctx, id); err != nil {
			slog.Error("reload session webhooks", "sessionId", id, "error", err.Error())
		}
	}, disp.Unload)
	hooks := &webhooks.Service{
		Pool: pool,
		OnChange: func(ctx context.Context, sessionID string) error {
			return disp.Reload(ctx, sessionID)
		},
		OnGlobal: disp.ReloadGlobal,
		OnInvalidate: func(ctx context.Context, sessionID, ownerID string) {
			events.PublishApp(ctx, events.AppInvalidation{
				Resource: events.ResourceWebhooks, SessionID: sessionID, OwnerID: ownerID,
			})
		},
	}
	startCtx, startCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	err = disp.ReloadGlobal(startCtx)
	if err != nil {
		startCancel()
		return fmt.Errorf("reload global webhooks: %w", err)
	}
	// The receipt worker starts before stored sessions load, matching the TypeScript order.
	minute := jobs.New()
	minute.Add(jobs.ConversationMediaCleanup(pool, cfg.MediaStorage))
	minute.Start(context.Background())
	defer stopScheduler(minute)
	loader, err := startEngine(startCtx, ctx, lock, engine, disp.ReloadGlobal)
	startCancel()
	if err != nil {
		return err
	}
	// Before the webhook drain. The server that waits for the sessions gets them at once, and what arrived until the end
	// is still delivered.
	stopWhatsApp := func() {
		loader.stop()
		stopEngine(engine)
		lock.Release()
	}
	defer stopWhatsApp()
	svc := sessions.New(pool, cfg.MediaStorage, cfg.SessionQuotaPerUser, engine, clean)
	svc.StopWith(ctx)
	svc.WaitFor(loader.started)
	mediaSvc := &media.Service{
		Pool:     pool,
		Store:    media.Active(cfg.MediaStorage),
		MaxBytes: cfg.MediaMaxFileSizeBytes,
		Download: downloadMedia(engine),
	}
	messages := waapi.Handler{
		Sender:        engine,
		Signatures:    store.SessionSignature,
		Limits:        waapi.MediaLimits{MaxBase64Chars: cfg.MediaMaxBase64Chars, MaxFileBytes: cfg.MediaMaxFileSizeBytes, MaxMB: cfg.MediaMaxFileSizeMB},
		PrepareUpload: engine.Uploader,
		Store:         store,
	}
	actions := NewActionAdapter(engine)
	aiSvc, err := ai.New(pool, cfg.ClientSecret, ai.NewClient(), mediaSvc.Speech)
	if err != nil {
		return err
	}
	aiSvc.StopWith(ctx)
	uploads := media.NewUploads(cfg.MediaMaxFileSizeBytes)
	api := httpapi.New(cfg, pool,
		httpapi.WithSessions(svc),
		httpapi.WithChat(store),
		httpapi.WithMedia(mediaSvc),
		httpapi.WithSender(engineSender{engine: engine}),
		httpapi.WithMessages(messages),
		httpapi.WithRealtime(runtimeAdapter{engine: engine}),
		httpapi.WithConnected(engine.IsConnected),
		httpapi.WithPictures(pictureAdapter{engine: engine}),
		httpapi.WithGroups(engine),
		httpapi.WithOlderMessages(engine),
		httpapi.WithWebhooks(hooks, disp),
		httpapi.WithActions(actions),
		httpapi.WithAI(aiSvc),
		httpapi.WithMCP(&mcpBackend{sessions: svc, hooks: hooks, retry: disp, engine: engine, actions: actions, messages: messages, chats: store, older: engine, files: mediaSvc, ai: aiSvc, uploads: uploads, appURL: cfg.AppURL, secret: cfg.ClientSecret}),
		httpapi.WithUploads(uploads),
	)
	defer api.Close()
	srv := &http.Server{
		Handler:           api,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	ln, err := listen(cfg.Port)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	// The socket accepts connections from here on, so log before the goroutine.
	slog.Info("HTTP server listening", "addr", ln.Addr().String())
	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	hourly := jobs.New()
	for _, job := range serverJobs(cfg, pool, mediaSvc.Store, uploads, engine, lock.Held) {
		hourly.Add(job)
	}
	hourly.Start(context.Background())
	defer stopScheduler(hourly)
	slog.Info("Running scheduled tasks")

	select {
	case err := <-errCh:
		return err
	case err := <-loader.failed:
		return err
	case <-lock.Lost():
		return errors.New("lost the database connection, and another server has taken the WhatsApp sessions")
	case <-ctx.Done():
	}
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	slog.Info("HTTP server stopped")
	// Shutdown does not track hijacked connections, so the sockets are closed here.
	api.Close()
	slog.Info("Realtime sockets closed")
	// Jobs stop after the listener and before WhatsApp (§8.12).
	stopScheduler(hourly)
	stopScheduler(minute)
	slog.Info("Scheduled tasks stopped")
	stopWhatsApp()
	slog.Info("WhatsApp sessions disconnected")
	stopWebhooks(disp)
	slog.Info("Webhook deliveries drained")
	return nil
}

// storingGrace is how long the files that are being stored may still take when the server stops, and then how long
// canceling them may take.
const storingGrace = 5 * time.Second

// engineLoader starts the engine, now or once the server that runs the sessions has stopped.
type engineLoader struct {
	started chan struct{} // closed when the sessions are loaded
	failed  chan error
	cancel  context.CancelFunc
	waiting sync.WaitGroup
}

// startEngine loads the sessions, which then connect in the background, so that WhatsApp cannot delay the listener.
// During a deployment, the old server can still run them. Then it returns at once and loads them after that server has
// stopped: some platforms stop the old server only when the new one is healthy. The global webhooks are then loaded
// again with reload, because the old server could change them until it stopped.
func startEngine(ctx, serving context.Context, lock *db.InstanceLock, engine *wa.Engine, reload func(context.Context) error) (*engineLoader, error) {
	waitCtx, cancel := context.WithCancel(serving)
	l := &engineLoader{started: make(chan struct{}), failed: make(chan error, 1), cancel: cancel}
	load := func(ctx context.Context) error {
		if err := engine.Start(ctx, serving); err != nil {
			return fmt.Errorf("start whatsapp: %w", err)
		}
		close(l.started)
		return nil
	}
	free, err := lock.TryAcquire(ctx)
	if err == nil && free {
		err = load(ctx)
	}
	if err != nil {
		cancel()
		return nil, err
	}
	if free {
		return l, nil
	}
	l.waiting.Go(func() {
		if lock.Acquire(waitCtx) != nil {
			return // the server stops
		}
		slog.Info("The other server has stopped; loading the WhatsApp sessions")
		loadCtx, loadCancel := context.WithTimeout(waitCtx, 2*time.Minute)
		defer loadCancel()
		err := reload(loadCtx)
		if err != nil {
			err = fmt.Errorf("reload global webhooks: %w", err)
		} else {
			err = load(loadCtx)
		}
		if err != nil && waitCtx.Err() == nil {
			l.failed <- err
		}
	})
	return l, nil
}

// stop ends the wait. The engine must not start while it stops, so call this before stopEngine.
func (l *engineLoader) stop() {
	l.cancel()
	l.waiting.Wait()
}

// serverJobs are the periodical jobs of the server. active says whether this server is the one that runs the sessions.
func serverJobs(cfg *config.Config, pool *pgxpool.Pool, store media.Storage, uploads *media.Uploads, engine *wa.Engine, active func() bool) []jobs.Job {
	list := []jobs.Job{jobs.RemoveMessages(pool, cfg.MessageRetentionDays, store)}
	if cfg.WebhookLogRetentionDays != nil {
		list = append(list, jobs.RemoveWebhookLogs(pool, *cfg.WebhookLogRetentionDays))
	}
	return append(list, jobs.UpdateProfilePicture(pool, engine), jobs.RemoveOAuth(pool), jobs.DeleteExpiredAuthSessions(pool),
		jobs.RepairSessionStatus(active, engine.RepairStatus), jobs.RemoveUploads(uploads))
}

func stopScheduler(s *jobs.Scheduler) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	s.Stop(ctx)
}

func stopEngine(e *wa.Engine) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	e.Stop(ctx)
}

// runtimeAdapter maps the WhatsApp engine onto the socket hub.
type runtimeAdapter struct{ engine *wa.Engine }

func (a runtimeAdapter) Connected(sessionID string) bool { return a.engine.IsConnected(sessionID) }

func (a runtimeAdapter) Sync(sessionID string) realtime.SyncView {
	state := a.engine.SyncState(sessionID)
	return realtime.SyncView{Status: state.Status, Progress: state.Progress}
}

func (a runtimeAdapter) SubscribePresence(ctx context.Context, sessionID, conversationID string) (bool, error) {
	return a.engine.SubscribeConversationPresence(ctx, sessionID, conversationID)
}

func (a runtimeAdapter) AckSyncError(_ context.Context, sessionID, errorID string) error {
	a.engine.AcknowledgeHistorySyncError(sessionID, errorID)
	return nil
}

func downloadMedia(engine *wa.Engine) media.DownloadFunc {
	return func(ctx context.Context, sessionID string, env *normalize.Envelope, maxBytes int64) (media.Payload, error) {
		got, err := engine.Download(ctx, sessionID, env, maxBytes)
		if err != nil {
			return media.Payload{}, err
		}
		if got == nil {
			return media.Payload{}, errors.New("download returned no file")
		}
		return media.Payload{Path: got.Path, Size: got.Size, MIME: got.MIME, Remove: got.Remove}, nil
	}
}

type pictureAdapter struct{ engine *wa.Engine }

func (a pictureAdapter) Connected(sessionID string) bool { return a.engine.IsConnected(sessionID) }

func (a pictureAdapter) Picture(ctx context.Context, sessionID, jid string) (*string, error) {
	return a.engine.ContactPicture(ctx, sessionID, jid)
}
