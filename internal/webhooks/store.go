package webhooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	userWebhookQuota    = 100
	sessionWebhookQuota = 20
	globalWebhookQuota  = 50
	stampLayout         = "2006-01-02T15:04:05.000Z"

	msgSessionMissing = "Session not found"
	msgWebhookMissing = "Webhook not found"
	msgGlobalMissing  = "Global webhook not found"
	msgLogMissing     = "Webhook log not found"
	msgWebhookQuota   = "Webhook quota exceeded (100 per user, 20 per session)"
	msgGlobalQuota    = "Maximum 50 global webhooks"
	msgDateRange      = "Start date must be before end date"
)

// Service persists session and global webhooks.
// Callbacks run after commit. A callback error is logged and does not fail the request.
type Service struct {
	Pool         *pgxpool.Pool
	OnChange     func(ctx context.Context, sessionID string) error
	OnGlobal     func(ctx context.Context) error
	OnInvalidate func(ctx context.Context, sessionID, ownerID string)
}

// CreateInput is a new session or global webhook.
type CreateInput struct {
	URL         string
	DisplayName *string
	Events      map[string]bool
	Enabled     bool
	Secret      *string
	Headers     map[string]string
}

// UpdateInput patches a webhook.
// Events nil means absent. SecretSet false omits the secret; true with Secret nil removes it.
// HeadersSet false omits headers.
type UpdateInput struct {
	URL         *string
	DisplayName *string
	Events      map[string]bool
	Enabled     *bool
	Secret      *string
	SecretSet   bool
	Headers     map[string]string
	HeadersSet  bool
}

// WebhookDTO is a session webhook with the secret lifted out of headers.
type WebhookDTO struct {
	ID          string            `json:"id"`
	URL         string            `json:"url"`
	Enabled     bool              `json:"enabled"`
	CreatedAt   string            `json:"createdAt"`
	Events      map[string]bool   `json:"events"`
	SessionID   string            `json:"waSessionId"`
	Headers     map[string]string `json:"headers"`
	DisplayName *string           `json:"displayName"`
	Secret      *string           `json:"secret"`
}

// GlobalDTO is a global webhook. There is no display name column.
type GlobalDTO struct {
	ID        string            `json:"id"`
	URL       string            `json:"url"`
	Enabled   bool              `json:"enabled"`
	Events    map[string]bool   `json:"events"`
	CreatedAt string            `json:"createdAt"`
	Headers   map[string]string `json:"headers"`
	Secret    *string           `json:"secret"`
}

// LogQuery filters one webhook's delivery log.
// Page and PageSize are the caller's strings. Start and End are parsed here.
type LogQuery struct {
	Event    *string
	Status   *string
	Page     string
	PageSize string
	Start    string
	End      string
}

// Page is an echoed page of rows.
type Page[T any] struct {
	Data     []T    `json:"data"`
	Page     string `json:"page"`
	PageSize string `json:"pageSize"`
	Total    int    `json:"total"`
}

type storedWebhook struct {
	ID          string
	URL         string
	DisplayName *string
	Enabled     bool
	Events      json.RawMessage
	Headers     json.RawMessage
	CreatedAt   time.Time
	SessionID   string
}

type storedGlobal struct {
	ID        string
	URL       string
	Enabled   bool
	Events    json.RawMessage
	Headers   json.RawMessage
	CreatedAt time.Time
}

type webhookPatch struct {
	URL     string
	Enabled bool
	Events  json.RawMessage
	Headers json.RawMessage
}

