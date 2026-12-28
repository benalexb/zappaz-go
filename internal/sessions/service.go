package sessions

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const qrWait = 30 * time.Second

// Service is session CRUD. Publish runs after the database commit.
type Service struct {
	pool         *pgxpool.Pool
	quotaPerUser int64
	engine       Engine
	clean        *Cleaner
	locks        sessionLocks
	serving      context.Context // see StopWith
	started      <-chan struct{} // see WaitFor
	startWait    time.Duration
	storeWait    time.Duration
	graceWait    time.Duration
}

// New builds the service. quotaPerUser is the most sessions one user can have. clean may be nil; a private cleaner is used then.
func New(pool *pgxpool.Pool, store config.MediaStorage, quotaPerUser int64, engine Engine, clean *Cleaner) *Service {
	if clean == nil {
		clean = NewCleaner(pool, store)
	}
	return &Service{
		pool: pool, quotaPerUser: quotaPerUser, engine: engine, clean: clean,
		serving: context.Background(), startWait: startWait, storeWait: storeWait, graceWait: graceWait,
	}
}

// StopWith ends the work that goes on after its request soon after serving has ended, so that it cannot hold up the
// shutdown.
// Call it before the first request.
func (s *Service) StopWith(serving context.Context) { s.serving = serving }

// WaitFor holds every change of a session until started is closed, because the engine has not loaded the sessions
// before that. Without it, nothing waits. Call it before the first request.
func (s *Service) WaitFor(started <-chan struct{}) { s.started = started }

// awaitStart comes before the first read of the row: until the start, another server can still change it.
func (s *Service) awaitStart(ctx context.Context) error {
	if s.started == nil {
		return nil
	}
	select {
	case <-s.started:
		return nil
	default:
	}
	ctx, cancel := context.WithTimeout(ctx, s.startWait)
	defer cancel()
	select {
	case <-s.started:
		return nil
	case <-s.serving.Done():
	case <-ctx.Done():
	}
	return apperr.New(http.StatusServiceUnavailable, apperr.CodeServerStarting, "The server is still starting. Try again in a moment.")
}

func (s *Service) q() *dbq.Queries { return dbq.New(s.pool) }

// Owner is the session's user id.
// found is false when the row is missing, so an access check can answer 401 without hiding a database failure.
func (s *Service) Owner(ctx context.Context, id string) (userID string, found bool, err error) {
	row, err := s.q().GetWASession(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("load session owner: %w", err)
	}
	if row.UserID != nil {
		userID = *row.UserID
	}
	return userID, true, nil
}

