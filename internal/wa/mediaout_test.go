package wa

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/limits"
	"go.mau.fi/whatsmeow"
)

func TestBuildMediaImageThumbnail(t *testing.T) {
	when := time.Date(2026, 12, 3, 18, 0, 0, 0, time.UTC)
	clock.Set(t, func() time.Time { return when })
	cases := []struct {
		name, mime string
		data       []byte
	}{
		{name: "png", mime: "image/png", data: encoded(t, "png")},
		{name: "jpeg", mime: "image/jpeg", data: encoded(t, "jpeg")},
		{name: "gif", mime: "image/gif", data: encoded(t, "gif")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			log := captureLog(t)
			up := newUpload(nil)
			msg, err := BuildMedia(t.Context(), up, MediaInput{
				Kind: "image", Data: tc.data, Mimetype: tc.mime, Caption: "",
			})
			if err != nil {
				t.Fatal(err)
			}
			if log.Len() != 0 {
				t.Fatal(log.String())
			}
			if up.calls != 1 || up.kind != whatsmeow.MediaImage || !bytes.Equal(up.data, tc.data) {
				t.Fatalf("upload calls=%d kind=%q", up.calls, up.kind)
			}
			img := msg.GetImageMessage()
			if img == nil || img.Caption != nil {
				t.Fatal("caption should be omitted")
			}
			if img.GetWidth() != 100 || img.GetHeight() != 30 {
				t.Fatalf("original %dx%d", img.GetWidth(), img.GetHeight())
			}
			if img.GetURL() != up.resp.URL || img.GetDirectPath() != up.resp.DirectPath || img.GetMimetype() != tc.mime {
				t.Fatalf("url %q path %q mime %q", img.GetURL(), img.GetDirectPath(), img.GetMimetype())
			}
			if img.GetFileLength() != 99 || img.GetMediaKeyTimestamp() != when.Unix() {
				t.Fatalf("length %d stamp %d", img.GetFileLength(), img.GetMediaKeyTimestamp())
			}
			if !bytes.Equal(img.GetMediaKey(), up.resp.MediaKey) || !bytes.Equal(img.GetFileSHA256(), up.resp.FileSHA256) || !bytes.Equal(img.GetFileEncSHA256(), up.resp.FileEncSHA256) {
				t.Fatal("upload hashes were not copied")
			}
			cfg, format, err := image.DecodeConfig(bytes.NewReader(img.GetJPEGThumbnail()))
			if err != nil || format != "jpeg" || cfg.Width != 32 || cfg.Height != 10 {
				t.Fatalf("thumb %s %dx%d %v", format, cfg.Width, cfg.Height, err)
			}
		})
	}
}

func TestBuildMediaSkipsOversizedImage(t *testing.T) {
	log := captureLog(t)
	data := pngConfig(5000, 5001)
	up := newUpload(nil)
	msg, err := BuildMedia(t.Context(), up, MediaInput{Kind: "image", Data: data, Mimetype: "image/png"})
	if err != nil {
		t.Fatal(err)
	}
	if log.Len() != 0 {
		t.Fatal(log.String())
	}
	img := msg.GetImageMessage()
	if img.GetWidth() != 5000 || img.GetHeight() != 5001 || len(img.GetJPEGThumbnail()) != 0 {
		t.Fatalf("width %d height %d thumb %d", img.GetWidth(), img.GetHeight(), len(img.GetJPEGThumbnail()))
	}
}

func TestBuildMediaCaptionOmitted(t *testing.T) {
	isolateTemp(t)
	data := encoded(t, "png")
	up := newUpload(nil)
	msg, err := BuildMedia(t.Context(), up, MediaInput{Kind: "image", Data: data, Mimetype: "image/png", Caption: ""})
	if err != nil || msg.GetImageMessage().Caption != nil {
		t.Fatalf("empty: %v caption %v", err, msg.GetImageMessage().GetCaption())
	}
	msg, err = BuildMedia(t.Context(), newUpload(nil), MediaInput{Kind: "image", Data: data, Mimetype: "image/png", Caption: "foto"})
	if err != nil || msg.GetImageMessage().GetCaption() != "foto" {
		t.Fatalf("image caption: %v %q", err, msg.GetImageMessage().GetCaption())
	}
	msg, err = BuildMedia(t.Context(), newUpload(nil), MediaInput{Kind: "video", Data: []byte("nope"), Mimetype: "video/mp4", Caption: ""})
	if err != nil || msg.GetVideoMessage().Caption != nil {
		t.Fatalf("video caption: %v", err)
	}
	msg, err = BuildMedia(t.Context(), newUpload(nil), MediaInput{Kind: "document", Data: []byte("a"), Mimetype: "application/pdf", Caption: "", FileName: "a.pdf"})
	if err != nil || msg.GetDocumentMessage().Caption != nil {
		t.Fatalf("document caption: %v", err)
	}
}

