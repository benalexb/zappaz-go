package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"regexp"
	"runtime/debug"
	"sync"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Payload is the temp file produced by Download. Remove deletes it and may be nil.
type Payload struct {
	Path   string
	Size   int64
	MIME   string
	Remove func()
}

// DownloadFunc fetches one message into a temp file.
// maxBytes is the caller's cap. A returned *apperr.Error is given to the client unchanged.
type DownloadFunc func(ctx context.Context, sessionID string, env *normalize.Envelope, maxBytes int64) (Payload, error)

// File is one caller's handle on a retrieved object.
// Release drops only this caller. A temp file is removed when the last caller releases.
// A stored object has no temp file.
type File struct {
	Size     int64
	MimeType *string
	FileName *string

	open    func(context.Context) (Object, error)
	release func()
	once    sync.Once
}

// Open returns a new reader, which works until ctx ends. The caller closes it.
func (f *File) Open(ctx context.Context) (Object, error) {
	if f == nil || f.open == nil {
		return nil, errors.New("open media: file is not available")
	}
	object, err := f.open(ctx)
	if err != nil && ctx.Err() != nil {
		return nil, callerLeft(ctx)
	}
	return object, err
}

// Release drops this caller's reference.
func (f *File) Release() {
	if f == nil || f.release == nil {
		return
	}
	f.once.Do(f.release)
}

// Service retrieves chat media and optionally stores a copy.
// Store is nil when persistence is off. Retrieve uses that field as given:
// Active is process-wide, so a test driver would be ignored after the first call.
type Service struct {
	Pool     *pgxpool.Pool
	Store    Storage
	MaxBytes int64
	Download DownloadFunc

	downloads downloadLinks
}

// errStoredTooLarge is a Stat size that was within the cap but a bounded read was not.
var errStoredTooLarge = errors.New("stored media is larger than the limit")

// mediaURL matches the TypeScript download log: any http(s) URL becomes a fixed token.
var mediaURL = regexp.MustCompile(`(?i)https?://\S+`)

// NUL cannot appear in a UUID or a WhatsApp id, so the three parts cannot alias one key.
func retrieveKey(sessionID, conversationID, mediaID string) string {
	return sessionID + "\x00" + conversationID + "\x00" + mediaID
}

// retrievals holds the retrieval in progress for each key.
var (
	retrievalsMu sync.Mutex
	retrievals   = map[string]*retrieval{}
)

// retrieval is one stored object or one download, shared by all who ask for it while it is in progress. It belongs to
// no request, because the one that asked first can leave before the others.
type retrieval struct {
	key    string
	cancel context.CancelFunc
	done   chan struct{} // closed when share or err is set

	// Guarded by retrievalsMu. After done, share and err no longer change.
	callers int // who wait for the file or hold it
	share   *fileShare
	err     error
}

type fileShare struct {
	size     int64
	mime     *string
	fileName *string
	open     func(context.Context) (Object, error)
	remove   func() // nil for a stored object
}

// persistFailedTimeout is for one short transaction, after nobody waits any more.
var persistFailedTimeout = 10 * time.Second

type mediaRow struct {
	id           string
	kind         string
	mime         *string
	fileName     *string
	size         *float64 // as the sender declared it
	thumb        *string
	storage      *string
	objectKey    *string
	messageRowID string
	waMessageID  string
	raw          json.RawMessage
}

type rowQueryer interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Retrieve returns the stored object or downloads it once for concurrent callers.
func (m *Service) Retrieve(ctx context.Context, sessionID, conversationID, mediaID string, listedOnly bool) (*File, error) {
	if err := m.listedConversation(ctx, sessionID, conversationID, listedOnly); err != nil {
		return nil, err
	}
	r := joinRetrieval(ctx, retrieveKey(sessionID, conversationID, mediaID), func(ctx context.Context) (*fileShare, error) {
		return m.retrieveBody(ctx, sessionID, conversationID, mediaID, listedOnly)
	})
	select {
	case <-r.done:
	case <-ctx.Done():
		r.leave()
		return nil, callerLeft(ctx)
	}
	if r.err != nil {
		r.leave()
		return nil, r.err
	}
	return &File{Size: r.share.size, MimeType: r.share.mime, FileName: r.share.fileName, open: r.share.open, release: r.leave}, nil
}