// List returns one page ordered by created_at, id.
// page and pageSize are echoed as given, or as "1" and "100" when empty. Invalid values return an error.
func (s *Service) List(ctx context.Context, sessionID, page, pageSize string) (Page[WebhookDTO], error) {
	pageEcho, pageN, err := parseListPage(page)
	if err != nil {
		return Page[WebhookDTO]{}, err
	}
	sizeEcho, sizeN, err := ParsePageSize(pageSize, pageSize != "")
	if err != nil {
		return Page[WebhookDTO]{}, err
	}
	var total int64
	if err := s.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM webhooks WHERE wa_session_id = $1`, sessionID).Scan(&total); err != nil {
		return Page[WebhookDTO]{}, fmt.Errorf("count webhooks: %w", err)
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT id, url, display_name, enabled, events, headers, created_at, wa_session_id
		FROM webhooks
		WHERE wa_session_id = $1
		ORDER BY created_at, id
		LIMIT $2 OFFSET $3
	`, sessionID, sizeN, (pageN-1)*sizeN)
	if err != nil {
		return Page[WebhookDTO]{}, fmt.Errorf("list webhooks: %w", err)
	}
	defer rows.Close()
	out := Page[WebhookDTO]{Data: []WebhookDTO{}, Page: pageEcho, PageSize: sizeEcho, Total: int(total)}
	for rows.Next() {
		row, err := scanWebhook(rows)
		if err != nil {
			return Page[WebhookDTO]{}, fmt.Errorf("list webhooks: %w", err)
		}
		dto, err := toSessionDTO(row)
		if err != nil {
			return Page[WebhookDTO]{}, err
		}
		out.Data = append(out.Data, dto)
	}
	if err := rows.Err(); err != nil {
		return Page[WebhookDTO]{}, fmt.Errorf("list webhooks: %w", err)
	}
	return out, nil
}

