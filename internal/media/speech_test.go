package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/limits"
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
		"no samples":     record(t, "sine=duration=0", "-t", "0", "note.wav"),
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

// mp4 announces many samples in a few bytes, with a table for each track.
func mp4(tracks, samples uint32) []byte {
	box := func(kind string, parts ...any) []byte {
		body := []byte(kind)
		for _, part := range parts {
			switch part := part.(type) {
			case []byte:
				body = append(body, part...)
			case int: // zeros
				body = append(body, make([]byte, part)...)
			case uint32:
				body = binary.BigEndian.AppendUint32(body, part)
			}
		}
		return append(binary.BigEndian.AppendUint32(nil, uint32(len(body)+4)), body...) //nolint:gosec // G115: small
	}
	one := uint32(1)
	ftyp := box("ftyp", []byte("M4A "), 4, []byte("M4A mp42isom"))
	mdat := box("mdat", bytes.Repeat([]byte{0xd5}, 4000))
	offset := uint32(len(ftyp) + 8) //nolint:gosec // G115: small
	moov := [][]byte{box("mvhd", 12, uint32(8000), 4, uint32(0x10000), 76, tracks+1)}
	for id := range tracks {
		sound := box("alaw", 6, []byte{0, 1}, 8, []byte{0, 1, 0, 16}, 4, uint32(8000<<16))
		table := box("stbl",
			box("stsd", 4, one, sound), box("stts", 4, one, samples, uint32(2)), box("stsc", 4, one, one, samples, one),
			box("stsz", 4, one, samples), box("stco", 4, one, offset))
		media := box("minf", box("smhd", 8), box("dinf", box("dref", 4, one, box("url ", one))), table)
		moov = append(moov, box("trak",
			box("tkhd", uint32(7), 8, id+1, 68),
			box("mdia", box("mdhd", 12, uint32(8000), 8), box("hdlr", 8, []byte("soun"), 13), media)))
	}
	return slices.Concat(ftyp, mdat, box("moov", bytes.Join(moov, nil)))
}

func TestSpeechMemory(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	// The file is one that ffmpeg reads, so that the others end because of the limits.
	if out, err := speechOf(t, mp4(1, 4000)); err != nil || len(out) == 0 {
		t.Fatal(len(out), err)
	}
	for name, recording := range map[string][]byte{"a long table": mp4(1, 10_000_000), "many tables": mp4(20, 1_900_000)} {
		started := time.Now()
		_, _ = speechOf(t, recording) // some versions convert the start
		if took := time.Since(started); took > 20*time.Second {
			t.Errorf("%s: %s", name, took)
		}
	}
}

func fakeFFmpeg(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ffmpeg"), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil { //nolint:gosec // G306: it has to run
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestSpeechProcess(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("other systems do not have the limit")
	}
	fakeFFmpeg(t, `echo "$(ulimit -v) $MALLOC_ARENA_MAX $PPID $*"`)
	out, err := encodeSpeech(t.Context(), "a $(file)")
	if err != nil {
		t.Fatal(err)
	}
	// It is a child of the server and not of the shell, or it would go on after the timeout.
	if want := fmt.Sprintf("786432 1 %d %s\n", os.Getpid(), strings.Join(speechArgs("a $(file)"), " ")); string(out) != want {
		t.Fatalf("%s\nwant %s", out, want)
	}
}

func TestSpeechTakesTooLong(t *testing.T) {
	fakeFFmpeg(t, "exec sleep 20")
	before := toolTimeout
	toolTimeout = 100 * time.Millisecond
	t.Cleanup(func() { toolTimeout = before })
	// Another try can work, which the code for a wrong file would not say.
	_, err := speechOf(t, nil)
	assertVoice(t, err, http.StatusTooManyRequests, apperr.CodeRateLimited, "Resource capacity exceeded; retry later")
}

func TestSpeechArguments(t *testing.T) {
	// The whitelists have to come before the file that they are for.
	args := strings.Join(speechArgs("the-file"), " ")
	if input := strings.Index(args, "-i the-file"); input < strings.Index(args, "-protocol_whitelist") || input < strings.Index(args, "-format_whitelist") {
		t.Fatal(args)
	}
	// One is for the memory, and the other for a recording without sound.
	for _, option := range []string{"-max_alloc 50000000 ", " -write_xing 0 "} {
		if !strings.Contains(args, option) {
			t.Errorf("no %s", option)
		}
	}
}

// These need the database, and the ones above also run in the Docker image.

func TestMessageSpeech(t *testing.T) {
	recording := record(t, "sine=duration=1", "-c:a", "libopus", "note.ogg")
	row := insertMedia(t, "audio", nil, strPtr("local"), strPtr("k1"))
	store := newMemStore("local")
	store.objs = map[string][]byte{"k1": recording}
	var fromWhatsApp *Payload
	svc := row.service(store, 8<<20, func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
		if fromWhatsApp == nil {
			return Payload{}, apperr.New(http.StatusNotFound, apperr.CodeMediaUnavailable, "gone")
		}
		return *fromWhatsApp, nil
	})
	speech := func(ctx context.Context) ([]byte, error) {
		return svc.Speech(ctx, row.sessionID, row.conversationID, row.mediaID)
	}
	temporary := func() int {
		t.Helper()
		files, err := filepath.Glob(filepath.Join(os.TempDir(), "zappaz", "media-*"))
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, path := range files {
			if body, err := os.ReadFile(path); err == nil && bytes.Equal(body, recording) { //nolint:gosec // G304: only this test writes this recording
				count++
			}
		}
		return count
	}
	out, err := speech(t.Context())
	if err != nil || mimetype.Detect(out).String() != "audio/mpeg" {
		t.Fatal(err, len(out))
	}

	// All slots are taken: the recording waits, and it is not on the disk yet.
	first, _ := limits.AcquireSpeech(t.Context())
	second, _ := limits.AcquireSpeech(t.Context())
	defer second()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	_, err = speech(ctx)
	mustApp(t, err, http.StatusRequestTimeout, apperr.CodeRequestTimeout, "The request ended before the file was ready")
	done := make(chan error)
	go func() {
		_, err := speech(t.Context())
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	if n := temporary(); n != 0 {
		t.Errorf("%d copies wait", n)
	}
	// Other work with media does not wait for recordings.
	if release, ok := limits.TryMedia(); ok {
		release()
	} else {
		t.Error("the media slots are taken")
	}
	first()
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	// WhatsApp still has a file that the storage lost, and does not keep it for ever.
	delete(store.objs, "k1")
	svc.Store = nil
	row.openSession(t)
	payload, path := tempPayloadPath(t, recording)
	fromWhatsApp = &payload
	if _, err := speech(t.Context()); err != nil {
		t.Fatal(err)
	}
	if row.callers() != 0 || temporary() != 0 {
		t.Fatalf("%d callers and %d temporary files are left", row.callers(), temporary())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the downloaded file is still there: %v", err)
	}
	fromWhatsApp = nil
	_, err = speech(t.Context())
	mustApp(t, err, http.StatusNotFound, apperr.CodeMediaUnavailable, "gone")
}
