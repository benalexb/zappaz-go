package media

import (
	"errors"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/limits"
	"github.com/gabriel-vasile/mimetype"
)

func TestParseSeconds(t *testing.T) {
	seconds, err := parseSeconds([]byte("2.000000\n"))
	if err != nil || seconds != 2 {
		t.Fatalf("2s: %d %v", seconds, err)
	}
	seconds, err = parseSeconds([]byte("1.9"))
	if err != nil || seconds != 1 {
		t.Fatalf("1.9: %d %v", seconds, err)
	}
	seconds, err = parseSeconds([]byte("4294967295"))
	if err != nil || seconds != math.MaxUint32 {
		t.Fatalf("max: %d %v", seconds, err)
	}
	for _, text := range []string{"", "NaN", "-0.1", "4294967296", "inf"} {
		if _, err := parseSeconds([]byte(text)); err == nil {
			t.Fatalf("%q accepted", text)
		}
	}
}

func TestEncodeVoiceMP3(t *testing.T) {
	in := webmFixture(t)
	out, err := EncodeVoice(t.Context(), in, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	if got := mimetype.Detect(out).String(); got != "audio/mpeg" {
		t.Fatalf("mime %s len %d head %x", got, len(out), head(out))
	}
}

func TestEncodeVoiceGarbage(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	_, err := EncodeVoice(t.Context(), []byte("not audio"), 8<<20)
	assertVoice(t, err, http.StatusUnsupportedMediaType, apperr.CodeUnsupportedMediaType, "Could not decode the audio recording")
	_, err = EncodeVoice(t.Context(), nil, 8<<20)
	assertVoice(t, err, http.StatusUnsupportedMediaType, apperr.CodeUnsupportedMediaType, "Could not decode the audio recording")
}

func TestEncodeVoiceTooLarge(t *testing.T) {
	in := webmFixture(t)
	_, err := EncodeVoice(t.Context(), in, 1)
	assertVoice(t, err, http.StatusRequestEntityTooLarge, apperr.CodePayloadTooLarge, "Encoded voice note exceeds 0 MiB")
}

func TestEncodeVoiceMissingFFmpeg(t *testing.T) {
	t.Setenv("PATH", "")
	_, err := EncodeVoice(t.Context(), []byte("nope"), 8<<20)
	assertVoice(t, err, http.StatusServiceUnavailable, apperr.CodeInternalServerError, "Voice recording requires FFmpeg on the server")
}

func TestEncodeVoiceFullSemaphore(t *testing.T) {
	releases := fillMedia(t)
	if len(releases) < 4 {
		t.Fatalf("filled %d", len(releases))
	}
	_, err := EncodeVoice(t.Context(), []byte("x"), 1<<20)
	assertVoice(t, err, http.StatusTooManyRequests, apperr.CodeRateLimited, "Resource capacity exceeded; retry later")
}

func TestEncodeVoiceReleasesSlot(t *testing.T) {
	_, _ = EncodeVoice(t.Context(), []byte("nope"), 1<<20)
	var releases []func()
	t.Cleanup(func() {
		for _, release := range releases {
			release()
		}
	})
	for range 4 {
		release, ok := limits.TryMedia()
		if !ok {
			t.Fatal("media slot leaked")
		}
		releases = append(releases, release)
	}
}

func webmFixture(t *testing.T) []byte {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	path := filepath.Join(t.TempDir(), "note.webm")
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=0.2",
		"-c:a", "libopus", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v\n%s", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		t.Fatal("empty fixture")
	}
	return data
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

func assertVoice(t *testing.T, err error, status int, code apperr.Code, message string) {
	t.Helper()
	var app *apperr.Error
	if !errors.As(err, &app) {
		t.Fatalf("got %v", err)
	}
	if app.Status != status || app.Code != code || app.Message != message {
		t.Fatalf("status %d code %s message %q", app.Status, app.Code, app.Message)
	}
}

func head(b []byte) []byte {
	if len(b) > 8 {
		return b[:8]
	}
	return b
}
