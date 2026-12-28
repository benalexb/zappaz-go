package wa

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/limits"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waMmsRetry"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

const (
	mediaRetryWait = 30 * time.Second
)

// errMediaTooLarge is the write-cap failure. It is mapped to 413 and is not a CDN expiry.
var errMediaTooLarge = errors.New("media exceeds size limit")

// DownloadResult is a temp file the caller owns. Remove deletes it and can be called more than once.
type DownloadResult struct {
	Path   string
	Size   int64
	MIME   string
	Remove func()
}

// mediaDownloader is the whatsmeow download surface. It stays off Client so connect-only fakes do not stub it.
type mediaDownloader interface {
	DownloadToFile(ctx context.Context, msg whatsmeow.DownloadableMessage, file whatsmeow.File) error
	SendMediaRetryReceipt(ctx context.Context, message *types.MessageInfo, mediaKey []byte) error
}

// rawPersister stores a re-encoded envelope. Sinks that do not implement it still allow the retry download.
type rawPersister interface {
	PersistRaw(ctx context.Context, sessionID string, key normalize.Key, raw []byte) error
}

// Download fetches one media payload into a temp file.
// maxBytes is the caller's cap: a declared FileLength and every write are checked against it.
func (e *Engine) Download(ctx context.Context, sessionID string, env *normalize.Envelope, maxBytes int64) (*DownloadResult, error) {
	slot, err := e.downloadSlot(sessionID)
	if err != nil {
		return nil, err
	}
	part, ok := mediaPartFrom(env)
	if !ok {
		return nil, mediaGone(nil)
	}
	// Old messages can come without a path. The phone then uploads the file again, as for a path that has expired.
	missing := part.directPath() == "" && len(part.mediaKey()) > 0
	if !missing && !validDirectPath(part.directPath()) {
		return nil, mediaGone(nil)
	}
	if part.over(maxBytes) {
		return nil, payloadTooLarge(maxBytes)
	}
	if missing {
		// The phone can take 30 seconds, so this comes before the slot, which all sessions share.
		if err := e.refreshMedia(ctx, slot, sessionID, env, part); err != nil {
			return nil, err
		}
	}
	release, ok := limits.TryMedia()
	if !ok {
		return nil, apperr.RateLimited("Resource capacity exceeded; retry later")
	}
	defer release()
	return e.fetch(ctx, slot, sessionID, env, part, maxBytes, !missing)
}

type downloadSlot struct {
	rt  *Runtime
	cli mediaDownloader
}

func (e *Engine) downloadSlot(sessionID string) (downloadSlot, error) {
	rt := e.runtime(sessionID)
	if rt == nil {
		return downloadSlot{}, disconnected(nil)
	}
	rt.mu.Lock()
	cli := rt.client
	open := rt.status == "open"
	rt.mu.Unlock()
	down, ok := cli.(mediaDownloader)
	if !open || cli == nil || !ok {
		return downloadSlot{}, disconnected(nil)
	}
	return downloadSlot{rt: rt, cli: down}, nil
}

func (e *Engine) fetch(ctx context.Context, slot downloadSlot, sessionID string, env *normalize.Envelope, part mediaPart, maxBytes int64, retry bool) (*DownloadResult, error) {
	result, err := saveDownload(ctx, slot.cli, part, maxBytes)
	if err == nil {
		return result, nil
	}
	if errors.Is(err, errMediaTooLarge) {
		return nil, payloadTooLarge(maxBytes)
	}
	if !mediaExpired(err) {
		return nil, fmt.Errorf("download media: %w", err)
	}
	if !retry {
		return nil, mediaGone(err)
	}
	if err := e.refreshMedia(ctx, slot, sessionID, env, part); err != nil {
		return nil, err
	}
	return e.fetch(ctx, slot, sessionID, env, part, maxBytes, false)
}