// List returns one page. page and pageSize are echoed as the caller sent them.
func (s *Service) List(ctx context.Context, caller Caller, query listQuery) (any, error) {
	if caller.UserID == "" {
		return nil, apperr.Unauthorized("Invalid user")
	}
	filter := dbq.CountFilteredSessionsParams{
		Archived: query.Archived, FilterUser: caller.Role != "ADMIN", UserID: &caller.UserID,
		FilterID: caller.ScopeSession != "", ID: caller.ScopeSession,
	}
	var total int64
	var rows []dbq.ListFilteredSessionsRow
	err := db.InTx(ctx, s.pool, func(q *dbq.Queries, _ pgx.Tx) error {
		var err error
		total, err = q.CountFilteredSessions(ctx, filter)
		if err != nil {
			return err
		}
		rows, err = q.ListFilteredSessions(ctx, dbq.ListFilteredSessionsParams{
			Archived: filter.Archived, FilterUser: filter.FilterUser, UserID: filter.UserID,
			FilterID: filter.FilterID, ID: filter.ID, RowOffset: query.Offset, RowLimit: query.Limit,
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	data := make([]sessionDTO, 0, len(rows))
	for _, row := range rows {
		data = append(data, dtoFromList(row))
	}
	return map[string]any{
		"status": "success", "data": data, "page": query.Page, "pageSize": query.PageSize, "total": total,
	}, nil
}

// Get returns one session plus the QR, when the runtime is still connecting.
func (s *Service) Get(ctx context.Context, id string) (detailDTO, error) {
	row, err := s.q().GetPublicSession(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return detailDTO{}, apperr.New(http.StatusNotFound, apperr.CodeSessionNotFound, "Session not found")
	}
	if err != nil {
		return detailDTO{}, err
	}
	return detailDTO{sessionDTO: dtoFromPublic(row), QR: s.qr(id)}, nil
}

// Create inserts a session, loads it when enabled, and waits up to 30s for a QR.
func (s *Service) Create(ctx context.Context, caller Caller, body map[string]any) (detailDTO, error) {
	if caller.UserID == "" {
		return detailDTO{}, apperr.Unauthorized("Invalid user")
	}
	if caller.ScopeSession != "" {
		return detailDTO{}, apperr.Forbidden("Scoped API keys cannot create sessions")
	}
	in, err := parseCreate(body)
	if err != nil {
		return detailDTO{}, err
	}
	if caller.Role != "ADMIN" && !in.Enabled {
		return detailDTO{}, apperr.Forbidden("Only administrators can disable sessions")
	}
	if err := s.awaitStart(ctx); err != nil {
		return detailDTO{}, err
	}
	id := uuid.NewString()
	var stored dbq.GetPublicSessionRow
	err = db.InTx(ctx, s.pool, func(q *dbq.Queries, tx pgx.Tx) error {
		if err := db.LockXact(ctx, tx, db.SessionQuotaLockKey(caller.UserID)); err != nil {
			return err
		}
		// Removing a user blocks the account under this lock and then removes the sessions it
		// finds. A request that was authenticated before the block must not add one after it.
		user, err := q.GetUserByID(ctx, caller.UserID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && user.Banned) {
			return apperr.Unauthorized("Access denied")
		}
		if err != nil {
			return err
		}
		count, err := q.CountUserSessions(ctx, &caller.UserID)
		if err != nil {
			return err
		}
		if count >= s.quotaPerUser {
			return apperr.New(http.StatusTooManyRequests, apperr.CodeSessionLimitReached,
				fmt.Sprintf("Maximum %d sessions per user", s.quotaPerUser))
		}
		name := in.DisplayName
		if !in.HasDisplayName {
			name = fmt.Sprintf("session_%d", count+1)
		}
		now := clock.Now()
		userID := caller.UserID
		if err := q.InsertWASession(ctx, dbq.InsertWASessionParams{
			ID: id, UserID: &userID, Enabled: in.Enabled, DisplayName: &name, Now: now,
		}); err != nil {
			return err
		}
		if err := q.InsertWAConfig(ctx, configParams(id, in.Config, now)); err != nil {
			return err
		}
		stored, err = q.GetPublicSession(ctx, id)
		return err
	})
	switch {
	case errors.Is(err, db.ErrCommit):
		row, settleErr := s.settleCommit(ctx, id, s.newRow(caller.UserID))
		if settleErr != nil || row.UserID == "" {
			s.publish(ctx, id, caller.UserID, false)
			return detailDTO{}, errors.Join(err, settleErr)
		}
		// The session is stored and runs. After an error, the caller would create a second one.
	case err != nil:
		return detailDTO{}, err
	case in.Enabled:
		if err := s.load(ctx, runtimeRow(stored)); err != nil {
			return detailDTO{}, err
		}
	}
	s.publish(ctx, id, caller.UserID, false)
	out := detailDTO{sessionDTO: dtoFromPublic(stored)}
	if in.Enabled && s.engine != nil {
		_ = s.engine.WaitForQR(ctx, id, qrWait)
		if status, ok := s.engine.Status(id); ok {
			out.Status = &status
		}
		out.QR = s.engine.QRCodeBase64(id)
	}
	return out, nil
}

// Update changes the row, then loads, reconfigures or disables the runtime. Once the row is stored, the runtime follows
// it even when the request ends.
func (s *Service) Update(ctx context.Context, caller Caller, id string, body map[string]any) (detailDTO, error) {
	if caller.UserID == "" {
		return detailDTO{}, apperr.Unauthorized("Invalid user")
	}
	in, err := parseUpdate(body)
	if err != nil {
		return detailDTO{}, err
	}
	if caller.Role != "ADMIN" && in.HasEnabled {
		return detailDTO{}, apperr.Forbidden("Only administrators can enable or disable sessions")
	}
	if err := s.awaitStart(ctx); err != nil {
		return detailDTO{}, err
	}
	row, loaded, err := s.change(ctx, id, in)
	if errors.Is(err, db.ErrCommit) {
		_, settleErr := s.settleCommit(ctx, id, s.storedRow)
		s.publish(ctx, id, row.UserID, false) // not earlier: another tab would read the old row and hear nothing more
		return detailDTO{}, errors.Join(err, settleErr)
	}
	if err != nil {
		return detailDTO{}, err
	}
	started := s.engine != nil && !loaded && row.Enabled
	if started {
		if err := s.load(ctx, row); err != nil {
			return detailDTO{}, err
		}
		_ = s.engine.WaitForQR(ctx, id, qrWait)
	}
	stored, err := s.q().GetPublicSession(ctx, id)
	if err != nil {
		return detailDTO{}, err
	}
	out := detailDTO{sessionDTO: dtoFromPublic(stored), QR: s.qr(id)}
	if loaded && !row.Enabled {
		closed := "close"
		out.Status = &closed
	}
	if started {
		if status, ok := s.engine.Status(id); ok {
			out.Status = &status
		}
	}
	return out, nil
}

// change stores in and applies it to a running runtime, before another update of the session can. An error with
// db.ErrCommit leaves open whether row is stored.
func (s *Service) change(ctx context.Context, id string, in updateInput) (row wa.Row, loaded bool, err error) {
	unlock, err := s.locks.lock(ctx, id)
	if err != nil {
		return wa.Row{}, false, err
	}
	defer unlock()
	current, err := s.q().GetPublicSession(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return wa.Row{}, false, apperr.New(http.StatusBadRequest, apperr.CodeSessionNotFound, "Session not found")
	}
	if err != nil {
		return wa.Row{}, false, err
	}
	merged := mergeConfig(current, in)
	if blankSignature(merged.SignatureEnabled, merged.SignatureName) {
		return wa.Row{}, false, apperr.New(http.StatusBadRequest, apperr.CodeSignatureNameRequired, "Enter a name to turn on the signature")
	}
	now := clock.Now()
	var stored dbq.GetRuntimeSessionRow
	err = db.InTx(ctx, s.pool, func(q *dbq.Queries, _ pgx.Tx) error {
		if err := q.UpdateWASessionFields(ctx, dbq.UpdateWASessionFieldsParams{
			SetEnabled: in.HasEnabled, Enabled: in.Enabled,
			SetDisplayName: in.HasDisplayName, DisplayName: strPtr(in.DisplayName, in.HasDisplayName),
			Now: now, ID: id,
		}); err != nil {
			return err
		}
		if current.HasConfig {
			p := merged.params(id, now)
			if err := q.UpdateWAConfig(ctx, dbq.UpdateWAConfigParams{
				SyncFullHistory: p.SyncFullHistory, MarkOnlineOnConnect: p.MarkOnlineOnConnect,
				IgnoreGroups: p.IgnoreGroups, ClientConnectionName: p.ClientConnectionName,
				RejectCalls: p.RejectCalls, MessageOnCall: p.MessageOnCall,
				SignatureEnabled: p.SignatureEnabled, SignatureName: p.SignatureName,
				Now: p.Now, SessionID: p.SessionID,
			}); err != nil {
				return err
			}
		} else if err := q.InsertWAConfig(ctx, merged.params(id, now)); err != nil {
			return err
		}
		stored, err = q.GetRuntimeSession(ctx, id)
		return err
	})
	row = runtimeFromGet(stored)
	if err != nil {
		return row, false, err
	}
	s.publish(ctx, id, row.UserID, false)
	loaded, err = s.apply(ctx, row)
	return row, loaded, err
}

// Connect starts the socket and waits up to 30s for a QR.
func (s *Service) Connect(ctx context.Context, id string) (any, error) {
	if s.engine == nil {
		return nil, apperr.New(http.StatusBadRequest, apperr.CodeSessionNotFound, "Session not found")
	}
	if err := s.awaitStart(ctx); err != nil {
		return nil, err
	}
	err := s.engine.Connect(ctx, id)
	// An update meanwhile can have missed the runtime that the connect added, or the connect can have given it the
	// settings from before the update.
	s.settleAndLog(ctx, id)
	if err != nil {
		return nil, err
	}
	return map[string]*string{"qrCodeBase64": s.engine.WaitForQR(ctx, id, qrWait)}, nil
}

// Logout unlinks the device.
func (s *Service) Logout(ctx context.Context, id string) error {
	if s.engine == nil {
		return apperr.New(http.StatusBadRequest, apperr.CodeSessionNotFound, "Session not found")
	}
	if err := s.awaitStart(ctx); err != nil {
		return err
	}
	return s.engine.Logout(ctx, id)
}

// Archive logs the session out, deletes its messages and media, and marks the row archived.
// When the engine could not clear everything, the row stays unarchived and the call can be repeated.
func (s *Service) Archive(ctx context.Context, id string) error {
	if err := s.awaitStart(ctx); err != nil {
		return err
	}
	row, err := s.q().GetPublicSession(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.New(http.StatusBadRequest, apperr.CodeSessionNotFound, "Session not found")
	}
	if err != nil {
		return err
	}
	mark := func(ctx context.Context) error {
		return s.q().UpdateWASessionFields(ctx, dbq.UpdateWASessionFieldsParams{
			SetEnabled: true, Enabled: false, SetArchived: true, Archived: true, Now: clock.Now(), ID: id,
		})
	}
	if s.engine != nil {
		err = s.engine.Archive(ctx, id, mark)
		// An enable can have come after the mark and before the runtime went, or the mark can have failed after it was
		// stored.
		s.settleAndLog(ctx, id)
	} else {
		err = mark(ctx)
	}
	if err != nil {
		return err
	}
	owner := ""
	if row.UserID != nil {
		owner = *row.UserID
	}
	s.publish(ctx, id, owner, false)
	return nil
}

// Unarchive clears the archived flag and leaves the session disabled.
func (s *Service) Unarchive(ctx context.Context, id string) error {
	row, err := s.q().GetPublicSession(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.New(http.StatusBadRequest, apperr.CodeSessionNotFound, "Session not found")
	}
	if err != nil {
		return err
	}
	if err := s.q().UpdateWASessionFields(ctx, dbq.UpdateWASessionFieldsParams{
		SetArchived: true, Archived: false, Now: clock.Now(), ID: id,
	}); err != nil {
		return err
	}
	owner := ""
	if row.UserID != nil {
		owner = *row.UserID
	}
	s.publish(ctx, id, owner, false)
	return nil
}

// Remove disables the session, unloads the socket, deletes the data and tells other tabs the session is gone.
func (s *Service) Remove(ctx context.Context, id string) error {
	if err := s.awaitStart(ctx); err != nil {
		return err
	}
	row, err := s.q().GetPublicSession(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.New(http.StatusBadRequest, apperr.CodeSessionNotFound, "Session not found")
	}
	if err != nil {
		return err
	}
	if err := s.remove(ctx, id); err != nil {
		// The row can be disabled already, or an enable can have come after the unload.
		if _, settleErr := s.settleCommit(ctx, id, s.storedRow); settleErr != nil {
			slog.Error("match the session runtime with the stored row", "sessionId", id, "err", settleErr)
		}
		return err
	}
	s.publish(ctx, id, deref(row.UserID), true)
	slog.Info("Session removed: " + id)
	return nil
}

func (s *Service) remove(ctx context.Context, id string) error {
	// The row comes first, and even when the request has ended: a connect during the unload then finds a disabled
	// session, and a failure from here on leaves one that stays off until the delete is repeated.
	disableCtx, cancel := s.storeContext(ctx)
	err := s.q().UpdateWASessionFields(disableCtx, dbq.UpdateWASessionFieldsParams{
		SetEnabled: true, Enabled: false, SetStatus: true, Status: strPtr("close", true), Now: clock.Now(), ID: id,
	})
	cancel()
	if err != nil {
		return err
	}
	if s.engine != nil {
		if err := s.engine.Unload(ctx, id, wa.UnloadDelete); err != nil {
			return err
		}
	}
	if err := s.clean.DeleteSessionData(ctx, id); err != nil {
		return err
	}
	if s.engine != nil {
		// An enable since the first unload can have started the session again. From here on it finds no row.
		if err := s.engine.Unload(ctx, id, wa.UnloadDelete); err != nil {
			slog.Error("unload deleted session", "sessionId", id, "err", err)
		}
	}
	return nil
}

func (s *Service) publish(ctx context.Context, id, owner string, deleted bool) {
	events.PublishApp(ctx, events.AppInvalidation{
		Resource: events.ResourceSessions, SessionID: id, OwnerID: owner, Deleted: deleted,
	})
}

func (s *Service) qr(id string) *string {
	if s.engine == nil {
		return nil
	}
	return s.engine.QRCodeBase64(id)
}

type mergedConfig struct {
	configInput
}

func mergeConfig(row dbq.GetPublicSessionRow, in updateInput) mergedConfig {
	cfg := configInput{
		SyncFullHistory: row.SyncFullHistory, MarkOnlineOnConnect: row.MarkOnlineOnConnect,
		IgnoreGroups: row.IgnoreGroups, RejectCalls: row.RejectCalls,
		SignatureEnabled: row.SignatureEnabled, SignatureName: row.SignatureName,
		HasClientName: true,
	}
	if row.ClientConnectionName != nil {
		cfg.ClientConnectionName = *row.ClientConnectionName
	}
	if row.MessageOnCall != nil {
		cfg.HasMessageOnCall = true
		cfg.MessageOnCall = *row.MessageOnCall
	}
	if in.SyncFullHistory != nil {
		cfg.SyncFullHistory = *in.SyncFullHistory
	}
	if in.MarkOnline != nil {
		cfg.MarkOnlineOnConnect = *in.MarkOnline
	}
	if in.IgnoreGroups != nil {
		cfg.IgnoreGroups = *in.IgnoreGroups
	}
	if in.ClientName != nil {
		cfg.ClientConnectionName = *in.ClientName
		cfg.HasClientName = true
	}
	if in.RejectCalls != nil {
		cfg.RejectCalls = *in.RejectCalls
	}
	if in.HasMessageOnCall && in.MessageOnCall != nil {
		cfg.HasMessageOnCall = true
		cfg.MessageOnCall = *in.MessageOnCall
	}
	if in.SignatureEnabled != nil {
		cfg.SignatureEnabled = *in.SignatureEnabled
	}
	if in.SignatureName != nil {
		cfg.SignatureName = jsutil.Trim(*in.SignatureName)
	}
	return mergedConfig{cfg}
}

func (m mergedConfig) params(id string, now time.Time) dbq.InsertWAConfigParams {
	var onCall *string
	if m.HasMessageOnCall {
		onCall = &m.MessageOnCall
	}
	var client *string
	if m.HasClientName {
		client = &m.ClientConnectionName
	}
	return dbq.InsertWAConfigParams{
		SessionID: id, SyncFullHistory: m.SyncFullHistory, MarkOnlineOnConnect: m.MarkOnlineOnConnect,
		IgnoreGroups: m.IgnoreGroups, ClientConnectionName: client, RejectCalls: m.RejectCalls,
		MessageOnCall: onCall, SignatureEnabled: m.SignatureEnabled, SignatureName: m.SignatureName, Now: now,
	}
}

func configParams(id string, cfg configInput, now time.Time) dbq.InsertWAConfigParams {
	return mergedConfig{cfg}.params(id, now)
}

func runtimeRow(row dbq.GetPublicSessionRow) wa.Row {
	cfg := wa.Config{ClientConnectionName: "ZappaZ"}
	if row.HasConfig {
		cfg = wa.Config{
			SyncFullHistory: row.SyncFullHistory, MarkOnlineOnConnect: row.MarkOnlineOnConnect,
			IgnoreGroups: row.IgnoreGroups, ClientConnectionName: deref(row.ClientConnectionName),
			RejectCalls: row.RejectCalls, MessageOnCall: deref(row.MessageOnCall),
			SignatureEnabled: row.SignatureEnabled, SignatureName: row.SignatureName,
		}
		if cfg.ClientConnectionName == "" {
			cfg.ClientConnectionName = "ZappaZ"
		}
	}
	return wa.Row{
		ID: row.ID, UserID: deref(row.UserID), DisplayName: deref(row.DisplayName), Enabled: row.Enabled,
		JID: deref(row.Jid), Status: deref(row.Status), Config: cfg,
	}
}

func runtimeFromGet(row dbq.GetRuntimeSessionRow) wa.Row {
	cfg := wa.Config{
		SyncFullHistory: row.SyncFullHistory, MarkOnlineOnConnect: row.MarkOnlineOnConnect,
		IgnoreGroups: row.IgnoreGroups, ClientConnectionName: deref(row.ClientConnectionName),
		RejectCalls: row.RejectCalls, MessageOnCall: deref(row.MessageOnCall),
		SignatureEnabled: row.SignatureEnabled, SignatureName: row.SignatureName,
	}
	if cfg.ClientConnectionName == "" {
		cfg.ClientConnectionName = "ZappaZ"
	}
	return wa.Row{
		ID: row.ID, UserID: deref(row.UserID), DisplayName: deref(row.DisplayName), Enabled: row.Enabled,
		JID: deref(row.Jid), DeviceJID: deref(row.DeviceJid), Status: deref(row.Status), Config: cfg,
	}
}

func strPtr(s string, ok bool) *string {
	if !ok {
		return nil
	}
	return &s
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