// Get returns one session webhook.
func (s *Service) Get(ctx context.Context, sessionID, webhookID string) (WebhookDTO, error) {
	row, err := scanWebhook(s.Pool.QueryRow(ctx, `
		SELECT id, url, display_name, enabled, events, headers, created_at, wa_session_id
		FROM webhooks
		WHERE id = $1 AND wa_session_id = $2
	`, webhookID, sessionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return WebhookDTO{}, apperr.New(http.StatusNotFound, apperr.CodeWebhookNotFound, msgWebhookMissing)
	}
	if err != nil {
		return WebhookDTO{}, fmt.Errorf("load webhook %s: %w", webhookID, err)
	}
	return toSessionDTO(row)
}

// Create inserts a webhook under the user cap of 100 and the session cap of 20.
// OnChange runs after commit only when the session row is enabled.
func (s *Service) Create(ctx context.Context, sessionID string, in CreateInput) (WebhookDTO, error) {
	headers, err := encodeHeaders(in.Headers, in.Secret)
	if err != nil {
		return WebhookDTO{}, err
	}
	events := EncodeEvents(in.Events)
	id, err := newWebhookID()
	if err != nil {
		return WebhookDTO{}, err
	}
	now := clock.Now()
	var owner string
	var sessionEnabled bool
	var stored storedWebhook
	err = db.InTx(ctx, s.Pool, func(_ *dbq.Queries, tx pgx.Tx) error {
		var userID *string
		scanErr := tx.QueryRow(ctx, `SELECT user_id, enabled FROM wa_sessions WHERE id = $1`, sessionID).Scan(&userID, &sessionEnabled)
		if errors.Is(scanErr, pgx.ErrNoRows) {
			return apperr.New(http.StatusNotFound, apperr.CodeSessionNotFound, msgSessionMissing)
		}
		if scanErr != nil {
			return fmt.Errorf("load session %s: %w", sessionID, scanErr)
		}
		if userID != nil {
			owner = *userID
		}
		// TypeScript interpolates a null user id as the string "null".
		lockUser := "null"
		if userID != nil {
			lockUser = *userID
		}
		if lockErr := db.LockXact(ctx, tx, db.WebhookQuotaLockKey(lockUser)); lockErr != nil {
			return lockErr
		}
		var userCount, sessionCount int64
		if countErr := tx.QueryRow(ctx, `
			SELECT
				(SELECT COUNT(*) FROM webhooks w
				 JOIN wa_sessions s ON s.id = w.wa_session_id
				 WHERE s.user_id IS NOT DISTINCT FROM $1),
				(SELECT COUNT(*) FROM webhooks WHERE wa_session_id = $2)
		`, userID, sessionID).Scan(&userCount, &sessionCount); countErr != nil {
			return fmt.Errorf("count webhooks: %w", countErr)
		}
		if userCount >= userWebhookQuota || sessionCount >= sessionWebhookQuota {
			return apperr.New(http.StatusTooManyRequests, apperr.CodeWebhookLimitReached, msgWebhookQuota)
		}
		row, insertErr := scanWebhook(tx.QueryRow(ctx, `
			INSERT INTO webhooks (id, wa_session_id, url, display_name, enabled, events, headers, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			RETURNING id, url, display_name, enabled, events, headers, created_at, wa_session_id
		`, id, sessionID, in.URL, in.DisplayName, in.Enabled, events, headers, now))
		if insertErr != nil {
			return fmt.Errorf("insert webhook: %w", insertErr)
		}
		stored = row
		return nil
	})
	if err != nil {
		return WebhookDTO{}, err
	}
	dto, err := toSessionDTO(stored)
	if err != nil {
		return WebhookDTO{}, err
	}
	if sessionEnabled {
		s.afterChange(ctx, sessionID)
	}
	s.afterInvalidate(ctx, sessionID, owner)
	return dto, nil
}

// Update applies the fields that are present.
// An empty url or displayName is ignored. OnChange runs after commit.
func (s *Service) Update(ctx context.Context, sessionID, webhookID string, in UpdateInput) (WebhookDTO, error) {
	current, owner, err := s.loadSession(ctx, sessionID, webhookID)
	if errors.Is(err, pgx.ErrNoRows) {
		return WebhookDTO{}, apperr.New(http.StatusNotFound, apperr.CodeWebhookNotFound, msgWebhookMissing)
	}
	if err != nil {
		return WebhookDTO{}, fmt.Errorf("load webhook %s: %w", webhookID, err)
	}
	next, err := patchWebhook(current.URL, current.Enabled, current.Events, current.Headers, in)
	if err != nil {
		return WebhookDTO{}, err
	}
	if in.DisplayName != nil && *in.DisplayName != "" {
		name := *in.DisplayName
		current.DisplayName = &name
	}
	saved, err := scanWebhook(s.Pool.QueryRow(ctx, `
		UPDATE webhooks
		SET url = $1, display_name = $2, enabled = $3, events = $4, headers = $5
		WHERE id = $6 AND wa_session_id = $7
		RETURNING id, url, display_name, enabled, events, headers, created_at, wa_session_id
	`, next.URL, current.DisplayName, next.Enabled, next.Events, next.Headers, webhookID, sessionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return WebhookDTO{}, apperr.New(http.StatusNotFound, apperr.CodeWebhookNotFound, msgWebhookMissing)
	}
	if err != nil {
		return WebhookDTO{}, fmt.Errorf("update webhook %s: %w", webhookID, err)
	}
	dto, err := toSessionDTO(saved)
	if err != nil {
		return WebhookDTO{}, err
	}
	s.afterChange(ctx, sessionID)
	s.afterInvalidate(ctx, sessionID, owner)
	return dto, nil
}

// Delete removes the webhook. Logs cascade. OnChange runs after commit.
func (s *Service) Delete(ctx context.Context, sessionID, webhookID string) error {
	var userID *string
	err := s.Pool.QueryRow(ctx, `
		WITH deleted AS (
			DELETE FROM webhooks
			WHERE id = $1 AND wa_session_id = $2
			RETURNING wa_session_id
		)
		SELECT s.user_id
		FROM deleted d
		JOIN wa_sessions s ON s.id = d.wa_session_id
	`, webhookID, sessionID).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.New(http.StatusNotFound, apperr.CodeWebhookNotFound, msgWebhookMissing)
	}
	if err != nil {
		return fmt.Errorf("delete webhook %s: %w", webhookID, err)
	}
	owner := ""
	if userID != nil {
		owner = *userID
	}
	s.afterChange(ctx, sessionID)
	s.afterInvalidate(ctx, sessionID, owner)
	return nil
}

// Logs returns one page of delivery attempts, newest first.
// An unparseable bound fails the range check, matching Luxon.
func (s *Service) Logs(ctx context.Context, sessionID, webhookID string, q LogQuery) (Page[LogDTO], error) {
	pageEcho, pageN, err := ParsePage(q.Page, q.Page != "")
	if err != nil {
		return Page[LogDTO]{}, err
	}
	sizeEcho, sizeN, err := ParsePageSize(q.PageSize, q.PageSize != "")
	if err != nil {
		return Page[LogDTO]{}, err
	}
	start, end, err := logWindow(q.Start, q.End)
	if err != nil {
		return Page[LogDTO]{}, err
	}
	page := Page[LogDTO]{Data: []LogDTO{}, Page: pageEcho, PageSize: sizeEcho}
	status, statusOn, ok := logStatus(q.Status)
	if !ok {
		return page, nil
	}
	event := ""
	if q.Event != nil {
		event = *q.Event
	}
	args := []any{sessionID, webhookID, q.Event != nil, event, statusOn, status, start, end}
	var total int64
	if err := s.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM webhook_logs `+logWhere, args...).Scan(&total); err != nil {
		return Page[LogDTO]{}, fmt.Errorf("count webhook logs: %w", err)
	}
	page.Total = int(total)
	rows, err := s.Pool.Query(ctx, `
		SELECT id, webhook_id, created_at, response, url, event, session_id,
		       webhook_display_name, payload, message_id, parent_log_id
		FROM webhook_logs
		`+logWhere+`
		ORDER BY created_at DESC, id DESC
		LIMIT $9 OFFSET $10
	`, append(args, sizeN, (pageN-1)*sizeN)...)
	if err != nil {
		return Page[LogDTO]{}, fmt.Errorf("list webhook logs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		dto, err := scanLog(rows)
		if err != nil {
			return Page[LogDTO]{}, fmt.Errorf("list webhook logs: %w", err)
		}
		page.Data = append(page.Data, dto)
	}
	if err := rows.Err(); err != nil {
		return Page[LogDTO]{}, fmt.Errorf("list webhook logs: %w", err)
	}
	return page, nil
}

// Log returns one delivery attempt.
func (s *Service) Log(ctx context.Context, sessionID, webhookID, logID string) (LogDTO, error) {
	dto, err := scanLog(s.Pool.QueryRow(ctx, `
		SELECT id, webhook_id, created_at, response, url, event, session_id,
		       webhook_display_name, payload, message_id, parent_log_id
		FROM webhook_logs
		WHERE id = $1 AND webhook_id = $2 AND session_id = $3
	`, logID, webhookID, sessionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return LogDTO{}, apperr.New(http.StatusNotFound, apperr.CodeWebhookLogNotFound, msgLogMissing)
	}
	if err != nil {
		return LogDTO{}, fmt.Errorf("load webhook log %s: %w", logID, err)
	}
	return dto, nil
}

// ListGlobal returns every global webhook. The response is the array itself.
func (s *Service) ListGlobal(ctx context.Context) ([]GlobalDTO, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, url, enabled, events, headers, created_at
		FROM global_webhooks
		ORDER BY created_at, id
	`)
	if err != nil {
		return nil, fmt.Errorf("list global webhooks: %w", err)
	}
	defer rows.Close()
	out := []GlobalDTO{}
	for rows.Next() {
		row, err := scanGlobal(rows)
		if err != nil {
			return nil, fmt.Errorf("list global webhooks: %w", err)
		}
		dto, err := toGlobalDTO(row)
		if err != nil {
			return nil, err
		}
		out = append(out, dto)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list global webhooks: %w", err)
	}
	return out, nil
}