func (e *Engine) refreshMedia(ctx context.Context, slot downloadSlot, sessionID string, env *normalize.Envelope, part mediaPart) error {
	key := env.Key()
	// Register first: the phone can answer before SendMediaRetryReceipt returns.
	ch, cancel := slot.rt.armMediaRetry(key.ID)
	defer cancel()
	info, err := retryInfo(key)
	if err != nil {
		return err
	}
	if info.IsGroup && info.IsFromMe && info.Sender.IsEmpty() {
		if own, err := types.ParseJID(slot.rt.ownJID()); err == nil {
			info.Sender = own.ToNonAD() // an empty participant would be sent otherwise
		}
	}
	if err := slot.cli.SendMediaRetryReceipt(ctx, info, part.mediaKey()); err != nil {
		return fmt.Errorf("send media retry receipt: %w", err)
	}
	evt, err := waitMediaRetry(ctx, ch)
	if err != nil {
		return err
	}
	notif, err := whatsmeow.DecryptMediaRetryNotification(evt, part.mediaKey())
	if err != nil {
		return mediaGone(err)
	}
	path := notif.GetDirectPath()
	if notif.GetResult() != waMmsRetry.MediaRetryNotification_SUCCESS || path == "" || !validDirectPath(path) {
		return mediaGone(nil)
	}
	part.setDirectPath(path)
	if err := e.storeRetryPath(ctx, sessionID, env); err != nil {
		return err
	}
	return nil
}

func (e *Engine) storeRetryPath(ctx context.Context, sessionID string, env *normalize.Envelope) error {
	raw, err := normalize.EncodeRaw(env)
	if err != nil {
		return fmt.Errorf("encode media retry path: %w", err)
	}
	store, ok := e.sink.(rawPersister)
	if e.sink == nil || !ok {
		slog.Warn("media retry path was not stored", "sessionId", sessionID)
		return nil
	}
	if err := store.PersistRaw(ctx, sessionID, env.Key(), raw); err != nil {
		return fmt.Errorf("store media retry path: %w", err)
	}
	return nil
}

func waitMediaRetry(ctx context.Context, ch <-chan *events.MediaRetry) (*events.MediaRetry, error) {
	timer := time.NewTimer(mediaRetryWait)
	defer timer.Stop()
	select {
	case evt := <-ch:
		if evt == nil {
			return nil, mediaGone(nil)
		}
		return evt, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("wait for media retry: %w", ctx.Err())
	case <-timer.C:
		return nil, mediaGone(nil)
	}
}

func retryInfo(key normalize.Key) (*types.MessageInfo, error) {
	chat, err := types.ParseJID(key.RemoteJID)
	if err != nil {
		return nil, fmt.Errorf("parse media chat: %w", err)
	}
	info := &types.MessageInfo{
		MessageSource: types.MessageSource{
			Chat:     chat,
			IsFromMe: key.FromMe,
			IsGroup:  jidutil.IsGroup(key.RemoteJID),
		},
		ID: key.ID,
	}
	if key.Participant == "" {
		return info, nil
	}
	sender, err := types.ParseJID(key.Participant)
	if err != nil {
		return nil, fmt.Errorf("parse media sender: %w", err)
	}
	info.Sender = sender
	// A participant is only sent on the receipt when the chat is marked as a group.
	info.IsGroup = true
	return info, nil
}

func saveDownload(ctx context.Context, cli mediaDownloader, part mediaPart, maxBytes int64) (*DownloadResult, error) {
	f, err := os.CreateTemp(os.TempDir(), "zappaz-media-*")
	if err != nil {
		return nil, fmt.Errorf("create media temp file: %w", err)
	}
	path := f.Name()
	remove := removeTemp(path)
	closed, done := false, false
	defer func() {
		if !closed {
			_ = f.Close()
		}
		if !done {
			remove()
		}
	}()
	if err := cli.DownloadToFile(ctx, part.download, &limitedFile{f: f, max: maxBytes}); err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat media temp file: %w", err)
	}
	kind, err := mediaMIME(part.mime, f)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		closed = true
		return nil, fmt.Errorf("close media temp file: %w", err)
	}
	closed, done = true, true
	return &DownloadResult{Path: path, Size: info.Size(), MIME: kind, Remove: remove}, nil
}

func mediaMIME(declared string, f *os.File) (string, error) {
	if kind := stripMIME(declared); kind != "" {
		return kind, nil
	}
	return media.SniffFile(f), nil
}

func stripMIME(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	mediaType, _, err := mime.ParseMediaType(raw)
	if err == nil && mediaType != "" {
		return mediaType
	}
	head, _, _ := strings.Cut(raw, ";")
	return strings.TrimSpace(head)
}

func removeTemp(path string) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			// A second call is success. Cleanup must not replace the download error.
			_ = os.Remove(path)
		})
	}
}

