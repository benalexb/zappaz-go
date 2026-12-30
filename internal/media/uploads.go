package media

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/google/uuid"
)

// UploadSource comes before the id of an upload in the source of a send tool.
const UploadSource = "upload:"

const (
	uploadTTL = 10 * time.Minute
	// Both limits keep an agent in a loop from filling the disk.
	uploadsPerSession = 10
	uploadsMaxFiles   = 20 // all sessions together, in files of the largest size
	// uploadTokenPrefix lets the log sanitizer recognize a token, also in the path of a request.
	uploadTokenPrefix = "zappaz_"
)

const (
	msgUploadLink = "This upload link does not exist, was already used, or has expired. Create a new one with create_media_upload"
	msgUploadID   = "This upload does not exist, was already sent, or has expired. Create a new one with create_media_upload"
)

// Uploads holds the files that agents upload for one send. They never enter the media store.
// The links live in memory, because the bytes are on the disk of this server and are of no use to another one.
type Uploads struct {
	maxFile int64
	mu      sync.Mutex
	items   map[string]*upload // by id
}

type upload struct {
	id        string
	sessionID string
	token     string
	kind      string
	size      int64 // announced, then the real one
	expiresAt time.Time
	busy      bool     // a request is writing or sending the file
	file      *os.File // nil until the whole file has arrived
}

// UploadLink is what the caller needs to upload a file and to send it. Whoever has the token can upload.
type UploadLink struct {
	ID        string
	Token     string
	ExpiresAt time.Time
}

// NewUploads takes the size limit of one file.
func NewUploads(maxFile int64) *Uploads {
	return &Uploads{maxFile: maxFile, items: map[string]*upload{}}
}

// Create reserves the space for one file of at most size bytes. kind is image, video, audio or document.
func (u *Uploads) Create(sessionID, kind string, size int64) (UploadLink, error) {
	if size > u.maxFile {
		return UploadLink{}, uploadTooLarge(u.maxFile)
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return UploadLink{}, fmt.Errorf("upload id: %w", err)
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return UploadLink{}, fmt.Errorf("upload token: %w", err)
	}
	item := &upload{
		id: id.String(), sessionID: sessionID, kind: kind, size: size, expiresAt: clock.Now().Add(uploadTTL),
		token: uploadTokenPrefix + base64.RawURLEncoding.EncodeToString(secret[:]),
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.removeExpired()
	open, reserved := 0, size
	for _, other := range u.items {
		reserved += other.size
		if other.sessionID == sessionID {
			open++
		}
	}
	if open >= uploadsPerSession {
		return UploadLink{}, apperr.RateLimited("Too many uploads are waiting to be sent. Send them, or wait up to 10 minutes until they expire")
	}
	if reserved > uploadsMaxFiles*u.maxFile {
		return UploadLink{}, apperr.RateLimited("The space for uploads is full. Try again in a few minutes")
	}
	u.items[item.id] = item
	return UploadLink{ID: item.id, Token: item.token, ExpiresAt: item.expiresAt}, nil
}

// Receive stores the one file of a link, and returns its type and size. A refused or broken upload leaves the link
// usable. length is -1 when the client did not say it. An error of body is returned as it is, wrapped.
func (u *Uploads) Receive(token string, length int64, body io.Reader) (string, int64, error) {
	item := u.claimLink(token)
	if item == nil {
		return "", 0, apperr.NotFound(msgUploadLink)
	}
	var stored *os.File
	size := item.size
	defer func() { u.release(item, stored, size) }()
	if length > item.size {
		return "", 0, uploadTooLarge(item.size)
	}
	file, err := unnamedTemp()
	if err != nil {
		return "", 0, err
	}
	defer func() {
		if stored == nil {
			_ = file.Close()
		}
	}()
	written, err := io.Copy(file, io.LimitReader(body, item.size+1))
	if err != nil {
		return "", 0, fmt.Errorf("store upload: %w", err)
	}
	if written > item.size {
		return "", 0, uploadTooLarge(item.size)
	}
	if written == 0 {
		return "", 0, apperr.BadRequest("The file is empty. Send it as the body of the PUT request")
	}
	mimeType := SniffFile(file)
	if !uploadFits(item.kind, mimeType) {
		return "", 0, apperr.New(http.StatusUnsupportedMediaType, apperr.CodeUnsupportedMediaType,
			fmt.Sprintf("The content of the file is %s, and the link is for kind %s", mimeType, item.kind))
	}
	if !item.expiresAt.After(clock.Now()) {
		return "", 0, apperr.NotFound(msgUploadLink)
	}
	stored, size = file, written
	return mimeType, size, nil
}

// Take returns the file for one send. The caller must call done: after a send the upload is gone, and after a failed
// one it can be taken again until it expires.
func (u *Uploads) Take(sessionID, id, kind string) (data []byte, done func(sent bool), err error) {
	item, err := u.claimFile(sessionID, id, kind)
	if err != nil {
		return nil, nil, err
	}
	done = func(sent bool) {
		u.mu.Lock()
		defer u.mu.Unlock()
		item.busy = false
		if sent {
			u.remove(item)
		}
	}
	data = make([]byte, item.size)
	if _, err := item.file.ReadAt(data, 0); err != nil {
		done(false)
		return nil, nil, fmt.Errorf("read upload: %w", err)
	}
	return data, done, nil
}

func (u *Uploads) claimFile(sessionID, id, kind string) (*upload, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	item := u.items[id]
	switch {
	// An upload of another session gets the same answer as one that does not exist.
	case item == nil || item.sessionID != sessionID || !item.expiresAt.After(clock.Now()):
		return nil, apperr.NotFound(msgUploadID)
	case item.file == nil:
		return nil, apperr.BadRequest("Nothing was uploaded yet. Send the file with PUT to uploadUrl first")
	case item.kind != kind:
		return nil, apperr.BadRequest(fmt.Sprintf("This upload was created with kind %s, and this tool sends kind %s", item.kind, kind))
	case item.busy:
		return nil, apperr.Conflict("This upload is being sent by another call")
	}
	item.busy = true
	return item, nil
}

// RemoveExpired deletes the uploads that were not sent in time, and returns how many.
func (u *Uploads) RemoveExpired() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.removeExpired()
}