// CreateGlobal inserts a global webhook. The cap is 50.
func (s *Service) CreateGlobal(ctx context.Context, in CreateInput) (GlobalDTO, error) {
	headers, err := encodeHeaders(in.Headers, in.Secret)
	if err != nil {
		return GlobalDTO{}, err
	}
	events := EncodeEvents(in.Events)
	id, err := newWebhookID()
	if err != nil {
		return GlobalDTO{}, err
	}
	now := clock.Now()
	var stored storedGlobal
	err = db.InTx(ctx, s.Pool, func(_ *dbq.Queries, tx pgx.Tx) error {
		if lockErr := db.LockXact(ctx, tx, db.GlobalWebhookQuotaLockKey()); lockErr != nil {
			return lockErr
		}
		var n int64
		if countErr := tx.QueryRow(ctx, `SELECT COUNT(*) FROM global_webhooks`).Scan(&n); countErr != nil {
			return fmt.Errorf("count global webhooks: %w", countErr)
		}
		if n >= globalWebhookQuota {
			return apperr.New(http.StatusTooManyRequests, apperr.CodeWebhookLimitReached, msgGlobalQuota)
		}
		row, insertErr := scanGlobal(tx.QueryRow(ctx, `
			INSERT INTO global_webhooks (id, url, enabled, events, headers, created_at)
			VALUES ($1, $2, $3, $4, $5, $6)
			RETURNING id, url, enabled, events, headers, created_at
		`, id, in.URL, in.Enabled, events, headers, now))
		if insertErr != nil {
			return fmt.Errorf("insert global webhook: %w", insertErr)
		}
		stored = row
		return nil
	})
	if err != nil {
		return GlobalDTO{}, err
	}
	dto, err := toGlobalDTO(stored)
	if err != nil {
		return GlobalDTO{}, err
	}
	s.afterGlobal(ctx)
	return dto, nil
}