// limitedFile counts bytes because whatsmeow type-asserts *os.File and would preallocate past the cap.
type limitedFile struct {
	f   *os.File
	max int64
}

func (f *limitedFile) Read(p []byte) (int, error)                { return f.f.Read(p) }
func (f *limitedFile) ReadAt(p []byte, off int64) (int, error)   { return f.f.ReadAt(p, off) }
func (f *limitedFile) Seek(off int64, whence int) (int64, error) { return f.f.Seek(off, whence) }
func (f *limitedFile) Stat() (os.FileInfo, error)                { return f.f.Stat() }

func (f *limitedFile) Write(p []byte) (int, error) {
	off, err := f.f.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, err
	}
	if err := f.allow(off, int64(len(p))); err != nil {
		return 0, err
	}
	return f.f.Write(p)
}

func (f *limitedFile) WriteAt(p []byte, off int64) (int, error) {
	if err := f.allow(off, int64(len(p))); err != nil {
		return 0, err
	}
	return f.f.WriteAt(p, off)
}

func (f *limitedFile) Truncate(size int64) error {
	if size < 0 || size > f.max {
		return errMediaTooLarge
	}
	return f.f.Truncate(size)
}

func (f *limitedFile) allow(off, n int64) error {
	if n < 0 || off < 0 || f.max < 0 || off > f.max || n > f.max-off {
		return errMediaTooLarge
	}
	return nil
}

func mediaExpired(err error) bool {
	return errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith403) ||
		errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith404) ||
		errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith410)
}

func mediaGone(cause error) error {
	err := apperr.New(http.StatusNotFound, apperr.CodeMediaUnavailable, "Media is no longer available")
	err.Cause = cause
	return err
}

func payloadTooLarge(maxBytes int64) error {
	return apperr.New(http.StatusRequestEntityTooLarge, apperr.CodePayloadTooLarge, fmt.Sprintf("Media exceeds %d MiB", maxBytes/(1024*1024)))
}

// validDirectPath rejects a directPath that would change the CDN host.
// whatsmeow joins the host and the raw path, so "@attacker.example/..." selects another host.
func validDirectPath(directPath string) bool {
	parsed, err := url.Parse("https://media.invalid" + directPath)
	if err != nil || parsed.Host != "media.invalid" || parsed.User != nil || !strings.HasPrefix(parsed.Path, "/") {
		return false
	}
	return true
}

type mediaPart struct {
	download whatsmeow.DownloadableMessage
	stored   whatsmeow.DownloadableMessage
	length   *uint64
	mime     string
}

func (p mediaPart) directPath() string { return p.download.GetDirectPath() }

func (p mediaPart) mediaKey() []byte { return p.download.GetMediaKey() }

func (p mediaPart) over(max int64) bool {
	if p.length == nil {
		return false
	}
	if max < 0 {
		return true
	}
	return *p.length > uint64(max)
}

func (p mediaPart) setDirectPath(path string) {
	assignDirectPath(p.download, path)
	if p.stored != nil && p.stored != p.download {
		assignDirectPath(p.stored, path)
	}
}

func mediaPartFrom(env *normalize.Envelope) (mediaPart, bool) {
	if env == nil || env.Info == nil {
		return mediaPart{}, false
	}
	download := topDownloadable(normalize.InteractiveContent(env.Info.Message))
	if download == nil {
		return mediaPart{}, false
	}
	stored := storedDownloadable(env.Info.Message)
	if stored == nil {
		stored = download
	}
	return mediaPart{download: download, stored: stored, length: fileLength(download), mime: mimeField(download)}, true
}

func topDownloadable(msg *waE2E.Message) whatsmeow.DownloadableMessage {
	if msg == nil {
		return nil
	}
	switch {
	case msg.ImageMessage != nil:
		return msg.ImageMessage
	case msg.VideoMessage != nil:
		return msg.VideoMessage
	case msg.AudioMessage != nil:
		return msg.AudioMessage
	case msg.DocumentMessage != nil:
		return msg.DocumentMessage
	case msg.StickerMessage != nil:
		return msg.StickerMessage
	default:
		return nil
	}
}

