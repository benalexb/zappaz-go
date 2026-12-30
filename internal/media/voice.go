package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/limits"
)

var toolTimeout = 30 * time.Second // tests shorten it

const (
	toolWaitDelay = 5 * time.Second
	toolOutputMax = 1 << 20
)

var (
	errToolTimeout    = errors.New("media tool timed out")
	errOutputTooLarge = errors.New("media tool output is too large")
	errToolFailed     = errors.New("media tool failed")
)

type toolStartError struct{ err error }

func (e toolStartError) Error() string { return e.err.Error() }

func (e toolStartError) Unwrap() error { return e.err }

// voiceArgs is the ffmpeg command from the voice encoder: pipe in, mono 48 kHz MP3, pipe out.
var voiceArgs = []string{
	"-hide_banner",
	"-loglevel", "error",
	"-nostdin",
	"-protocol_whitelist", "pipe",
	"-i", "pipe:0",
	"-map", "0:a:0",
	"-vn",
	"-ac", "1",
	"-ar", "48000",
	"-c:a", "libmp3lame",
	"-b:a", "128k",
	"-f", "mp3",
	"pipe:1",
}

// EncodeVoice turns a browser recording into MP3.
// maxBytes is the encoded-size cap; callers pass config.MediaMaxFileSizeBytes.
func EncodeVoice(ctx context.Context, data []byte, maxBytes int64) ([]byte, error) {
	release, ok := limits.TryMedia()
	if !ok {
		return nil, apperr.RateLimited("Resource capacity exceeded; retry later")
	}
	defer release()
	out, err := runTool(ctx, "ffmpeg", voiceArgs, bytes.NewReader(data), maxBytes)
	if err != nil {
		return nil, voiceErr(err, maxBytes)
	}
	if len(out) == 0 {
		return nil, unsupported("Could not decode the audio recording", errors.New("empty encoder output"))
	}
	return out, nil
}

func voiceErr(err error, maxBytes int64) error {
	var start toolStartError
	if errors.As(err, &start) || errors.Is(err, exec.ErrNotFound) {
		return ffmpegMissing(err)
	}
	if errors.Is(err, errOutputTooLarge) {
		return voiceTooLarge(maxBytes)
	}
	if errors.Is(err, errToolTimeout) {
		return unsupported("Audio encoding timed out", err)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return unsupported("Could not decode the audio recording", err)
}

func ffmpegMissing(cause error) error {
	err := apperr.New(http.StatusServiceUnavailable, apperr.CodeInternalServerError, "Voice recording requires FFmpeg on the server")
	err.Cause = cause
	return err
}

func voiceTooLarge(maxBytes int64) error {
	mib := maxBytes / (1024 * 1024)
	if maxBytes < 0 {
		mib = 0
	}
	return apperr.New(http.StatusRequestEntityTooLarge, apperr.CodePayloadTooLarge, fmt.Sprintf("Encoded voice note exceeds %d MiB", mib))
}

func unsupported(message string, cause error) error {
	err := apperr.New(http.StatusUnsupportedMediaType, apperr.CodeUnsupportedMediaType, message)
	err.Cause = cause
	return err
}

// VideoThumb is the first video frame as a 32 px wide JPEG.
// The bytes are copied to a temp file because ffmpeg seeks the input.
func VideoThumb(ctx context.Context, data []byte) ([]byte, error) {
	var thumb []byte
	err := withMediaTemp(bytes.NewReader(data), func(path string) error {
		out, err := runTool(ctx, "ffmpeg", []string{
			"-ss", "0",
			"-i", path,
			"-vf", "scale=32:-1",
			"-frames:v", "1",
			"-f", "image2",
			"-c:v", "mjpeg",
			"pipe:1",
		}, nil, toolOutputMax)
		if err != nil {
			return err
		}
		if len(out) == 0 {
			return fmt.Errorf("%w: empty video thumbnail", errToolFailed)
		}
		thumb = out
		return nil
	})
	if err != nil {
		return nil, err
	}
	return thumb, nil
}

// AudioSeconds is floor(duration) from ffprobe.
// Values that are NaN, negative, or above 2^32-1 are rejected.
func AudioSeconds(ctx context.Context, data []byte) (uint32, error) {
	var seconds uint32
	err := withMediaTemp(bytes.NewReader(data), func(path string) error {
		out, err := runTool(ctx, "ffprobe", []string{
			"-v", "error",
			"-show_entries", "format=duration",
			"-of", "default=noprint_wrappers=1:nokey=1",
			path,
		}, nil, toolOutputMax)
		if err != nil {
			return err
		}
		parsed, err := parseSeconds(out)
		if err != nil {
			return err
		}
		seconds = parsed
		return nil
	})
	if err != nil {
		return 0, err
	}
	return seconds, nil
}

func parseSeconds(out []byte) (uint32, error) {
	text := strings.TrimSpace(string(out))
	duration, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: duration: %w", errToolFailed, err)
	}
	if math.IsNaN(duration) || math.IsInf(duration, 0) || duration < 0 || duration > math.MaxUint32 {
		return 0, fmt.Errorf("%w: duration %q", errToolFailed, text)
	}
	return uint32(math.Floor(duration)), nil
}