// UpdateGlobal applies the fields that are present. DisplayName has no column and is ignored.
func (s *Service) UpdateGlobal(ctx context.Context, webhookID string, in UpdateInput) (GlobalDTO, error) {
	current, err := scanGlobal(s.Pool.QueryRow(ctx, `
		SELECT id, url, enabled, events, headers, created_at
		FROM global_webhooks
		WHERE id = $1
	`, webhookID))
	if errors.Is(err, pgx.ErrNoRows) {
		return GlobalDTO{}, apperr.New(http.StatusNotFound, apperr.CodeWebhookNotFound, msgGlobalMissing)
	}
	if err != nil {
		return GlobalDTO{}, fmt.Errorf("load global webhook %s: %w", webhookID, err)
	}
	next, err := patchWebhook(current.URL, current.Enabled, current.Events, current.Headers, in)
	if err != nil {
		return GlobalDTO{}, err
	}
	saved, err := scanGlobal(s.Pool.QueryRow(ctx, `
		UPDATE global_webhooks
		SET url = $1, enabled = $2, events = $3, headers = $4
		WHERE id = $5
		RETURNING id, url, enabled, events, headers, created_at
	`, next.URL, next.Enabled, next.Events, next.Headers, webhookID))
	if errors.Is(err, pgx.ErrNoRows) {
		return GlobalDTO{}, apperr.New(http.StatusNotFound, apperr.CodeWebhookNotFound, msgGlobalMissing)
	}
	if err != nil {
		return GlobalDTO{}, fmt.Errorf("update global webhook %s: %w", webhookID, err)
	}
	dto, err := toGlobalDTO(saved)
	if err != nil {
		return GlobalDTO{}, err
	}
	s.afterGlobal(ctx)
	return dto, nil
}