// removeExpired leaves a busy upload to the next run, because a request still uses its file.
func (u *Uploads) removeExpired() int {
	now, removed := clock.Now(), 0
	for _, item := range u.items {
		if !item.busy && !item.expiresAt.After(now) {
			u.remove(item)
			removed++
		}
	}
	return removed
}

func (u *Uploads) remove(item *upload) {
	if item.file != nil {
		_ = item.file.Close()
		item.file = nil
	}
	delete(u.items, item.id)
}

// claimLink returns nil when the token gives no right to upload now.
func (u *Uploads) claimLink(token string) *upload {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, item := range u.items {
		if subtle.ConstantTimeCompare([]byte(item.token), []byte(token)) != 1 {
			continue
		}
		if item.busy || item.file != nil || !item.expiresAt.After(clock.Now()) {
			return nil
		}
		item.busy = true
		return item
	}
	return nil
}

// release ends an upload. file is nil when nothing was stored.
func (u *Uploads) release(item *upload, file *os.File, size int64) {
	u.mu.Lock()
	defer u.mu.Unlock()
	item.busy, item.file, item.size = false, file, size
}

// unnamedTemp removes the name of the file at once. The bytes live until the file is closed, so a crash leaves nothing.
func unnamedTemp() (*os.File, error) {
	file, err := os.CreateTemp("", "zappaz-upload-*")
	if err != nil {
		return nil, fmt.Errorf("create upload file: %w", err)
	}
	if err := os.Remove(file.Name()); err != nil {
		return nil, errors.Join(fmt.Errorf("unlink upload file: %w", err), file.Close())
	}
	return file, nil
}

// uploadFits compares the bytes with the kind. A document can be anything.
func uploadFits(kind, mimeType string) bool {
	if kind == "document" {
		return true
	}
	// The first bytes of these containers do not tell a video from sound alone.
	switch mimeType {
	case "application/ogg", "video/mp4", "video/webm", "video/3gpp":
		if kind == "audio" {
			return true
		}
	case "audio/mp4":
		if kind == "video" {
			return true
		}
	}
	return strings.HasPrefix(mimeType, kind+"/")
}

func uploadTooLarge(limit int64) error {
	return apperr.New(http.StatusRequestEntityTooLarge, apperr.CodePayloadTooLarge, fmt.Sprintf("The file is larger than %d bytes", limit))
}
