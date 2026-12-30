package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"os"
	"regexp"
	"runtime/debug"
	"slices"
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
	storing      = map[*retrieval]struct{}{} // those whose clients already have the file
)

// maxStoring limits the temp files that wait for a slow storage.
const maxStoring = 16

// storingPlaces has one entry for each file that is being stored.
var storingPlaces = make(chan struct{}, maxStoring)

// storingPlaceTimeout is how long a client waits for its file when there is no place to store it. This is the brake for a
// client that asks for files faster than the storage takes them.
// It is shorter than the time that the requests have when the server stops.
var storingPlaceTimeout = 10 * time.Second

// storingTx limits the database connections that write about files. Each of them can wait for a lock of its
// session for long, as during the deletion of old messages, and would leave no connection for anybody else.
var storingTx = make(chan struct{}, 4)

// retrieval is one stored object or one download, shared by all who ask for it while it is in progress. It belongs to
// no request, because the one that asked first can leave before the others.
type retrieval struct {
	key    string
	cancel context.CancelFunc
	done   chan struct{} // closed when share or err is set
	ended  chan struct{} // closed when the file is stored too

	// Guarded by retrievalsMu. After done, share and err no longer change.
	callers int // who wait for the file or hold it, and the storage
	share   *fileShare
	err     error
}

type fileShare struct {
	size     int64
	mime     *string
	fileName *string
	open     func(context.Context) (Object, error)
	remove   func() // nil for a stored object
	// store saves a copy of a downloaded file. nil when there is nothing to save.
	store func(context.Context)
}

// storeTxTimeout is long for one short transaction, because the retention job can hold the lock of a session.
var storeTxTimeout = 90 * time.Second

// settleTimeout is what a canceled upload has left for each of its last two transactions, so that the process can end.
const settleTimeout = 2 * time.Second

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
		return nil, unlessLeft(ctx, err)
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
	// A retrieval that still stores its file can be older than the deletion of the message.
	if err := m.assertMediaExists(ctx, sessionID, conversationID, mediaID); err != nil {
		r.leave()
		return nil, unlessLeft(ctx, err)
	}
	return &File{Size: r.share.size, MimeType: r.share.mime, FileName: r.share.fileName, open: r.share.open, release: r.leave}, nil
}

func unlessLeft(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return callerLeft(ctx)
	}
	return err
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
		if !keep { // a broken image can end in a panic
			remove()
		}
	}()
	m.saveMissingThumbnailFile(ctx, sessionID, conversationID, row, payload.Path)
	keep = true
	var store func(context.Context)
	if m.Store != nil {
		store = func(ctx context.Context) { m.persist(ctx, sessionID, conversationID, row, payload) }
	}
	path := payload.Path
	return &fileShare{
		store:    store,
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

// persist stores a copy of a downloaded file. A failure is logged and ends up in storage_status: the client gets the
// file in any case. The upload can take minutes, so it holds neither a lock nor a database connection. The row is checked
// after it, under the lock that every deletion takes. If the message is gone by then, so is the copy.
func (m *Service) persist(ctx context.Context, sessionID, conversationID string, row mediaRow, payload Payload) {
	key, err := StorageKey(sessionID, conversationID, row.waMessageID)
	live := true
	if err == nil {
		err = m.storeTx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
			live, err = mediaLive(ctx, tx, sessionID, conversationID, row.id)
			if err != nil || !live {
				return err
			}
			return markPending(ctx, tx, sessionID, conversationID, row)
		})
	}
	if err != nil {
		m.persistFailed(ctx, sessionID, conversationID, row, err)
		return
	}
	if !live {
		return // deleted during the download
	}
	change := chatChange(sessionID, conversationID, row)
	events.PublishChat(change)
	putErr := m.put(ctx, key, row, payload)
	err = m.settle(ctx, sessionID, conversationID, func(ctx context.Context, tx pgx.Tx) error {
		live, err := mediaLive(ctx, tx, sessionID, conversationID, row.id)
		if err != nil {
			return err
		}
		if !live {
			return m.discardCopy(ctx, tx, sessionID, conversationID, row.waMessageID, key)
		}
		if putErr != nil {
			return putErr
		}
		return markReady(ctx, tx, sessionID, conversationID, row, m.Store.Name(), key)
	})
	if err != nil {
		m.persistFailed(ctx, sessionID, conversationID, row, err)
		return
	}
	events.PublishChat(change)
}

func (m *Service) put(ctx context.Context, key string, row mediaRow, payload Payload) error {
	// Same temp file as Open.
	f, err := os.Open(payload.Path) //nolint:gosec // G304: temp file from Download, not a request path.
	if err != nil {
		return fmt.Errorf("open downloaded media: %w", err)
	}
	putErr := m.Store.Put(ctx, key, f, payload.Size, contentType(row.mime))
	if err := f.Close(); putErr == nil && err != nil {
		return fmt.Errorf("close downloaded media: %w", err)
	}
	return putErr
}

// discardCopy keeps the object when the message has come back, as after a new login with history: the key is the same.
func (m *Service) discardCopy(ctx context.Context, q rowQueryer, sessionID, conversationID, waMessageID, key string) error {
	back, err := mediaMessageLive(ctx, q, sessionID, conversationID, waMessageID)
	if err != nil || back {
		return err
	}
	return m.Store.Delete(ctx, key)
}