func TestBuildMediaGifPlaybackAndPTT(t *testing.T) {
	isolateTemp(t)
	log := captureLog(t)
	msg, err := BuildMedia(t.Context(), newUpload(nil), MediaInput{
		Kind: "video", Data: []byte("nope"), Mimetype: "video/mp4", GifPlayback: true, Caption: "legenda secreta",
	})
	if err != nil {
		t.Fatal(err)
	}
	video := msg.GetVideoMessage()
	if video.GifPlayback == nil || !video.GetGifPlayback() || video.GetCaption() != "legenda secreta" {
		t.Fatalf("gif %v caption %q", video.GetGifPlayback(), video.GetCaption())
	}
	if !strings.Contains(log.String(), "Failed to obtain media metadata") || strings.Contains(log.String(), "legenda secreta") {
		t.Fatal(log.String())
	}
	msg, err = BuildMedia(t.Context(), newUpload(nil), MediaInput{Kind: "video", Data: []byte("nope"), Mimetype: "video/mp4", GifPlayback: false})
	if err != nil || msg.GetVideoMessage().GifPlayback == nil || msg.GetVideoMessage().GetGifPlayback() {
		t.Fatalf("gif false: %v", err)
	}
	msg, err = BuildMedia(t.Context(), newUpload(nil), MediaInput{Kind: "audio", Data: []byte("nope"), Mimetype: "audio/ogg", PTT: true, Caption: "ignored"})
	if err != nil {
		t.Fatal(err)
	}
	audio := msg.GetAudioMessage()
	if audio.PTT == nil || !audio.GetPTT() || audio.Seconds != nil {
		t.Fatalf("ptt %v seconds %v", audio.GetPTT(), audio.GetSeconds())
	}
	msg, err = BuildMedia(t.Context(), newUpload(nil), MediaInput{Kind: "audio", Data: []byte("nope"), Mimetype: "audio/ogg", PTT: false})
	if err != nil || msg.GetAudioMessage().PTT == nil || msg.GetAudioMessage().GetPTT() {
		t.Fatalf("ptt false: %v", err)
	}
}

func TestBuildMediaDocumentFileName(t *testing.T) {
	up := newUpload(nil)
	msg, err := BuildMedia(t.Context(), up, MediaInput{
		Kind: "document", Data: []byte("%PDF"), Mimetype: "application/pdf", FileName: "keep-me", Caption: "doc",
	})
	if err != nil {
		t.Fatal(err)
	}
	doc := msg.GetDocumentMessage()
	if doc.GetFileName() != "keep-me" || doc.GetCaption() != "doc" || up.kind != whatsmeow.MediaDocument {
		t.Fatalf("name %q caption %q kind %q", doc.GetFileName(), doc.GetCaption(), up.kind)
	}
}

func TestBuildMediaUploadError(t *testing.T) {
	log := captureLog(t)
	cause := errors.New("post https://mmg.whatsapp.net/v/abc?token=1 failed")
	_, err := BuildMedia(t.Context(), newUpload(cause), MediaInput{
		Kind: "document", Data: []byte("PAYLOADBYTES"), FileName: "a.bin", Caption: "legenda secreta",
	})
	var app *apperr.Error
	if !errors.As(err, &app) || app.Status != http.StatusInternalServerError || app.Code != apperr.CodeInternalServerError || app.Message != "Internal server error" || !errors.Is(err, cause) {
		t.Fatalf("%v", err)
	}
	text := log.String()
	if !strings.Contains(text, "Media upload failed") || strings.Contains(text, "https://") || strings.Contains(text, "legenda secreta") || strings.Contains(text, "PAYLOADBYTES") {
		t.Fatal(text)
	}
}

func TestBuildMediaCanceled(t *testing.T) {
	log := captureLog(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := BuildMedia(ctx, newUpload(nil), MediaInput{Kind: "document", Data: []byte("a"), FileName: "a.bin"})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if strings.Contains(log.String(), "Media upload failed") {
		t.Fatal(log.String())
	}
}

func TestBuildMediaUnknownKind(t *testing.T) {
	up := newUpload(nil)
	if _, err := BuildMedia(t.Context(), up, MediaInput{Kind: "sticker", Data: []byte("a")}); err == nil || up.calls != 0 {
		t.Fatalf("err %v calls %d", err, up.calls)
	}
}

func TestBuildMediaSkipsExtrasWhenFull(t *testing.T) {
	releases := fillMedia(t)
	if len(releases) < 4 {
		t.Fatalf("filled %d", len(releases))
	}
	data := encoded(t, "png")
	msg, err := BuildMedia(t.Context(), newUpload(nil), MediaInput{Kind: "image", Data: data, Mimetype: "image/png", Caption: "foto"})
	if err != nil {
		t.Fatal(err)
	}
	img := msg.GetImageMessage()
	if img.Width != nil || img.Height != nil || len(img.GetJPEGThumbnail()) != 0 || img.GetCaption() != "foto" {
		t.Fatalf("width %v height %v thumb %d", img.Width, img.Height, len(img.GetJPEGThumbnail()))
	}
}

func TestBuildMediaVideoThumbnail(t *testing.T) {
	data := ffmpegFile(t, "clip.mp4", "-f", "lavfi", "-i", "color=c=red:s=64x40:d=0.2", "-c:v", "mpeg4", "-q:v", "5", "-pix_fmt", "yuv420p")
	msg, err := BuildMedia(t.Context(), newUpload(nil), MediaInput{Kind: "video", Data: data, Mimetype: "video/mp4", GifPlayback: true})
	if err != nil {
		t.Fatal(err)
	}
	video := msg.GetVideoMessage()
	if video.Width != nil || video.Height != nil || !video.GetGifPlayback() {
		t.Fatal("video dimensions or gif flag")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(video.GetJPEGThumbnail()))
	if err != nil || format != "jpeg" || cfg.Width != 32 {
		t.Fatalf("thumb %s %dx%d %v", format, cfg.Width, cfg.Height, err)
	}
}

func TestBuildMediaAudioSeconds(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe is not installed")
	}
	data := ffmpegFile(t, "tone.wav", "-f", "lavfi", "-i", "sine=frequency=440:duration=2", "-c:a", "pcm_s16le")
	msg, err := BuildMedia(t.Context(), newUpload(nil), MediaInput{Kind: "audio", Data: data, Mimetype: "audio/wav", PTT: true})
	if err != nil {
		t.Fatal(err)
	}
	audio := msg.GetAudioMessage()
	if !audio.GetPTT() || audio.GetSeconds() != 2 {
		t.Fatalf("ptt %v seconds %d", audio.GetPTT(), audio.GetSeconds())
	}
}