// callerLeft is not a 5xx, which would log an error for everyone who scrolls past a photo.
func callerLeft(ctx context.Context) error {
	err := apperr.New(http.StatusRequestTimeout, apperr.CodeRequestTimeout, "The request ended before the file was ready")
	err.Cause = ctx.Err()
	return err
}

func (m *Service) retrieveBody(ctx context.Context, sessionID, conversationID, mediaID string, listedOnly bool) (*fileShare, error) {
	row, err := m.loadMedia(ctx, sessionID, conversationID, mediaID, listedOnly)
	if err != nil {
		return nil, err
	}
	if m.Store != nil && present(row.storage) && present(row.objectKey) {
		share, hit, err := m.storedCopy(ctx, sessionID, conversationID, row)
		if err != nil {
			return nil, err
		}
		if hit {
			return share, nil
		}
	}
	// A stored hit does not need a live socket. These checks are only for a download.
	if err := m.sessionReady(ctx, sessionID); err != nil {
		return nil, err
	}
	if m.Download == nil {
		return nil, errors.New("download media: downloader is not configured")
	}
	env, err := normalize.DecodeRaw(row.raw)
	if err != nil {
		return nil, fmt.Errorf("decode media envelope: %w", err)
	}
	payload, err := m.Download(ctx, sessionID, env, m.MaxBytes)
	if err != nil {
		var appErr *apperr.Error
		if errors.As(err, &appErr) {
			return nil, err
		}
		return nil, mediaUnavailable(sessionID, row.messageRowID, err)
	}
	remove := onceRemove(payload)
	keep := false
	defer func() {
		if !keep {
			remove()
		}
	}()
	m.saveMissingThumbnailFile(ctx, sessionID, conversationID, row, payload.Path)
	if m.Store != nil {
		if err := m.persist(ctx, sessionID, conversationID, row, payload); err != nil {
			return nil, err
		}
	}
	if err := m.assertMediaExists(ctx, sessionID, conversationID, row.id); err != nil {
		return nil, err
	}
	keep = true
	path := payload.Path
	return &fileShare{
		size:     payload.Size,
		mime:     row.mime,
		fileName: row.fileName,
		remove:   remove,
		open: func(context.Context) (Object, error) {
			// The path is the temp file this download created, not a client-supplied path.
			f, err := os.Open(path) //nolint:gosec // G304: temp file from Download, not a request path.
			if err != nil {
				return nil, fmt.Errorf("open downloaded media: %w", err)
			}
			return f, nil
		},
	}, nil
}

func (m *Service) listedConversation(ctx context.Context, sessionID, conversationID string, listedOnly bool) error {
	if !listedOnly {
		return nil
	}
	var one int
	err := m.Pool.QueryRow(ctx, `
		SELECT 1 FROM wa_conversations c
		WHERE c.session_id = $1 AND c.id = $2 AND `+db.ListedChat, sessionID, conversationID).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.NotFound("Media not found")
	}
	if err != nil {
		return fmt.Errorf("load conversation: %w", err)
	}
	return nil
}

func (m *Service) loadMedia(ctx context.Context, sessionID, conversationID, mediaID string, listedOnly bool) (mediaRow, error) {
	var row mediaRow
	err := m.Pool.QueryRow(ctx, `
		SELECT md.id, md.kind, md.mime_type, md.file_name, md.size, md.thumbnail_base64,
		       md.storage, md.key, m.id, m.message_id, m.raw_content
		FROM wa_message_media md
		JOIN wa_messages m
		  ON m.session_id = md.session_id
		 AND m.conversation_id = md.conversation_id
		 AND m.id = md.message_id
		WHERE md.session_id = $1 AND md.conversation_id = $2 AND md.id = $3
		  AND m.deleted_at IS NULL
		  AND ($4::boolean IS FALSE OR EXISTS (
		        SELECT 1 FROM wa_conversations c
		        WHERE c.session_id = md.session_id AND c.id = md.conversation_id AND `+db.ListedChat+`
		  ))`, sessionID, conversationID, mediaID, listedOnly).Scan(
		&row.id, &row.kind, &row.mime, &row.fileName, &row.size, &row.thumb,
		&row.storage, &row.objectKey, &row.messageRowID, &row.waMessageID, &row.raw,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return mediaRow{}, apperr.NotFound("Media not found")
	}
	if err != nil {
		return mediaRow{}, fmt.Errorf("load media: %w", err)
	}
	return row, nil
}