// storedDownloadable is the pointer inside the envelope. Interactive video is cloned by InteractiveContent, so the clone is not enough to persist.
func storedDownloadable(root *waE2E.Message) whatsmeow.DownloadableMessage {
	msg := normalize.NormalizeContent(root)
	if msg == nil {
		return nil
	}
	if download := topDownloadable(msg); download != nil {
		return download
	}
	if hydrated := msg.GetTemplateMessage().GetHydratedFourRowTemplate(); hydrated != nil {
		return headerTrio(hydrated.GetImageMessage(), hydrated.GetVideoMessage(), hydrated.GetDocumentMessage())
	}
	if header := liveInteractiveHeader(msg); header != nil {
		return headerTrio(header.GetImageMessage(), header.GetVideoMessage(), header.GetDocumentMessage())
	}
	if msg.ButtonsMessage != nil {
		button := msg.ButtonsMessage
		return headerTrio(button.GetImageMessage(), button.GetVideoMessage(), button.GetDocumentMessage())
	}
	return nil
}

func liveInteractiveHeader(msg *waE2E.Message) *waE2E.InteractiveMessage_Header {
	if msg.GetTemplateMessage().GetInteractiveMessageTemplate() != nil {
		return msg.GetTemplateMessage().GetInteractiveMessageTemplate().GetHeader()
	}
	if msg.InteractiveMessage != nil {
		return msg.InteractiveMessage.Header
	}
	return nil
}

func headerTrio(image *waE2E.ImageMessage, video *waE2E.VideoMessage, document *waE2E.DocumentMessage) whatsmeow.DownloadableMessage {
	if image != nil {
		return image
	}
	if video != nil {
		return video
	}
	if document != nil {
		return document
	}
	return nil
}

func assignDirectPath(msg whatsmeow.DownloadableMessage, path string) {
	switch m := msg.(type) {
	case *waE2E.ImageMessage:
		m.DirectPath = proto.String(path)
	case *waE2E.VideoMessage:
		m.DirectPath = proto.String(path)
	case *waE2E.AudioMessage:
		m.DirectPath = proto.String(path)
	case *waE2E.DocumentMessage:
		m.DirectPath = proto.String(path)
	case *waE2E.StickerMessage:
		m.DirectPath = proto.String(path)
	}
}

func fileLength(msg whatsmeow.DownloadableMessage) *uint64 {
	switch m := msg.(type) {
	case *waE2E.ImageMessage:
		return m.FileLength
	case *waE2E.VideoMessage:
		return m.FileLength
	case *waE2E.AudioMessage:
		return m.FileLength
	case *waE2E.DocumentMessage:
		return m.FileLength
	case *waE2E.StickerMessage:
		return m.FileLength
	default:
		return nil
	}
}

func mimeField(msg whatsmeow.DownloadableMessage) string {
	switch m := msg.(type) {
	case *waE2E.ImageMessage:
		return m.GetMimetype()
	case *waE2E.VideoMessage:
		return m.GetMimetype()
	case *waE2E.AudioMessage:
		return m.GetMimetype()
	case *waE2E.DocumentMessage:
		return m.GetMimetype()
	case *waE2E.StickerMessage:
		return m.GetMimetype()
	default:
		return ""
	}
}

// mediaRetries sits beside Runtime. Delivery must stay non-blocking and off the connection mutex.
var mediaRetries = struct {
	mu sync.Mutex
	by map[*Runtime]map[string]chan *events.MediaRetry
}{by: map[*Runtime]map[string]chan *events.MediaRetry{}}

func (rt *Runtime) armMediaRetry(id string) (<-chan *events.MediaRetry, func()) {
	ch := make(chan *events.MediaRetry, 1)
	mediaRetries.mu.Lock()
	slots := mediaRetries.by[rt]
	if slots == nil {
		slots = map[string]chan *events.MediaRetry{}
		mediaRetries.by[rt] = slots
	}
	slots[id] = ch
	mediaRetries.mu.Unlock()
	var once sync.Once
	cancel := func() {
		once.Do(func() {
			mediaRetries.mu.Lock()
			slots := mediaRetries.by[rt]
			if slots[id] == ch {
				delete(slots, id)
			}
			if len(slots) == 0 {
				delete(mediaRetries.by, rt)
			}
			mediaRetries.mu.Unlock()
		})
	}
	return ch, cancel
}

func (rt *Runtime) deliverMediaRetry(evt *events.MediaRetry) {
	if evt == nil {
		return
	}
	mediaRetries.mu.Lock()
	ch := mediaRetries.by[rt][evt.MessageID]
	mediaRetries.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- evt:
	default:
	}
}