func TestBuildMediaWebPThumbnail(t *testing.T) {
	data := ffmpegFile(t, "dot.webp", "-f", "lavfi", "-i", "color=c=blue:s=40x20", "-frames:v", "1", "-c:v", "libwebp")
	msg, err := BuildMedia(t.Context(), newUpload(nil), MediaInput{Kind: "image", Data: data, Mimetype: "image/webp"})
	if err != nil {
		t.Fatal(err)
	}
	img := msg.GetImageMessage()
	if img.GetWidth() != 40 || img.GetHeight() != 20 {
		t.Fatalf("original %dx%d", img.GetWidth(), img.GetHeight())
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(img.GetJPEGThumbnail()))
	if err != nil || format != "jpeg" || cfg.Width != 32 || cfg.Height != 16 {
		t.Fatalf("thumb %s %dx%d %v", format, cfg.Width, cfg.Height, err)
	}
}

type fakeUpload struct {
	resp  whatsmeow.UploadResponse
	err   error
	data  []byte
	kind  whatsmeow.MediaType
	calls int
}

func newUpload(err error) *fakeUpload {
	return &fakeUpload{
		resp: whatsmeow.UploadResponse{
			URL:           "https://cdn.example/obj",
			DirectPath:    "/v/obj",
			MediaKey:      bytes.Repeat([]byte{7}, 32),
			FileEncSHA256: bytes.Repeat([]byte{8}, 32),
			FileSHA256:    bytes.Repeat([]byte{9}, 32),
			FileLength:    99,
		},
		err: err,
	}
}

func (f *fakeUpload) Upload(ctx context.Context, data []byte, mediaType whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
	f.calls++
	f.data = append([]byte(nil), data...)
	f.kind = mediaType
	if err := ctx.Err(); err != nil {
		return whatsmeow.UploadResponse{}, err
	}
	if f.err != nil {
		return whatsmeow.UploadResponse{}, f.err
	}
	return f.resp, nil
}

func encoded(t *testing.T, kind string) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 100, 30))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i] = 200
		img.Pix[i+1] = 20
		img.Pix[i+2] = 20
		img.Pix[i+3] = 255
	}
	var buf bytes.Buffer
	var err error
	switch kind {
	case "png":
		err = png.Encode(&buf, img)
	case "jpeg":
		err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90})
	case "gif":
		err = gif.Encode(&buf, img, nil)
	default:
		t.Fatalf("kind %s", kind)
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func pngConfig(width, height uint32) []byte {
	payload := make([]byte, 13)
	binary.BigEndian.PutUint32(payload[0:4], width)
	binary.BigEndian.PutUint32(payload[4:8], height)
	payload[8] = 8
	payload[9] = 2
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], 13)
	buf.Write(length[:])
	buf.WriteString("IHDR")
	buf.Write(payload)
	sum := crc32.NewIEEE()
	_, _ = sum.Write([]byte("IHDR"))
	_, _ = sum.Write(payload)
	var crc [4]byte
	binary.BigEndian.PutUint32(crc[:], sum.Sum32())
	buf.Write(crc[:])
	return buf.Bytes()
}

func ffmpegFile(t *testing.T, name string, args ...string) []byte {
	t.Helper()
	isolateTemp(t)
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	path := filepath.Join(t.TempDir(), name)
	cmd := exec.Command("ffmpeg", append([]string{"-hide_banner", "-loglevel", "error", "-y"}, append(args, path)...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// isolateTemp points TMPDIR at the test directory.
// os.TempDir()/zappaz must be a directory the test can create; a file at that path would make mkdir fail.
func isolateTemp(t *testing.T) {
	t.Helper()
	t.Setenv("TMPDIR", t.TempDir())
}

func fillMedia(t *testing.T) []func() {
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
	if len(releases) == 0 {
		t.Fatal("media semaphore already full")
	}
	return releases
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}