// DeleteGlobal removes a global webhook.
func (s *Service) DeleteGlobal(ctx context.Context, webhookID string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM global_webhooks WHERE id = $1`, webhookID)
	if err != nil {
		return fmt.Errorf("delete global webhook %s: %w", webhookID, err)
	}
	if tag.RowsAffected() == 0 {
		return apperr.New(http.StatusNotFound, apperr.CodeWebhookNotFound, msgGlobalMissing)
	}
	s.afterGlobal(ctx)
	return nil
}

func (s *Service) loadSession(ctx context.Context, sessionID, webhookID string) (storedWebhook, string, error) {
	var row storedWebhook
	var userID *string
	err := s.Pool.QueryRow(ctx, `
		SELECT w.id, w.url, w.display_name, w.enabled, w.events, w.headers, w.created_at, w.wa_session_id, s.user_id
		FROM webhooks w
		JOIN wa_sessions s ON s.id = w.wa_session_id
		WHERE w.id = $1 AND w.wa_session_id = $2
	`, webhookID, sessionID).Scan(
		&row.ID, &row.URL, &row.DisplayName, &row.Enabled, &row.Events, &row.Headers, &row.CreatedAt, &row.SessionID, &userID,
	)
	if err != nil {
		return storedWebhook{}, "", err
	}
	owner := ""
	if userID != nil {
		owner = *userID
	}
	return row, owner, nil
}

func (s *Service) afterChange(ctx context.Context, sessionID string) {
	if s.OnChange == nil {
		return
	}
	if err := s.OnChange(ctx, sessionID); err != nil {
		slog.Error("reload webhooks", "err", err, "sessionId", sessionID)
	}
}

func (s *Service) afterGlobal(ctx context.Context) {
	if s.OnGlobal == nil {
		return
	}
	if err := s.OnGlobal(ctx); err != nil {
		slog.Error("reload global webhooks", "err", err)
	}
}

func (s *Service) afterInvalidate(ctx context.Context, sessionID, ownerID string) {
	if s.OnInvalidate == nil {
		return
	}
	s.OnInvalidate(ctx, sessionID, ownerID)
}

func newWebhookID() (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", fmt.Errorf("webhook id: %w", err)
	}
	return id.String(), nil
}

func encodeHeaders(headers map[string]string, secret *string) (json.RawMessage, error) {
	if err := ValidateHeaders(headers); err != nil {
		return nil, err
	}
	if err := ValidateSecret(secret); err != nil {
		return nil, err
	}
	value := ""
	if secret != nil {
		value = *secret
	}
	raw, err := json.Marshal(MergeSecret(headers, value))
	if err != nil {
		return nil, fmt.Errorf("encode webhook headers: %w", err)
	}
	return raw, nil
}

// applyHeaderUpdate merges onto the public header map.
// An empty secret therefore drops X-Zappaz-Webhook-Secret instead of leaving the stored key in place.
func applyHeaderUpdate(stored json.RawMessage, in UpdateInput) (json.RawMessage, error) {
	if !in.HeadersSet && !in.SecretSet {
		return stored, nil
	}
	current, err := decodeHeaders(stored)
	if err != nil {
		return nil, err
	}
	public, secretPtr := SplitSecret(current)
	headers := public
	if in.HeadersSet {
		if err := ValidateHeaders(in.Headers); err != nil {
			return nil, err
		}
		headers = in.Headers
	}
	secret := ""
	if secretPtr != nil {
		secret = *secretPtr
	}
	if in.SecretSet {
		secret = ""
		if in.Secret != nil && *in.Secret != "" {
			if err := ValidateSecret(in.Secret); err != nil {
				return nil, err
			}
			secret = *in.Secret
		}
	}
	raw, err := json.Marshal(MergeSecret(headers, secret))
	if err != nil {
		return nil, fmt.Errorf("encode webhook headers: %w", err)
	}
	return raw, nil
}

func patchWebhook(url string, enabled bool, events, headers json.RawMessage, in UpdateInput) (webhookPatch, error) {
	if in.URL != nil && *in.URL != "" {
		url = *in.URL
	}
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	if in.Events != nil {
		events = EncodeEvents(in.Events)
	}
	nextHeaders, err := applyHeaderUpdate(headers, in)
	if err != nil {
		return webhookPatch{}, err
	}
	return webhookPatch{URL: url, Enabled: enabled, Events: events, Headers: nextHeaders}, nil
}

func decodeHeaders(raw json.RawMessage) (map[string]string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return map[string]string{}, nil
	}
	var headers map[string]string
	if err := json.Unmarshal(raw, &headers); err != nil {
		return nil, fmt.Errorf("decode webhook headers: %w", err)
	}
	if headers == nil {
		headers = map[string]string{}
	}
	return headers, nil
}

func presentFields(eventsRaw, headersRaw json.RawMessage, created time.Time) (map[string]bool, map[string]string, *string, string, error) {
	events, err := NormalizeEvents(eventsRaw)
	if err != nil {
		return nil, nil, nil, "", fmt.Errorf("decode webhook events: %w", err)
	}
	headers, err := decodeHeaders(headersRaw)
	if err != nil {
		return nil, nil, nil, "", err
	}
	public, secret := SplitSecret(headers)
	return events, public, secret, created.UTC().Format(stampLayout), nil
}

func toSessionDTO(row storedWebhook) (WebhookDTO, error) {
	events, headers, secret, created, err := presentFields(row.Events, row.Headers, row.CreatedAt)
	if err != nil {
		return WebhookDTO{}, err
	}
	return WebhookDTO{
		ID: row.ID, URL: row.URL, Enabled: row.Enabled, CreatedAt: created, Events: events,
		SessionID: row.SessionID, Headers: headers, DisplayName: row.DisplayName, Secret: secret,
	}, nil
}

func toGlobalDTO(row storedGlobal) (GlobalDTO, error) {
	events, headers, secret, created, err := presentFields(row.Events, row.Headers, row.CreatedAt)
	if err != nil {
		return GlobalDTO{}, err
	}
	return GlobalDTO{
		ID: row.ID, URL: row.URL, Enabled: row.Enabled, Events: events, CreatedAt: created,
		Headers: headers, Secret: secret,
	}, nil
}

func scanWebhook(row pgx.Row) (storedWebhook, error) {
	var out storedWebhook
	err := row.Scan(&out.ID, &out.URL, &out.DisplayName, &out.Enabled, &out.Events, &out.Headers, &out.CreatedAt, &out.SessionID)
	return out, err
}

func scanGlobal(row pgx.Row) (storedGlobal, error) {
	var out storedGlobal
	err := row.Scan(&out.ID, &out.URL, &out.Enabled, &out.Events, &out.Headers, &out.CreatedAt)
	return out, err
}

func scanLog(row pgx.Row) (LogDTO, error) {
	var dto LogDTO
	var created time.Time
	err := row.Scan(
		&dto.ID, &dto.WebhookID, &created, &dto.Response, &dto.URL, &dto.Event,
		&dto.SessionID, &dto.WebhookDisplayName, &dto.Payload, &dto.MessageID, &dto.ParentLogID,
	)
	if err != nil {
		return LogDTO{}, err
	}
	dto.CreatedAt = created.UTC().Format(stampLayout)
	return dto, nil
}

const logWhere = `
WHERE session_id = $1
  AND webhook_id = $2
  AND ($3::bool = false OR event = $4)
  AND ($5::bool = false OR (response->>'status') = $6)
  AND created_at >= $7
  AND created_at <= $8
`

// logWindow rejects a missing parse or a start instant that is not before the end instant.
// Day bounds then follow the server-local calendar, as Luxon startOf/endOf did.
func logWindow(startRaw, endRaw string) (time.Time, time.Time, error) {
	start, okStart := parseLogInstant(startRaw)
	end, okEnd := parseLogInstant(endRaw)
	if !okStart || !okEnd || !start.Before(end) {
		return time.Time{}, time.Time{}, apperr.BadRequest(msgDateRange)
	}
	return localDayStart(start), localDayEnd(end), nil
}

func parseLogInstant(value string) (time.Time, bool) {
	layouts := []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.000Z07:00", "2006-01-02"}
	for _, layout := range layouts {
		parsed, err := time.Parse(layout, value)
		if err == nil {
			return parsed, true
		}
	}
	return time.Time{}, false
}

func localDayStart(t time.Time) time.Time {
	local := t.In(time.Local)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)
}

func localDayEnd(t time.Time) time.Time {
	local := t.In(time.Local)
	return time.Date(local.Year(), local.Month(), local.Day(), 23, 59, 59, int(time.Millisecond*999), time.Local)
}

var statusNumber = regexp.MustCompile(`^[+-]?\d+$`)

// logStatus reports the integer text to compare with response->>'status'.
// A set value that is not an optional sign plus digits matches nothing.
func logStatus(status *string) (text string, filter bool, ok bool) {
	if status == nil {
		return "", false, true
	}
	if !statusNumber.MatchString(*status) {
		return "", false, false
	}
	n, err := strconv.ParseInt(*status, 10, 64)
	if err != nil {
		return "", false, false
	}
	return strconv.FormatInt(n, 10), true, true
}
