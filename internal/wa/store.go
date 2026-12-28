package wa

import (
	"context"
	"errors"
	"fmt"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type dbStore struct{ pool *pgxpool.Pool }

// sendRecorder is optional. The production store implements it so a send is counted.
var _ sendRecorder = (*dbStore)(nil)

// NewStore reads and updates wa_sessions through the pool.
func NewStore(pool *pgxpool.Pool) Store { return &dbStore{pool: pool} }

func (s *dbStore) q() *dbq.Queries { return dbq.New(s.pool) }

func (s *dbStore) Persist(ctx context.Context, id string, state Persisted) error {
	return s.q().PersistWASession(ctx, dbq.PersistWASessionParams{
		Status: state.Status, Jid: state.JID, DeviceJid: state.DeviceJID,
		ProfilePictureUrl: state.Picture, ConnectedAt: state.Connected,
		DisconnectedAt: state.Disconnected, Now: clock.Now(), ID: id,
	})
}

func (s *dbStore) UpdatePicture(ctx context.Context, id string, url *string) (bool, error) {
	n, err := s.q().UpdateWASessionPicture(ctx, dbq.UpdateWASessionPictureParams{
		ProfilePictureUrl: url, Now: clock.Now(), ID: id,
	})
	if err != nil {
		return false, fmt.Errorf("update profile picture: %w", err)
	}
	return n > 0, nil
}

func (s *dbStore) DeviceJIDs(ctx context.Context) (map[string]struct{}, error) {
	rows, err := s.q().ListDeviceJIDs(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]struct{}, len(rows))
	for _, id := range rows {
		if id != nil && *id != "" {
			out[*id] = struct{}{}
		}
	}
	return out, nil
}

func (s *dbStore) Active(ctx context.Context) ([]Row, error) {
	rows, err := s.q().ListUnarchivedSessions(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Row, 0, len(rows))
	for _, row := range rows {
		out = append(out, runtimeRow(row.ID, row.UserID, row.Enabled, row.DisplayName, row.Jid, row.DeviceJid, row.Status, row.SyncFullHistory, row.MarkOnlineOnConnect, row.IgnoreGroups, row.ClientConnectionName, row.RejectCalls, row.MessageOnCall, row.SignatureEnabled, row.SignatureName))
	}
	return out, nil
}

func (s *dbStore) MarkConnecting(ctx context.Context) error {
	if err := s.q().MarkSessionsConnecting(ctx, clock.Now()); err != nil {
		return fmt.Errorf("mark sessions as connecting: %w", err)
	}
	return nil
}

func (s *dbStore) Get(ctx context.Context, id string) (Row, error) {
	row, err := s.q().GetRuntimeSession(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Row{}, ErrNotFound
	}
	if err != nil {
		return Row{}, err
	}
	return runtimeRow(row.ID, row.UserID, row.Enabled, row.DisplayName, row.Jid, row.DeviceJid, row.Status, row.SyncFullHistory, row.MarkOnlineOnConnect, row.IgnoreGroups, row.ClientConnectionName, row.RejectCalls, row.MessageOnCall, row.SignatureEnabled, row.SignatureName), nil
}

func (s *dbStore) Conversation(ctx context.Context, sessionID, conversationID string) (string, bool, bool, error) {
	row, err := s.q().GetConversationMeta(ctx, dbq.GetConversationMetaParams{SessionID: sessionID, ID: conversationID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, false, nil
	}
	if err != nil {
		return "", false, false, err
	}
	return row.Jid, row.IsGroup, true, nil
}

func (s *dbStore) RecordSend(ctx context.Context, sessionID, recipient, kind string) error {
	err := s.q().InsertSendHistory(ctx, dbq.InsertSendHistoryParams{
		ID: uuid.NewString(), SessionID: sessionID, RecipientJid: recipient, Type: &kind,
	})
	if err != nil {
		return fmt.Errorf("insert send history: %w", err)
	}
	return nil
}

func (s *dbStore) PrivateConversation(ctx context.Context, sessionID, jid string) (string, bool, error) {
	normalized := jidutil.NormalizedUser(jid)
	phone, lid, err := jidutil.ContactIdentifiers(normalized)
	if err != nil {
		return "", false, err
	}
	id, err := s.q().FindPrivateConversation(ctx, dbq.FindPrivateConversationParams{
		SessionID: sessionID, Jid: normalized, Phone: phone, Lid: lid,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return id, true, nil
}

func (s *dbStore) AddHistoryBatch(ctx context.Context, sessionID, deviceJID, messageID string, notification []byte, onDemand bool) error {
	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("create history batch id: %w", err)
	}
	err = s.q().InsertHistoryBatch(ctx, dbq.InsertHistoryBatchParams{
		ID: id.String(), SessionID: sessionID, DeviceJid: deviceJID, MessageID: messageID,
		Notification: notification, OnDemand: onDemand, Now: clock.Now(),
	})
	if err != nil {
		return fmt.Errorf("insert history batch: %w", err)
	}
	return nil
}

func (s *dbStore) NextHistoryBatch(ctx context.Context, sessionID, deviceJID string, onDemand bool) (*HistoryBatch, error) {
	row, err := s.q().NextHistoryBatch(ctx, dbq.NextHistoryBatchParams{SessionID: sessionID, DeviceJid: deviceJID, OnDemand: onDemand})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load history batch: %w", err)
	}
	return &HistoryBatch{ID: row.ID, Notification: row.Notification}, nil
}

func (s *dbStore) StartHistoryBatch(ctx context.Context, id string) (int, error) {
	attempts, err := s.q().StartHistoryBatch(ctx, dbq.StartHistoryBatchParams{Now: clock.Now(), ID: id})
	if err != nil {
		return 0, fmt.Errorf("start history batch: %w", err)
	}
	return int(attempts), nil
}

func (s *dbStore) FinishHistoryBatch(ctx context.Context, id string) error {
	if err := s.q().FinishHistoryBatch(ctx, dbq.FinishHistoryBatchParams{Now: clock.Now(), ID: id}); err != nil {
		return fmt.Errorf("finish history batch: %w", err)
	}
	return nil
}

func runtimeRow(id string, userID *string, enabled bool, display, jid, device, status *string, sync, online, ignore bool, name *string, reject bool, onCall *string, sign bool, signName string) Row {
	cfg := Config{
		SyncFullHistory: sync, MarkOnlineOnConnect: online, IgnoreGroups: ignore,
		ClientConnectionName: deref(name), RejectCalls: reject, MessageOnCall: deref(onCall),
		SignatureEnabled: sign, SignatureName: signName,
	}
	if cfg.ClientConnectionName == "" {
		cfg.ClientConnectionName = "ZappaZ"
	}
	return Row{
		ID: id, UserID: deref(userID), DisplayName: deref(display), Enabled: enabled,
		JID: deref(jid), DeviceJID: deref(device), Status: deref(status), Config: cfg,
	}
}
