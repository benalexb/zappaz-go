package media

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/jsutil"
)

// maxSafeInteger is JavaScript Number.MAX_SAFE_INTEGER.
// bytes=9007199254740992- is 416: that value fits in int64 and is still not a safe integer.
const maxSafeInteger int64 = 1<<53 - 1

const privateNoStore = "private, no-store"

// safeInlineType is the allow-list copied from the TypeScript media response.
// Anything else is an attachment, so HTML and SVG cannot run in the browser.
var safeInlineType = regexp.MustCompile(`^(image/(jpeg|png|gif|webp)|audio/(mpeg|ogg|mp4|wav|webm)|video/(mp4|webm|ogg))$`)

// singleByteRange is the only Range form this server accepts.
// http.ServeContent also accepts multipart ranges and answers 416 with a text body.
var singleByteRange = regexp.MustCompile(`^bytes=(\d*)-(\d*)$`)

type rangeErrorBody struct {
	OK    bool `json:"ok"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// ServeMedia streams one object with the chat media headers and a single byte range.
// http.ServeContent is the wrong shape: it honors multipart ranges and writes a text 416 body.
func ServeMedia(w http.ResponseWriter, r *http.Request, body io.ReadSeeker, size int64, mimeType, fileName string) {
	start, length, partial, ok := byteSpan(r.Header.Get("Range"), size)
	if !ok {
		writeUnsatisfiable(w, r, size)
		return
	}
	mediaType := mediaTypeOf(mimeType)
	contentType := octetStream
	disposition := "attachment"
	if safeInlineType.MatchString(mediaType) {
		contentType = mediaType
		disposition = "inline"
	}
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Cache-Control", privateNoStore)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Accept-Ranges", "bytes")
	h.Set("Content-Disposition", disposition+"; filename*=UTF-8''"+jsutil.EncodeURIComponent(dispositionName(fileName)))
	if partial {
		h.Set("Content-Range", "bytes "+strconv.FormatInt(start, 10)+"-"+strconv.FormatInt(start+length-1, 10)+"/"+strconv.FormatInt(size, 10))
	}
	h.Set("Content-Length", strconv.FormatInt(length, 10))
	status := http.StatusOK
	if partial {
		status = http.StatusPartialContent
	}
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return
	}
	// The status line is already committed, so a short copy cannot change it.
	// Read and not ReadAt: the S3 driver sends a new request for each ReadAt.
	if _, err := body.Seek(start, io.SeekStart); err != nil {
		return
	}
	if object, ok := body.(*s3Object); ok {
		object.end = start + length // so that S3 does not send more
	}
	source := &sourceReader{r: body}
	if _, err := io.CopyN(w, source, length); err != nil && errors.Is(err, source.err) && r.Context().Err() == nil {
		// Not when the client left. The access log says 200, so nothing else would tell of a broken storage.
		slog.Error("Media response was cut short", "err", err)
	}
}

// sourceReader keeps the error of the storage, to tell it from an error of the client's connection.
type sourceReader struct {
	r   io.Reader
	err error
}

func (s *sourceReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	s.err = err
	return n, err
}

// dispositionName is the filename token in Content-Disposition.
// Quotes, slashes and controls would split the header, so each becomes an underscore.
// The result is then cut to 200 UTF-16 units without breaking a surrogate pair.
func dispositionName(fileName string) string {
	if fileName == "" {
		fileName = "media"
	}
	var b strings.Builder
	b.Grow(len(fileName))
	for _, r := range fileName {
		if r < 32 || r == '"' || r == '\\' || r == '/' {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	return jsutil.TruncateUTF16(b.String(), 200)
}

// byteSpan parses one bytes= range.
// A missing header is the whole object. An unparseable header, a number that
// does not fit in int64, a non-safe integer, an empty file, or an inverted
// range is not satisfiable. If-Range is ignored.
func byteSpan(header string, size int64) (start, length int64, partial, ok bool) {
	if header == "" {
		return 0, size, false, true
	}
	match := singleByteRange.FindStringSubmatch(header)
	if match == nil || (match[1] == "" && match[2] == "") {
		return 0, 0, false, false
	}
	end := size - 1
	if match[1] != "" {
		n, good := safeInt(match[1])
		if !good {
			return 0, 0, false, false
		}
		start = n
		if match[2] != "" {
			bound, good := safeInt(match[2])
			if !good {
				return 0, 0, false, false
			}
			if bound < end {
				end = bound
			}
		}
	} else {
		suffix, good := safeInt(match[2])
		if !good || suffix == 0 {
			return 0, 0, false, false
		}
		start = size - suffix
		if start < 0 {
			start = 0
		}
	}
	if start < 0 || start >= size || end < start {
		return 0, 0, false, false
	}
	return start, end - start + 1, true, true
}

func safeInt(digits string) (int64, bool) {
	n, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || n > maxSafeInteger {
		return 0, false
	}
	return n, true
}

// writeUnsatisfiable is the 416 response.
// The JSON is written here because media cannot import the HTTP error handler,
// and ServeContent's plain-text 416 body is not the application error shape.
func writeUnsatisfiable(w http.ResponseWriter, r *http.Request, size int64) {
	appErr := apperr.RangeNotSatisfiable(size)
	var payload rangeErrorBody
	payload.Error.Code = string(appErr.Code)
	payload.Error.Message = appErr.Message
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		return
	}
	// Encode appends a newline. The 416 body is the JSON object alone.
	raw := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	h := w.Header()
	h.Set("Content-Range", appErr.Headers.Get("Content-Range"))
	h.Set("Cache-Control", privateNoStore)
	h.Set("Content-Type", "application/json")
	h.Set("Content-Length", strconv.Itoa(len(raw)))
	w.WriteHeader(appErr.Status)
	if r.Method == http.MethodHead {
		return
	}
	if _, err := w.Write(raw); err != nil {
		return
	}
}
