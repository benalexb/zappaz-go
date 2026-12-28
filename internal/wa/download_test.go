package wa

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/limits"
	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

const testMediaKey = "0123456789abcdef0123456789abcdef"

var pngSig = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

func TestDownloadNoMedia(t *testing.T) {
	cli := newDL()
	eng := sendEngine(t, "open", cli, nil, nil, nil)
	if _, err := eng.Download(t.Context(), "s", nil, 1<<20); !isMediaGone(err) || len(cli.calls()) != 0 {
		t.Fatal(err, cli.calls())
	}
	env := downloadEnv("text", "/v/ok", "text/plain", false, nil)
	if _, err := eng.Download(t.Context(), "s", env, 1<<20); !isMediaGone(err) || len(cli.calls()) != 0 {
		t.Fatal(err)
	}
}

func TestDownloadRejectsEvilDirectPath(t *testing.T) {
	cli := newDL()
	eng := sendEngine(t, "open", cli, nil, nil, nil)
	env := downloadEnv("image", "@evil.example/x", "image/png", false, nil)
	if _, err := eng.Download(t.Context(), "s", env, 1<<20); !isMediaGone(err) || len(cli.calls()) != 0 {
		t.Fatal(err, cli.calls())
	}
}

func TestDownloadDirectPath(t *testing.T) {
	for _, kind := range []string{"image", "video", "audio", "document", "sticker"} {
		t.Run(kind, func(t *testing.T) {
			cli := newDL()
			eng := sendEngine(t, "open", cli, nil, nil, nil)
			env := downloadEnv(kind, "/v/ok", "image/png; charset=binary", false, nil)
			res, err := eng.Download(t.Context(), "s", env, 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			if calls := cli.calls(); len(calls) != 1 || calls[0] != "/v/ok" {
				t.Fatal(calls)
			}
			if res.MIME != "image/png" || res.Size != int64(len(pngSig)) {
				t.Fatalf("mime %s size %d", res.MIME, res.Size)
			}
			if filepath.Dir(res.Path) != filepath.Clean(os.TempDir()) || !strings.HasPrefix(filepath.Base(res.Path), "zappaz-media-") {
				t.Fatal(res.Path)
			}
			body, err := os.ReadFile(res.Path)
			if err != nil || !bytes.Equal(body, pngSig) {
				t.Fatal(err, body)
			}
			res.Remove()
			if _, err := os.Stat(res.Path); !os.IsNotExist(err) {
				t.Fatal(err)
			}
			res.Remove()
			releases := fillMediaSlots(t)
			if len(releases) != 4 {
				t.Fatalf("slots %d", len(releases))
			}
		})
	}
}

func TestDownloadSniff(t *testing.T) {
	cli := newDL()
	eng := sendEngine(t, "open", cli, nil, nil, nil)
	env := downloadEnv("image", "/v/ok", "", false, nil)
	res, err := eng.Download(t.Context(), "s", env, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(res.Remove)
	if res.MIME != "image/png" {
		t.Fatal(res.MIME)
	}
}

func TestDownloadFileLength(t *testing.T) {
	cli := newDL()
	eng := sendEngine(t, "open", cli, nil, nil, nil)
	length := uint64(2 << 20)
	env := downloadEnv("image", "/v/ok", "image/png", false, &length)
	_, err := eng.Download(t.Context(), "s", env, 1<<20)
	if !isCode(err, http.StatusRequestEntityTooLarge, apperr.CodePayloadTooLarge, "Media exceeds 1 MiB") || len(cli.calls()) != 0 {
		t.Fatal(err, cli.calls())
	}
}

func TestDownloadWriteLimit(t *testing.T) {
	cli := newDL()
	cli.flood = 1<<20 + 1
	eng := sendEngine(t, "open", cli, nil, nil, nil)
	env := downloadEnv("image", "/v/ok", "image/png", false, nil)
	_, err := eng.Download(t.Context(), "s", env, 1<<20)
	if !isCode(err, http.StatusRequestEntityTooLarge, apperr.CodePayloadTooLarge, "Media exceeds 1 MiB") {
		t.Fatal(err)
	}
	files := cli.files()
	if len(cli.calls()) != 1 || len(files) != 1 {
		t.Fatal(cli.calls(), files)
	}
	if _, statErr := os.Stat(files[0]); !os.IsNotExist(statErr) {
		t.Fatal(statErr)
	}
}

func TestDownloadOtherError(t *testing.T) {
	cli := newDL()
	boom := errors.New("boom")
	cli.errFor["/v/ok"] = boom
	eng := sendEngine(t, "open", cli, nil, nil, nil)
	env := downloadEnv("image", "/v/ok", "image/png", false, nil)
	_, err := eng.Download(t.Context(), "s", env, 1<<20)
	if !errors.Is(err, boom) || cli.receipts() != 0 {
		t.Fatal(err, cli.receipts())
	}
	files := cli.files()
	if len(files) != 1 {
		t.Fatal(files)
	}
	if _, statErr := os.Stat(files[0]); !os.IsNotExist(statErr) {
		t.Fatal(statErr)
	}
}

func TestDownloadSemaphore(t *testing.T) {
	releases := fillMediaSlots(t)
	if len(releases) < 4 {
		t.Fatalf("filled %d", len(releases))
	}
	cli := newDL()
	eng := sendEngine(t, "open", cli, nil, nil, nil)
	env := downloadEnv("image", "/v/ok", "image/png", false, nil)
	_, err := eng.Download(t.Context(), "s", env, 1<<20)
	if !isCode(err, http.StatusTooManyRequests, apperr.CodeRateLimited, "Resource capacity exceeded; retry later") || len(cli.calls()) != 0 {
		t.Fatal(err, cli.calls())
	}
}

func TestDownloadRetryPersistsPath(t *testing.T) {
	cli := newDL()
	cli.errFor["/v/old"] = whatsmeow.ErrMediaDownloadFailedWith404
	cli.onReceipt = func() { cli.emitRetry(t, "m1", "/v/new") }
	sink := &rawSink{}
	eng := connectDownloader(t, cli, sink)
	env := downloadEnv("image", "/v/old", "image/jpeg", true, nil)
	res, err := eng.Download(t.Context(), "s", env, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(res.Remove)
	if calls := cli.calls(); len(calls) != 2 || calls[0] != "/v/old" || calls[1] != "/v/new" || cli.receipts() != 1 {
		t.Fatal(calls, cli.receipts())
	}
	info, key := cli.receipt()
	if info.ID != "m1" || !info.IsFromMe || info.IsGroup || !info.Sender.IsEmpty() || info.Chat.String() != downloadRemote() || !bytes.Equal(key, []byte(testMediaKey)) {
		t.Fatalf("%+v %q", info, key)
	}
	if len(sink.got) != 1 || sink.got[0].sessionID != "s" || sink.got[0].key.ID != "m1" || !sink.got[0].key.FromMe {
		t.Fatal(sink.got)
	}
	decoded, err := normalize.DecodeRaw(sink.got[0].raw)
	if err != nil || decoded.Info.GetMessage().GetImageMessage().GetDirectPath() != "/v/new" {
		t.Fatal(err, decoded)
	}
	if env.Info.GetMessage().GetImageMessage().GetDirectPath() != "/v/new" {
		t.Fatal(env.Info.GetMessage().GetImageMessage().GetDirectPath())
	}
}

// An old message can come without a path. The phone is asked for one, once.
func TestDownloadWithoutPath(t *testing.T) {
	for name, gone := range map[string]bool{"found": false, "gone": true} {
		t.Run(name, func(t *testing.T) {
			cli := newDL()
			if gone {
				cli.errFor["/v/new"] = whatsmeow.ErrMediaDownloadFailedWith404
			}
			cli.onReceipt = func() { cli.emitRetry(t, "m1", "/v/new") }
			sink := &rawSink{}
			eng := connectDownloader(t, cli, sink)
			res, err := eng.Download(t.Context(), "s", downloadEnv("image", "", "image/jpeg", true, nil), 1<<20)
			if res != nil {
				t.Cleanup(res.Remove)
			}
			if gone != isMediaGone(err) || !gone && err != nil {
				t.Error(err)
			}
			if calls := cli.calls(); len(calls) != 1 || calls[0] != "/v/new" || cli.receipts() != 1 || len(sink.got) != 1 {
				t.Error(calls, cli.receipts(), sink.got)
			}
		})
	}
	cli := newDL()
	env := downloadEnv("image", "", "image/jpeg", true, nil)
	env.Info.Message.ImageMessage.MediaKey = nil
	if _, err := connectDownloader(t, cli, &rawSink{}).Download(t.Context(), "s", env, 1<<20); !isMediaGone(err) || cli.receipts() != 0 {
		t.Error("without a key:", err, cli.receipts())
	}
}

// The request for our own attachment in a group names us as the sender.
func TestDownloadRetryOfOwnGroupMedia(t *testing.T) {
	cli := newDL()
	cli.onReceipt = func() { cli.emitRetry(t, "m1", "/v/new") }
	eng := connectDownloader(t, cli, &rawSink{})
	rt := eng.runtime("s")
	rt.mu.Lock()
	rt.jid = "5511999990000:3@s.whatsapp.net"
	rt.mu.Unlock()
	env := downloadEnv("image", "", "image/jpeg", true, nil)
	env.Info.Key.RemoteJID = proto.String("120363000000000001@g.us")
	res, err := eng.Download(t.Context(), "s", env, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(res.Remove)
	if info, _ := cli.receipt(); info.Sender != types.NewJID("5511999990000", types.DefaultUserServer) {
		t.Errorf("sender %q", info.Sender)
	}
}

func TestDownloadRetryUpdatesStoredVideo(t *testing.T) {
	cli := newDL()
	cli.errFor["/v/old"] = whatsmeow.ErrMediaDownloadFailedWith410
	cli.onReceipt = func() { cli.emitRetry(t, "m1", "/v/new") }
	sink := &rawSink{}
	eng := connectDownloader(t, cli, sink)
	video := &waE2E.VideoMessage{DirectPath: proto.String("/v/old"), MediaKey: []byte(testMediaKey), Mimetype: proto.String("video/mp4")}
	env := &normalize.Envelope{Info: waWebInfo("m1", true, &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{
		Header: &waE2E.InteractiveMessage_Header{Media: &waE2E.InteractiveMessage_Header_VideoMessage{VideoMessage: video}},
	}})}
	res, err := eng.Download(t.Context(), "s", env, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(res.Remove)
	if video.GetDirectPath() != "/v/new" {
		t.Fatal(video.GetDirectPath())
	}
	decoded, err := normalize.DecodeRaw(sink.got[0].raw)
	if err != nil || decoded.Info.GetMessage().GetInteractiveMessage().GetHeader().GetVideoMessage().GetDirectPath() != "/v/new" {
		t.Fatal(err)
	}
	if calls := cli.calls(); len(calls) != 2 || calls[1] != "/v/new" || cli.receipts() != 1 {
		t.Fatal(calls, cli.receipts())
	}
}

func TestDownloadRetryExpiresAgain(t *testing.T) {
	cli := newDL()
	cli.errFor["/v/old"] = whatsmeow.ErrMediaDownloadFailedWith404
	cli.errFor["/v/new"] = whatsmeow.ErrMediaDownloadFailedWith410
	cli.onReceipt = func() { cli.emitRetry(t, "m1", "/v/new") }
	sink := &rawSink{}
	eng := connectDownloader(t, cli, sink)
	env := downloadEnv("image", "/v/old", "image/jpeg", true, nil)
	_, err := eng.Download(t.Context(), "s", env, 1<<20)
	if !isMediaGone(err) || cli.receipts() != 1 {
		t.Fatal(err, cli.receipts())
	}
	if calls := cli.calls(); len(calls) != 2 || calls[0] != "/v/old" || calls[1] != "/v/new" {
		t.Fatal(calls)
	}
}

func TestDownloadRetryCancel(t *testing.T) {
	cli := newDL()
	cli.errFor["/v/old"] = whatsmeow.ErrMediaDownloadFailedWith403
	ctx, cancel := context.WithCancel(t.Context())
	cli.onReceipt = cancel
	eng := connectDownloader(t, cli, &rawSink{})
	env := downloadEnv("image", "/v/old", "image/jpeg", true, nil)
	start := time.Now()
	_, err := eng.Download(ctx, "s", env, 1<<20)
	if !errors.Is(err, context.Canceled) || cli.receipts() != 1 || len(cli.calls()) != 1 {
		t.Fatal(err, cli.receipts(), cli.calls())
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("cancel waited", time.Since(start))
	}
}

func TestDownloadRetryWithoutPersister(t *testing.T) {
	logs := logging.Capture(t)
	cli := newDL()
	cli.errFor["/v/old"] = whatsmeow.ErrMediaDownloadFailedWith404
	cli.onReceipt = func() { cli.emitRetry(t, "m1", "/v/new") }
	eng := connectDownloader(t, cli, &recSink{})
	env := downloadEnv("image", "/v/old", "image/jpeg", true, nil)
	res, err := eng.Download(t.Context(), "s", env, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(res.Remove)
	if len(cli.calls()) != 2 || cli.receipts() != 1 {
		t.Fatal(cli.calls(), cli.receipts())
	}
	text := logs.String()
	if !strings.Contains(text, "media retry path was not stored") || !strings.Contains(text, `"sessionId":"s"`) {
		t.Fatal(text)
	}
	if strings.Contains(text, "/v/new") || strings.Contains(text, testMediaKey) || strings.Contains(text, "media.invalid") {
		t.Fatal(text)
	}
}

func TestDownloadRetryPersistError(t *testing.T) {
	cli := newDL()
	cli.errFor["/v/old"] = whatsmeow.ErrMediaDownloadFailedWith404
	cli.onReceipt = func() { cli.emitRetry(t, "m1", "/v/new") }
	sink := &rawSink{err: errors.New("db down")}
	eng := connectDownloader(t, cli, sink)
	env := downloadEnv("image", "/v/old", "image/jpeg", true, nil)
	_, err := eng.Download(t.Context(), "s", env, 1<<20)
	if !errors.Is(err, sink.err) || len(cli.calls()) != 1 || cli.receipts() != 1 {
		t.Fatal(err, cli.calls(), cli.receipts())
	}
}

func TestDownloadDisconnected(t *testing.T) {
	start := time.Now()
	env := downloadEnv("image", "/v/ok", "image/png", true, nil)
	cli := newDL()
	closed := sendEngine(t, "close", cli, nil, nil, nil)
	if _, err := closed.Download(t.Context(), "s", env, 1<<20); !isDisconnected(err) || cli.receipts() != 0 || len(cli.calls()) != 0 {
		t.Fatal(err, cli.receipts(), cli.calls())
	}
	missing := sendEngine(t, "", nil, nil, nil, nil)
	if _, err := missing.Download(t.Context(), "s", env, 1<<20); !isDisconnected(err) {
		t.Fatal(err)
	}
	noClient := sendEngine(t, "open", nil, nil, nil, nil)
	if _, err := noClient.Download(t.Context(), "s", env, 1<<20); !isDisconnected(err) {
		t.Fatal(err)
	}
	plain := sendEngine(t, "open", newFake(true), nil, nil, nil)
	if _, err := plain.Download(t.Context(), "s", env, 1<<20); !isDisconnected(err) {
		t.Fatal(err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("disconnected download waited", time.Since(start))
	}
}

func TestDownloadRetryInfo(t *testing.T) {
	info, err := retryInfo(normalize.Key{RemoteJID: "120363@g.us", ID: "m", FromMe: false, Participant: "5511888000002@s.whatsapp.net"})
	if err != nil || !info.IsGroup || info.IsFromMe || info.ID != "m" || info.Chat.String() != "120363@g.us" || info.Sender.String() != "5511888000002@s.whatsapp.net" {
		t.Fatal(err, info)
	}
	dm, err := retryInfo(normalize.Key{RemoteJID: downloadRemote(), ID: "m", FromMe: true})
	if err != nil || dm.IsGroup || !dm.IsFromMe || !dm.Sender.IsEmpty() || dm.Chat.String() != downloadRemote() {
		t.Fatal(err, dm)
	}
}

func downloadRemote() string { return phoneJID("5511888000001").String() }

func downloadEnv(kind, path, mime string, fromMe bool, length *uint64) *normalize.Envelope {
	msg := &waE2E.Message{}
	switch kind {
	case "image":
		msg.ImageMessage = &waE2E.ImageMessage{DirectPath: proto.String(path), Mimetype: mimePtr(mime), FileLength: length, MediaKey: []byte(testMediaKey)}
	case "video":
		msg.VideoMessage = &waE2E.VideoMessage{DirectPath: proto.String(path), Mimetype: mimePtr(mime), FileLength: length, MediaKey: []byte(testMediaKey)}
	case "audio":
		msg.AudioMessage = &waE2E.AudioMessage{DirectPath: proto.String(path), Mimetype: mimePtr(mime), FileLength: length, MediaKey: []byte(testMediaKey)}
	case "document":
		msg.DocumentMessage = &waE2E.DocumentMessage{DirectPath: proto.String(path), Mimetype: mimePtr(mime), FileLength: length, MediaKey: []byte(testMediaKey)}
	case "sticker":
		msg.StickerMessage = &waE2E.StickerMessage{DirectPath: proto.String(path), Mimetype: mimePtr(mime), FileLength: length, MediaKey: []byte(testMediaKey)}
	default:
		msg.Conversation = proto.String("oi")
	}
	return &normalize.Envelope{Info: waWebInfo("m1", fromMe, msg)}
}

func waWebInfo(id string, fromMe bool, msg *waE2E.Message) *waWeb.WebMessageInfo {
	return &waWeb.WebMessageInfo{
		Key:     &waCommon.MessageKey{RemoteJID: proto.String(downloadRemote()), ID: proto.String(id), FromMe: proto.Bool(fromMe)},
		Message: msg,
	}
}

func mimePtr(mime string) *string {
	if mime == "" {
		return nil
	}
	return &mime
}

func isMediaGone(err error) bool {
	return isCode(err, http.StatusNotFound, apperr.CodeMediaUnavailable, "Media is no longer available")
}

func connectDownloader(t *testing.T, cli *dlClient, sink MessageSink) *Engine {
	t.Helper()
	eng := NewWith(Deps{
		Store: &memStore{rows: map[string]Row{
			"s": {ID: "s", UserID: "u", Enabled: true, Status: "close", DisplayName: "n", Config: Config{ClientConnectionName: "ZappaZ"}},
		}},
		Opener: &fakeOpener{cli: cli}, Sink: sink,
	})
	t.Cleanup(func() { eng.Stop(context.Background()) })
	if err := eng.Connect(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	if !cli.emit(&events.Connected{}) {
		t.Fatal("connected")
	}
	if !eng.IsConnected("s") {
		t.Fatal("status")
	}
	return eng
}

func fillMediaSlots(t *testing.T) []func() {
	t.Helper()
	var releases []func()
	t.Cleanup(func() {
		for _, release := range releases {
			release()
		}
	})
	for {
		release, ok := limits.TryMedia()
		if !ok {
			break
		}
		releases = append(releases, release)
		if len(releases) > 64 {
			t.Fatal("semaphore did not fill")
		}
	}
	return releases
}

type dlClient struct {
	*fakeClient
	mu        sync.Mutex
	callList  []string
	fileList  []string
	receiptN  int
	info      types.MessageInfo
	key       []byte
	errFor    map[string]error
	body      []byte
	flood     int
	onReceipt func()
}

func newDL() *dlClient {
	return &dlClient{fakeClient: newFake(true), errFor: map[string]error{}, body: append([]byte(nil), pngSig...)}
}

func (c *dlClient) DownloadToFile(ctx context.Context, msg whatsmeow.DownloadableMessage, file whatsmeow.File) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	name := ""
	if info, err := file.Stat(); err == nil {
		name = info.Name()
	}
	c.mu.Lock()
	c.callList = append(c.callList, msg.GetDirectPath())
	c.fileList = append(c.fileList, name)
	err := c.errFor[msg.GetDirectPath()]
	flood := c.flood
	body := append([]byte(nil), c.body...)
	c.mu.Unlock()
	if err != nil {
		return err
	}
	if flood > 0 {
		_, err := file.Write(bytes.Repeat([]byte{'x'}, flood))
		return err
	}
	if len(body) == 0 {
		return nil
	}
	_, err = file.Write(body)
	return err
}

func (c *dlClient) SendMediaRetryReceipt(ctx context.Context, message *types.MessageInfo, mediaKey []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	c.receiptN++
	if message != nil {
		c.info = *message
	}
	c.key = append([]byte(nil), mediaKey...)
	fn := c.onReceipt
	c.mu.Unlock()
	if fn != nil {
		fn()
	}
	return nil
}

func (c *dlClient) emitRetry(t *testing.T, id, path string) {
	t.Helper()
	cipher, iv := retryCipher(t, id, []byte(testMediaKey), path)
	if !c.emit(&events.MediaRetry{MessageID: id, ChatID: phoneJID("5511888000001"), FromMe: true, Ciphertext: cipher, IV: iv}) {
		t.Fatal("media retry was not delivered")
	}
}

func (c *dlClient) calls() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.callList...)
}

func (c *dlClient) files() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.fileList...)
}

func (c *dlClient) receipts() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.receiptN
}

func (c *dlClient) receipt() (types.MessageInfo, []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.info, append([]byte(nil), c.key...)
}

type storedRaw struct {
	sessionID string
	key       normalize.Key
	raw       []byte
}

type rawSink struct {
	recSink
	err error
	got []storedRaw
}

func (s *rawSink) PersistRaw(_ context.Context, sessionID string, key normalize.Key, raw []byte) error {
	if s.err != nil {
		return s.err
	}
	s.got = append(s.got, storedRaw{sessionID: sessionID, key: key, raw: append([]byte(nil), raw...)})
	return nil
}