// runTool runs ffmpeg, ffprobe or a PDF tool. Stderr is discarded. Output past maxOut kills the process, and what came
// before it is returned with errOutputTooLarge.
// Cancel is SIGKILL and WaitDelay is 5s so a stuck pipe cannot outlive the 30s limit.
func runTool(ctx context.Context, bin string, args []string, stdin io.Reader, maxOut int64) ([]byte, error) {
	runCtx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, bin, args...) //nolint:gosec // G204: the callers choose bin; the only variable arg is a temp path this process created
	cmd.WaitDelay = toolWaitDelay
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		return cmd.Process.Kill()
	}
	cmd.Stdin = stdin
	cmd.Stderr = io.Discard
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, toolStartError{err: err}
	}
	if err := cmd.Start(); err != nil {
		return nil, toolStartError{err: err}
	}
	var buf bytes.Buffer
	copyErr := copyMax(&buf, stdout, maxOut)
	tooBig := errors.Is(copyErr, errOutputTooLarge)
	if tooBig && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if tooBig {
		return buf.Bytes(), errOutputTooLarge
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) || errors.Is(waitErr, context.DeadlineExceeded) {
		return nil, errToolTimeout
	}
	if copyErr != nil {
		return nil, fmt.Errorf("read %s: %w", bin, copyErr)
	}
	if waitErr != nil {
		return nil, fmt.Errorf("%w: %s: %w", errToolFailed, bin, waitErr)
	}
	return buf.Bytes(), nil
}

func copyMax(dst *bytes.Buffer, src io.Reader, maxOut int64) error {
	if maxOut < 0 {
		maxOut = 0
	}
	buf := make([]byte, 32*1024)
	var n int64
	for {
		nr, err := src.Read(buf)
		if nr > 0 {
			keep := min(int64(nr), maxOut-n)
			n += keep
			if _, werr := dst.Write(buf[:keep]); werr != nil {
				return werr
			}
			if keep < int64(nr) {
				return errOutputTooLarge
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// withMediaTemp copies body to a 0600 file under os.TempDir()/zappaz and removes it on every path.
func withMediaTemp(body io.Reader, fn func(path string) error) error {
	dir := filepath.Join(os.TempDir(), "zappaz")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("media temp dir: %w", err)
	}
	f, err := os.CreateTemp(dir, "media-*")
	if err != nil {
		return fmt.Errorf("media temp file: %w", err)
	}
	path := f.Name()
	defer func() { _ = os.Remove(path) }()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return fmt.Errorf("media temp mode: %w", err)
	}
	if _, err := io.Copy(f, body); err != nil {
		_ = f.Close()
		return fmt.Errorf("media temp write: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("media temp close: %w", err)
	}
	return fn(path)
}
