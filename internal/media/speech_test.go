package media

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/gabriel-vasile/mimetype"
)

// record makes a file with ffmpeg. The last argument is its name.
func record(t *testing.T, args ...string) []byte {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	path := filepath.Join(t.TempDir(), args[len(args)-1])
	args = append([]string{"-hide_banner", "-loglevel", "error", "-y", "-f", "lavfi", "-i"}, append(args[:len(args)-1:len(args)-1], path)...)
	if out, err := exec.CommandContext(t.Context(), "ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v\n%s", err, out)
	}
	data, err := os.ReadFile(path) //nolint:gosec // G304: a file of this test
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func speechOf(t *testing.T, recording []byte) ([]byte, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "recording")
	if err := os.WriteFile(path, recording, 0o600); err != nil {
		t.Fatal(err)
	}
	return encodeSpeech(t.Context(), path)
}

func TestSpeechFormats(t *testing.T) {
	const tone = "sine=frequency=440:duration=2"
	for name, args := range map[string][]string{
		"a voice message": {tone, "-ac", "1", "-c:a", "libopus", "-metadata", "title=secret-title", "note.ogg"},
		"an iPhone":       {tone, "-ac", "2", "-c:a", "aac", "-metadata", "title=secret-title", "note.m4a"},
		"a music file":    {tone, "-c:a", "libmp3lame", "-metadata", "title=secret-title", "note.mp3"},
		"a wave file":     {tone, "note.wav"},
		"a browser":       {tone, "-c:a", "libopus", "note.webm"},
		"plain AAC":       {tone, "-c:a", "aac", "note.aac"},
		"a lossless file": {tone, "note.flac"},
	} {
		out, err := speechOf(t, record(t, args...))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		seconds, err := AudioSeconds(t.Context(), out)
		if err != nil || seconds != 2 || mimetype.Detect(out).String() != "audio/mpeg" || len(out) > 3*speechBytesPerSecond {
			t.Errorf("%s: %d seconds, %d bytes, %v", name, seconds, len(out), err)
		}
		if bytes.Contains(out, []byte("secret-title")) {
			t.Errorf("%s: the metadata is still there", name)
		}
	}
}

func TestSpeechLimit(t *testing.T) {
	quiet := func(seconds string) []byte {
		return record(t, "anullsrc=r=8000:cl=mono", "-t", seconds, "-c:a", "pcm_u8", "note.wav")
	}
	if out, err := speechOf(t, quiet("900")); err != nil || int64(len(out)) > MaxSpeechBytes {
		t.Fatalf("15 minutes: %d %v", len(out), err)
	}
	_, err := speechOf(t, quiet("902"))
	mustApp(t, err, http.StatusBadRequest, apperr.CodeAIAudioTooLong, "The recording is longer than 15 minutes")
}

func TestSpeechRefused(t *testing.T) {
	secret := record(t, "sine=duration=1", "secret.wav")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "secret.wav"), secret, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, recording := range map[string][]byte{
		"text":           []byte("not audio"),
		"nothing":        nil,
		"only a picture": record(t, "color=size=32x32:duration=1", "-c:v", "mpeg4", "film.mp4"),
		// Files that make ffmpeg open another file.
		"a playlist":      []byte("#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXTINF:1,\n" + dir + "/secret.wav\n#EXT-X-ENDLIST\n"),
		"a list of files": []byte("ffconcat version 1.0\nfile secret.wav\n"),
	} {
		path := filepath.Join(dir, "recording")
		if err := os.WriteFile(path, recording, 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := encodeSpeech(t.Context(), path)
		if err == nil {
			t.Errorf("%s passed", name)
			continue
		}
		assertVoice(t, err, http.StatusUnsupportedMediaType, apperr.CodeUnsupportedMediaType, "Could not decode the recording")
	}
	t.Setenv("PATH", "")
	_, err := speechOf(t, secret)
	assertVoice(t, err, http.StatusServiceUnavailable, apperr.CodeInternalServerError, "Voice recording requires FFmpeg on the server")
}

func TestSpeechWaitsForASlot(t *testing.T) {
	releases := fillMedia(t)
	recording := record(t, "sine=duration=1", "note.ogg")
	path := filepath.Join(t.TempDir(), "recording")
	if err := os.WriteFile(path, recording, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := encodeSpeech(ctx, path); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	done := make(chan error)
	go func() {
		_, err := encodeSpeech(t.Context(), path)
		done <- err
	}()
	releases[0]()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestSpeechOfAMessage(t *testing.T) {
	recording := record(t, "sine=duration=1", "-c:a", "libopus", "note.ogg")
	row := insertMedia(t, "audio", nil, strPtr("local"), strPtr("k1"))
	store := newMemStore("local")
	store.objs = map[string][]byte{"k1": recording}
	svc := row.service(store, 8<<20, func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
		return Payload{}, apperr.New(http.StatusNotFound, apperr.CodeMediaUnavailable, "gone")
	})
	out, err := svc.Speech(t.Context(), row.sessionID, row.conversationID, row.mediaID)
	if err != nil || mimetype.Detect(out).String() != "audio/mpeg" {
		t.Fatal(err, len(out))
	}
	if row.callers() != 0 {
		t.Fatal("the file is still held")
	}
	left, err := filepath.Glob(filepath.Join(os.TempDir(), "zappaz", "media-*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range left {
		if body, err := os.ReadFile(path); err == nil && bytes.Equal(body, recording) { //nolint:gosec // G304: only this test writes this recording
			t.Fatal("the temporary file is still there")
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = svc.Speech(ctx, row.sessionID, row.conversationID, row.mediaID)
	mustApp(t, err, http.StatusRequestTimeout, apperr.CodeRequestTimeout, "The request ended before the file was ready")

	// WhatsApp does not keep a file for ever.
	delete(store.objs, "k1")
	row.openSession(t)
	_, err = svc.Speech(t.Context(), row.sessionID, row.conversationID, row.mediaID)
	mustApp(t, err, http.StatusNotFound, apperr.CodeMediaUnavailable, "gone")
}

func TestSpeechArguments(t *testing.T) {
	// The whitelists have to come before the file that they are for.
	args := strings.Join(speechArgs("the-file"), " ")
	if input := strings.Index(args, "-i the-file"); input < strings.Index(args, "-protocol_whitelist") || input < strings.Index(args, "-format_whitelist") {
		t.Fatal(args)
	}
}