func (m *Service) storedCopy(ctx context.Context, sessionID, conversationID string, row mediaRow) (*fileShare, bool, error) {
	key := *row.objectKey
	if *row.storage != m.Store.Name() {
		return nil, false, storageChanged()
	}
	info, err := m.Store.Stat(ctx, key)
	if errors.Is(err, ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		var appErr *apperr.Error
		if errors.As(err, &appErr) {
			return nil, false, err
		}
		return nil, false, m.unavailable(ctx, sessionID, err)
	}
	if info.Size > m.MaxBytes {
		return nil, false, tooLarge(m.MaxBytes)
	}
	if row.needsThumb() {
		if err := m.thumbStored(ctx, sessionID, conversationID, row, key); err != nil {
			return nil, false, err
		}
	}
	if err := m.assertMediaExists(ctx, sessionID, conversationID, row.id); err != nil {
		return nil, false, err
	}
	store := m.Store
	return &fileShare{
		size:     info.Size,
		mime:     row.mime,
		fileName: row.fileName,
		open: func(ctx context.Context) (Object, error) {
			obj, err := store.Open(ctx, key)
			if err != nil {
				return nil, fmt.Errorf("open stored media: %w", err)
			}
			return obj, nil
		},
	}, true, nil
}

func (m *Service) thumbStored(ctx context.Context, sessionID, conversationID string, row mediaRow, key string) error {
	obj, err := m.Store.Open(ctx, key)
	if err != nil {
		return m.unavailable(ctx, sessionID, err)
	}
	body, readErr := readLimited(obj, m.MaxBytes)
	closeErr := obj.Close()
	if errors.Is(readErr, errStoredTooLarge) {
		return tooLarge(m.MaxBytes)
	}
	if readErr != nil {
		return m.unavailable(ctx, sessionID, readErr)
	}
	if closeErr != nil {
		return m.unavailable(ctx, sessionID, closeErr)
	}
	m.saveMissingThumbnail(ctx, sessionID, conversationID, row, body)
	return nil
}

func (m *Service) unavailable(ctx context.Context, sessionID string, err error) error {
	if ctx.Err() == nil { // otherwise nobody waits any more, which says nothing about the storage
		slog.Error("Media storage is unavailable", "err", err, "sessionId", sessionID)
	}
	return storageUnavailable(err)
}

func (m *Service) sessionReady(ctx context.Context, sessionID string) error {
	var enabled bool
	var status *string
	err := m.Pool.QueryRow(ctx, `SELECT enabled, status FROM wa_sessions WHERE id = $1`, sessionID).Scan(&enabled, &status)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !enabled) {
		return apperr.New(http.StatusConflict, apperr.CodeSessionNotEnabled, "Session is disabled")
	}
	if err != nil {
		return fmt.Errorf("load session: %w", err)
	}
	if status == nil || *status != "open" {
		return apperr.New(http.StatusConflict, apperr.CodeSessionNotConnected, "Session is disconnected")
	}
	return nil
}

func (m *Service) persist(ctx context.Context, sessionID, conversationID string, row mediaRow, payload Payload) error {
	key, err := StorageKey(sessionID, conversationID, row.waMessageID)
	if err != nil {
		return m.persistFailed(ctx, sessionID, conversationID, row, err)
	}
	change := chatChange(sessionID, conversationID, row)
	err = m.chatTx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		return markPending(ctx, tx, sessionID, conversationID, row)
	})
	if err != nil {
		return m.persistFailed(ctx, sessionID, conversationID, row, err)
	}
	events.PublishChat(change)
	err = WithConversationMediaLock(ctx, m.Pool, sessionID, conversationID, func(ctx context.Context, tx pgx.Tx) error {
		live, err := mediaLive(ctx, tx, sessionID, conversationID, row.id)
		if err != nil {
			return err
		}
		if !live {
			return apperr.NotFound("Media not found")
		}
		// Same temp file as Open. Put streams it while the conversation lock is held.
		f, err := os.Open(payload.Path) //nolint:gosec // G304: temp file from Download, not a request path.
		if err != nil {
			return fmt.Errorf("open downloaded media: %w", err)
		}
		putErr := m.Store.Put(ctx, key, f, payload.Size, contentType(row.mime))
		closeErr := f.Close()
		if putErr != nil {
			return putErr
		}
		if closeErr != nil {
			return fmt.Errorf("close downloaded media: %w", closeErr)
		}
		return markReady(ctx, tx, sessionID, conversationID, row, m.Store.Name(), key)
	})
	if err != nil {
		return m.persistFailed(ctx, sessionID, conversationID, row, err)
	}
	events.PublishChat(change)
	return nil
}

