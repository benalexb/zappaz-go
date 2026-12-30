package media

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/limits"
)

const (
	speechBytesPerSecond = 48000 / 8 // the -b:a of speechArgs

	// MaxSpeech is as long as a provider can transcribe within the minute that Zappaz and OpenRouter wait for an answer.
	MaxSpeech = 15 * time.Minute
	// MaxSpeechBytes has a second more, for the headers of the file.
	MaxSpeechBytes = int64((MaxSpeech/time.Second + 1) * speechBytesPerSecond)
)

// speechArgs makes the same small file of whatever a phone or a program recorded, because the providers do not agree on
// the formats that they take. Speech models work with 16 kHz. The metadata of the file stays here.
//
// The recording comes from anyone who can write to the user. Without the whitelists, it could be a playlist that names
// files of the server. Without a limit for one allocation, a file of 5 KB can announce millions of samples, and
// speechLimit is for many of them. An empty recording gives no bytes, because the headers that players want are left out.
func speechArgs(path string) []string {
	return []string{
		"-hide_banner", "-loglevel", "error", "-nostdin", "-max_alloc", "50000000",
		"-protocol_whitelist", "file",
		"-format_whitelist", "ogg,mp3,mov,aac,wav,flac,amr,matroska,asf,caf,aiff",
		"-i", path,
		"-map", "0:a:0", "-map_metadata", "-1", "-vn",
		"-ac", "1", "-ar", "16000", "-c:a", "libmp3lame", "-b:a", "48k",
		"-id3v2_version", "0", "-write_xing", "0", "-f", "mp3", "pipe:1",
	}
}

// speechLimit runs ffmpeg in place of the shell, so that the timeout ends it. It has 768 MB of address space, of which a
// normal recording uses a part. A system that has no such limit, such as macOS, goes on without. glibc reserves a lot for
// each thread without the variable.
const speechLimit = `ulimit -v 786432 2>/dev/null; MALLOC_ARENA_MAX=1 exec "$0" "$@"`

// speechReadTimeout is for the whole file, because a user has only few turns for this.
var speechReadTimeout = 60 * time.Second

// Speech returns the recording of a message as an MP3 file for a provider that transcribes it.
func (m *Service) Speech(ctx context.Context, sessionID, conversationID, mediaID string) ([]byte, error) {
	file, err := m.Retrieve(ctx, sessionID, conversationID, mediaID, true)
	if err != nil {
		return nil, err
	}
	defer file.Release()
	// Before the copy, so that the calls that wait do not fill the disk.
	release, ok := limits.AcquireSpeech(ctx)
	if !ok {
		if ctx.Err() != nil {
			return nil, unlessLeft(ctx, ctx.Err())
		}
		return nil, speechBusy()
	}
	defer release()
	readCtx, cancel := context.WithTimeout(ctx, speechReadTimeout)
	defer cancel()
	object, err := file.Open(readCtx)
	if err != nil {
		return nil, fmt.Errorf("open a recording: %w", err)
	}
	defer func() { _ = object.Close() }()
	var out []byte
	err = withMediaTemp(object, func(path string) (err error) {
		out, err = encodeSpeech(ctx, path)
		return err
	})
	if err != nil {
		return nil, unlessLeft(ctx, err)
	}
	return out, nil
}

func encodeSpeech(ctx context.Context, path string) ([]byte, error) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, ffmpegMissing(err)
	}
	out, err := runTool(ctx, "sh", append([]string{"-c", speechLimit, ffmpeg}, speechArgs(path)...), nil, MaxSpeechBytes)
	var start toolStartError
	switch {
	case errors.Is(err, errOutputTooLarge):
		return nil, apperr.New(http.StatusBadRequest, apperr.CodeAIAudioTooLong, fmt.Sprintf("The recording is longer than %d minutes", int(MaxSpeech.Minutes())))
	case errors.As(err, &start):
		return nil, ffmpegMissing(err)
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(err, errToolTimeout): // the server can have too much to do, so another try can work
		return nil, speechBusy()
	case err != nil:
		return nil, unsupported("Could not decode the recording", err)
	case len(out) == 0:
		return nil, unsupported("Could not decode the recording", errors.New("empty encoder output"))
	}
	return out, nil
}

func speechBusy() error {
	return apperr.RateLimited("Resource capacity exceeded; retry later")
}