// persistFailed keeps the row from saying pending until somebody opens the file again.
func (m *Service) persistFailed(ctx context.Context, sessionID, conversationID string, row mediaRow, cause error) {
	if ctx.Err() == nil {
		slog.Error("Media persistence failed", "err", cause, "sessionId", sessionID, "mediaId", row.id)
	}
	ctx, cancel := outlive(ctx)
	defer cancel()
	err := m.storeTx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		return markFailed(ctx, tx, sessionID, conversationID, row)
	})
	if err != nil {
		slog.Error("Media status was not saved", "err", err, "sessionId", sessionID, "mediaId", row.id)
		return
	}
	events.PublishChat(chatChange(sessionID, conversationID, row))
}

// outlive returns a context that ends a moment after ctx.
func outlive(ctx context.Context) (context.Context, context.CancelFunc) {
	after, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() { time.AfterFunc(settleTimeout, cancel) })
	return after, func() {
		stop()
		cancel()
	}
}

// settle also runs after a canceled upload, which can still have left the object. That must not outlive the message.
func (m *Service) settle(ctx context.Context, sessionID, conversationID string, fn func(context.Context, pgx.Tx) error) error {
	ctx, cancel := outlive(ctx)
	defer cancel()
	select {
	case storingTx <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-storingTx }()
	return WithConversationMediaLock(ctx, m.Pool, sessionID, conversationID, fn)
}

// storeTx waits for one of the few connections of storingTx, and then for the lock of the session.
func (m *Service) storeTx(ctx context.Context, sessionID string, fn func(context.Context, pgx.Tx) error) error {
	select {
	case storingTx <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-storingTx }()
	ctx, cancel := context.WithTimeout(ctx, storeTxTimeout)
	defer cancel()
	return m.chatTx(ctx, sessionID, fn)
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
	err := m.storeTx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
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
	r := &retrieval{key: key, cancel: cancel, done: make(chan struct{}), ended: make(chan struct{}), callers: 1}
	retrievals[key] = r
	go r.run(ctx, fetch)
	return r
}

func (r *retrieval) run(ctx context.Context, fetch func(context.Context) (*fileShare, error)) {
	defer close(r.ended)
	delivered := false
	defer func() {
		if !delivered { // t.Fatal in a fake download ends the goroutine
			r.deliver(nil, errors.New("retrieve media: ended without a result"))
		}
	}()
	deliver := func(share *fileShare, err error) {
		delivered = true
		r.deliver(share, err)
	}
	share, err := guard(func() (*fileShare, error) { return fetch(ctx) })
	if err != nil || share.store == nil {
		deliver(share, err)
		return
	}
	stores := r.startStoring(ctx)
	deliver(share, nil)
	if stores {
		_, _ = guard(func() (*fileShare, error) { share.store(ctx); return share, nil })
		r.stopStoring()
	}
}

// guard turns a panic into an error. This goroutine is outside the recover of the HTTP server, so a panic would end the
// process.
func guard(work func() (*fileShare, error)) (share *fileShare, err error) {
	defer func() {
		if p := recover(); p != nil {
			slog.Error("Media retrieval panic", "err", p, "trace", string(debug.Stack()))
			share, err = nil, errors.New("retrieve media: panic")
		}
	}()
	return work()
}

// startStoring counts the storage as one more caller, so that the copy is completed when the clients have left. False
// means that there was no place in time, or that nobody waits for this file any more. The next request tries again.
func (r *retrieval) startStoring(ctx context.Context) bool {
	select {
	case storingPlaces <- struct{}{}:
	case <-ctx.Done():
		return false
	case <-time.After(storingPlaceTimeout):
		slog.Warn("Media was not stored, because the storage is too slow")
		return false
	}
	retrievalsMu.Lock()
	defer retrievalsMu.Unlock()
	if r.callers == 0 {
		<-storingPlaces
		return false
	}
	r.callers++
	storing[r] = struct{}{}
	return true
}

func (r *retrieval) stopStoring() {
	retrievalsMu.Lock()
	delete(storing, r)
	<-storingPlaces
	// Whoever comes now finds the copy, or tries again to make one.
	r.forget()
	retrievalsMu.Unlock()
	r.leave()
}

// StopStoring gives the files that are being stored some time to end, and then cancels them, which takes up to the same
// time again. For the end of the process, after the last request.
func StopStoring(grace time.Duration) {
	retrievalsMu.Lock()
	open := slices.Collect(maps.Keys(storing))
	retrievalsMu.Unlock()
	all := make(chan struct{})
	go func() {
		defer close(all)
		for _, r := range open {
			<-r.ended
		}
	}()
	select {
	case <-all:
		return
	case <-time.After(grace):
	}
	for _, r := range open {
		r.cancel()
	}
	select {
	case <-all:
	case <-time.After(grace):
		slog.Warn("Media storage did not stop in time")
	}
}

func (r *retrieval) deliver(share *fileShare, err error) {
	retrievalsMu.Lock()
	r.share, r.err = share, err
	_, stores := storing[r]
	if !stores {
		r.forget()
	}
	unwanted := r.callers == 0
	retrievalsMu.Unlock()
	if !stores {
		r.cancel()
	}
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