func (m *Service) persistFailed(ctx context.Context, sessionID, conversationID string, row mediaRow, cause error) error {
	if ctx.Err() == nil {
		slog.Error("Media persistence failed", "err", cause, "sessionId", sessionID, "mediaId", row.id)
	}
	// Also when the last caller left, or the row would say pending until somebody opens the file again.
	markCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	defer context.AfterFunc(ctx, func() { time.AfterFunc(persistFailedTimeout, cancel) })()
	err := m.chatTx(markCtx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		return markFailed(ctx, tx, sessionID, conversationID, row)
	})
	if err != nil {
		if ctx.Err() != nil { // nobody gets the error
			slog.Error("Media status was not saved", "err", err, "sessionId", sessionID, "mediaId", row.id)
		}
		return fmt.Errorf("mark media persistence failed: %w", err)
	}
	events.PublishChat(chatChange(sessionID, conversationID, row))
	return nil
}

func (m *Service) chatTx(ctx context.Context, sessionID string, fn func(context.Context, pgx.Tx) error) error {
	return db.InTx(ctx, m.Pool, func(_ *dbq.Queries, tx pgx.Tx) error {
		if err := db.LockXact(ctx, tx, db.SessionLockKey(sessionID)); err != nil {
			return err
		}
		return fn(ctx, tx)
	})
}

func (m *Service) assertMediaExists(ctx context.Context, sessionID, conversationID, mediaID string) error {
	live, err := mediaLive(ctx, m.Pool, sessionID, conversationID, mediaID)
	if err != nil {
		return err
	}
	if !live {
		return apperr.NotFound("Media not found")
	}
	return nil
}

func (m *Service) saveMissingThumbnailFile(ctx context.Context, sessionID, conversationID string, row mediaRow, path string) {
	if !row.needsThumb() {
		return
	}
	f, err := os.Open(path) //nolint:gosec // G304: temp file from Download, not a request path.
	if err != nil {
		warnThumb(sessionID, row.id, err)
		return
	}
	body, readErr := readLimited(f, m.MaxBytes)
	closeErr := f.Close()
	if readErr != nil {
		warnThumb(sessionID, row.id, readErr)
		return
	}
	if closeErr != nil {
		warnThumb(sessionID, row.id, closeErr)
		return
	}
	m.saveMissingThumbnail(ctx, sessionID, conversationID, row, body)
}

func (m *Service) saveMissingThumbnail(ctx context.Context, sessionID, conversationID string, row mediaRow, body []byte) {
	if !row.needsThumb() {
		return
	}
	thumb, err := GenerateThumb(body)
	if err != nil {
		warnThumb(sessionID, row.id, err)
		return
	}
	updated, err := m.writeThumb(ctx, sessionID, conversationID, row, thumb)
	if err != nil {
		warnThumb(sessionID, row.id, err)
		return
	}
	if !updated {
		return
	}
	events.PublishChat(chatChange(sessionID, conversationID, row))
}

func (m *Service) writeThumb(ctx context.Context, sessionID, conversationID string, row mediaRow, thumb Thumb) (bool, error) {
	var updated bool
	err := m.chatTx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		now := clock.Now()
		tag, err := tx.Exec(ctx, `
			UPDATE wa_message_media
			SET thumbnail_base64 = $4,
			    thumbnail_mime_type = $5,
			    thumbnail_width = $6,
			    thumbnail_height = $7,
			    revision = revision + 1,
			    updated_at = $8
			WHERE id = $1 AND session_id = $2 AND conversation_id = $3
			  AND (thumbnail_base64 IS NULL OR thumbnail_base64 = '')
			  AND EXISTS (
			        SELECT 1 FROM wa_messages m
			        WHERE m.id = wa_message_media.message_id
			          AND m.session_id = wa_message_media.session_id
			          AND m.deleted_at IS NULL
			  )`, row.id, sessionID, conversationID, thumb.Base64, thumb.MIME, thumb.Width, thumb.Height, now)
		if err != nil {
			return fmt.Errorf("save thumbnail: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		updated = true
		if err := bumpMessage(ctx, tx, row.messageRowID, now); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return updated, nil
}

func (r mediaRow) needsThumb() bool {
	if r.kind != "image" {
		return false
	}
	return r.thumb == nil || *r.thumb == ""
}

func markPending(ctx context.Context, tx pgx.Tx, sessionID, conversationID string, row mediaRow) error {
	now := clock.Now()
	tag, err := tx.Exec(ctx, `
		UPDATE wa_message_media
		SET storage_status = 'pending', revision = revision + 1, updated_at = $4
		WHERE id = $1 AND session_id = $2 AND conversation_id = $3`, row.id, sessionID, conversationID, now)
	if err != nil {
		return fmt.Errorf("mark media pending: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return apperr.NotFound("Media not found")
	}
	return bumpMessageAndConversation(ctx, tx, row.messageRowID, conversationID, sessionID, now)
}

func markReady(ctx context.Context, tx pgx.Tx, sessionID, conversationID string, row mediaRow, storage, key string) error {
	now := clock.Now()
	tag, err := tx.Exec(ctx, `
		UPDATE wa_message_media
		SET storage = $4, key = $5, persisted_at = $6, storage_status = 'ready',
		    revision = revision + 1, updated_at = $6
		WHERE id = $1 AND session_id = $2 AND conversation_id = $3`,
		row.id, sessionID, conversationID, storage, key, now)
	if err != nil {
		return fmt.Errorf("mark media ready: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("mark media ready: row missing")
	}
	return bumpMessageAndConversation(ctx, tx, row.messageRowID, conversationID, sessionID, now)
}

// markFailed leaves a row alone that is not pending. A canceled commit of markReady can still have reached the database.
func markFailed(ctx context.Context, tx pgx.Tx, sessionID, conversationID string, row mediaRow) error {
	now := clock.Now()
	tag, err := tx.Exec(ctx, `
		UPDATE wa_message_media
		SET storage_status = 'failed', revision = revision + 1, updated_at = $4
		WHERE id = $1 AND session_id = $2 AND conversation_id = $3 AND storage_status = 'pending'`, row.id, sessionID, conversationID, now)
	if err != nil {
		return fmt.Errorf("mark media failed: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	return bumpMessageAndConversation(ctx, tx, row.messageRowID, conversationID, sessionID, now)
}

func bumpMessageAndConversation(ctx context.Context, tx pgx.Tx, messageID, conversationID, sessionID string, now time.Time) error {
	if err := bumpMessage(ctx, tx, messageID, now); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE wa_conversations
		SET revision = revision + 1, updated_at = $3
		WHERE id = $1 AND session_id = $2`, conversationID, sessionID, now)
	if err != nil {
		return fmt.Errorf("bump conversation revision: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("bump conversation revision: row missing")
	}
	return nil
}

func bumpMessage(ctx context.Context, tx pgx.Tx, messageID string, now time.Time) error {
	tag, err := tx.Exec(ctx, `
		UPDATE wa_messages
		SET revision = revision + 1, updated_at = $2
		WHERE id = $1`, messageID, now)
	if err != nil {
		return fmt.Errorf("bump message revision: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("bump message revision: row missing")
	}
	return nil
}

func mediaLive(ctx context.Context, q rowQueryer, sessionID, conversationID, mediaID string) (bool, error) {
	var one int
	err := q.QueryRow(ctx, `
		SELECT 1
		FROM wa_message_media md
		JOIN wa_messages m ON m.id = md.message_id
		WHERE md.id = $1 AND md.session_id = $2 AND md.conversation_id = $3
		  AND m.deleted_at IS NULL`, mediaID, sessionID, conversationID).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check media row: %w", err)
	}
	return true, nil
}

func chatChange(sessionID, conversationID string, row mediaRow) events.ChatChange {
	return events.ChatChange{
		SessionID:      sessionID,
		ConversationID: conversationID,
		MessageID:      row.messageRowID,
		MediaID:        row.id,
		Source:         events.SourceUpdate,
	}
}

func contentType(mime *string) string {
	if mime != nil && *mime != "" {
		return *mime
	}
	return "application/octet-stream"
}

func present(value *string) bool {
	return value != nil && *value != ""
}

func tooLarge(maxBytes int64) error {
	return apperr.New(http.StatusRequestEntityTooLarge, apperr.CodePayloadTooLarge, fmt.Sprintf("Media exceeds %d MiB", maxBytes/1024/1024))
}

func storageChanged() error {
	return apperr.New(http.StatusServiceUnavailable, apperr.CodeStorageUnavailable, "Media storage configuration changed")
}

func storageUnavailable(err error) error {
	return &apperr.Error{
		Status:  http.StatusServiceUnavailable,
		Code:    apperr.CodeStorageUnavailable,
		Message: "Media storage is unavailable",
		Cause:   err,
	}
}

func mediaUnavailable(sessionID, messageRowID string, err error) error {
	// Replace URLs before the log line. The redactor would keep the host, and the attribute
	// name "error" would wipe a string value entirely.
	slog.Debug("Error fetching media message",
		"sessionId", sessionID,
		"messageId", messageRowID,
		"detail", mediaURL.ReplaceAllString(err.Error(), "[media URL]"),
	)
	return apperr.New(http.StatusNotFound, apperr.CodeMediaUnavailable, "Media is no longer available")
}

func warnThumb(sessionID, mediaID string, err error) {
	slog.Warn("Thumbnail generation failed", "err", err, "sessionId", sessionID, "mediaId", mediaID)
}

func readLimited(r io.Reader, max int64) ([]byte, error) {
	if max < 0 {
		max = 0
	}
	limit := max + 1
	if max == math.MaxInt64 {
		limit = max
	}
	body, err := io.ReadAll(io.LimitReader(r, limit))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > max {
		return nil, errStoredTooLarge
	}
	return body, nil
}

func onceRemove(payload Payload) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			if payload.Remove != nil {
				payload.Remove()
				return
			}
			if payload.Path == "" {
				return
			}
			// Temp path from Download. A second remove is success when the file is already gone.
			if err := os.Remove(payload.Path); err != nil && !errors.Is(err, os.ErrNotExist) { //nolint:gosec // G304: temp file from Download, not a request path.
				slog.Warn("remove media temp file", "err", err)
			}
		})
	}
}

// joinRetrieval counts the caller in. It must call leave once, when it no longer needs the file.
func joinRetrieval(ctx context.Context, key string, fetch func(context.Context) (*fileShare, error)) *retrieval {
	retrievalsMu.Lock()
	defer retrievalsMu.Unlock()
	if r := retrievals[key]; r != nil {
		r.callers++
		return r
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	r := &retrieval{key: key, cancel: cancel, done: make(chan struct{}), callers: 1}
	retrievals[key] = r
	go r.run(ctx, fetch)
	return r
}

func (r *retrieval) run(ctx context.Context, fetch func(context.Context) (*fileShare, error)) {
	var share *fileShare
	err := errors.New("retrieve media: ended without a result")
	defer func() {
		// This goroutine is outside the recover of the HTTP server, so a panic would end the process.
		if p := recover(); p != nil {
			slog.Error("Media retrieval panic", "err", p, "trace", string(debug.Stack()))
			share, err = nil, errors.New("retrieve media: panic")
		}
		r.finish(share, err)
	}()
	share, err = fetch(ctx)
}

func (r *retrieval) finish(share *fileShare, err error) {
	retrievalsMu.Lock()
	r.share, r.err = share, err
	r.forget()
	unwanted := r.callers == 0
	retrievalsMu.Unlock()
	r.cancel()
	close(r.done)
	if unwanted {
		share.discard()
	}
}

// leave takes one caller out. The last one ends the download, or removes its temp file.
func (r *retrieval) leave() {
	retrievalsMu.Lock()
	r.callers--
	last := r.callers == 0
	if last {
		// Whoever comes now needs a new retrieval: this one is being canceled.
		r.forget()
	}
	share := r.share
	retrievalsMu.Unlock()
	if !last {
		return
	}
	r.cancel()
	share.discard()
}

// forget needs retrievalsMu. A newer retrieval can have the same key.
func (r *retrieval) forget() {
	if retrievals[r.key] == r {
		delete(retrievals, r.key)
	}
}

func (s *fileShare) discard() {
	if s != nil && s.remove != nil {
		s.remove()
	}
}
