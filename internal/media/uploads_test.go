package media

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
)

var uploadPNG = append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 92)...)

const maxUpload = 1000

func newUpload(t *testing.T, u *Uploads, session, kind string, size int64) UploadLink {
	t.Helper()
	link, err := u.Create(session, kind, size)
	if err != nil {
		t.Fatal(err)
	}
	return link
}

func receive(u *Uploads, link UploadLink, body []byte) (string, int64, error) {
	return u.Receive(link.Token, int64(len(body)), bytes.NewReader(body))
}

func refusedUpload(t *testing.T, err error, status int, code apperr.Code, text string) {
	t.Helper()
	var app *apperr.Error
	if !errors.As(err, &app) || app.Status != status || app.Code != code || !strings.Contains(app.Message, text) {
		t.Fatalf("got %v, want %d %s %q", err, status, code, text)
	}
}

// uploadClock starts a clock that the test moves. Such a test must not be parallel.
func uploadClock(t *testing.T) *time.Time {
	t.Helper()
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	clock.Set(t, func() time.Time { return now })
	return &now
}

func TestUploadIsSentOnce(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	u := NewUploads(maxUpload)
	link := newUpload(t, u, "sess", "image", 500)
	if !strings.HasPrefix(link.Token, "zappaz_") || len(link.Token) != len("zappaz_")+43 || strings.Contains(link.Token, link.ID) {
		t.Fatalf("%+v", link)
	}
	_, _, err := u.Take("sess", link.ID, "image")
	refusedUpload(t, err, 400, apperr.CodeBadRequest, "Nothing was uploaded yet")

	mimeType, size, err := receive(u, link, uploadPNG)
	if err != nil || mimeType != "image/png" || size != 100 {
		t.Fatal(mimeType, size, err)
	}
	// The file has no name, so a crash cannot leave it behind.
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
	_, _, err = receive(u, link, uploadPNG)
	refusedUpload(t, err, 404, apperr.CodeNotFound, "upload link does not exist")

	_, _, err = u.Take("other", link.ID, "image")
	refusedUpload(t, err, 404, apperr.CodeNotFound, "upload does not exist")
	_, _, err = u.Take("sess", link.Token, "image")
	refusedUpload(t, err, 404, apperr.CodeNotFound, "upload does not exist")
	_, _, err = u.Take("sess", link.ID, "document")
	refusedUpload(t, err, 400, apperr.CodeBadRequest, "created with kind image, and this tool sends kind document")

	data, done, err := u.Take("sess", link.ID, "image")
	if err != nil || !bytes.Equal(data, uploadPNG) {
		t.Fatal(len(data), err)
	}
	_, _, err = u.Take("sess", link.ID, "image")
	refusedUpload(t, err, 409, apperr.CodeConflict, "being sent by another call")
	done(false)
	data, done, err = u.Take("sess", link.ID, "image")
	if err != nil || !bytes.Equal(data, uploadPNG) {
		t.Fatal("a failed send used up the upload", err)
	}
	done(true)
	_, _, err = u.Take("sess", link.ID, "image")
	refusedUpload(t, err, 404, apperr.CodeNotFound, "was already sent")
	if len(u.items) != 0 {
		t.Fatal(u.items)
	}
}

func TestUploadRefusedKeepsTheLink(t *testing.T) {
	u := NewUploads(maxUpload)
	link := newUpload(t, u, "sess", "image", 100)

	_, _, err := u.Receive("zappaz_unknown", 1, strings.NewReader("x"))
	refusedUpload(t, err, 404, apperr.CodeNotFound, "upload link does not exist")
	_, _, err = u.Receive(link.ID, 1, strings.NewReader("x"))
	refusedUpload(t, err, 404, apperr.CodeNotFound, "upload link does not exist")

	// The announced length is enough to refuse. The body is not read.
	_, _, err = u.Receive(link.Token, 101, failingReader{errors.New("body was read")})
	refusedUpload(t, err, 413, apperr.CodePayloadTooLarge, "larger than 100 bytes")
	_, _, err = u.Receive(link.Token, -1, bytes.NewReader(append(uploadPNG, 0)))
	refusedUpload(t, err, 413, apperr.CodePayloadTooLarge, "larger than 100 bytes")
	_, _, err = receive(u, link, nil)
	refusedUpload(t, err, 400, apperr.CodeBadRequest, "file is empty")
	_, _, err = receive(u, link, []byte("%PDF-1.4\n"))
	refusedUpload(t, err, 415, apperr.CodeUnsupportedMediaType, "content of the file is application/pdf, and the link is for kind image")
	if _, _, err = u.Receive(link.Token, -1, io.MultiReader(bytes.NewReader(uploadPNG[:50]), failingReader{io.ErrUnexpectedEOF})); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	if _, size, err := u.Receive(link.Token, -1, bytes.NewReader(uploadPNG)); err != nil || size != 100 {
		t.Fatal(size, err)
	}
	data, _, err := u.Take("sess", link.ID, "image")
	if err != nil || !bytes.Equal(data, uploadPNG) {
		t.Fatal("a refused upload left bytes behind", len(data), err)
	}
}

func TestUploadWithoutTempDirectory(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir()+"/missing")
	u := NewUploads(maxUpload)
	link := newUpload(t, u, "sess", "image", 100)
	_, _, err := receive(u, link, uploadPNG)
	var app *apperr.Error
	if err == nil || errors.As(err, &app) {
		t.Fatalf("got %v, want an internal error", err)
	}
	t.Setenv("TMPDIR", t.TempDir())
	if _, _, err := receive(u, link, uploadPNG); err != nil {
		t.Fatal(err)
	}
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

// While one request writes to a link, another one with the same link is refused, and the file cannot be sent.
func TestUploadOneAtATime(t *testing.T) {
	u := NewUploads(maxUpload)
	link := newUpload(t, u, "sess", "image", 100)
	reader, writer := io.Pipe()
	result := make(chan error, 1)
	go func() {
		_, _, err := u.Receive(link.Token, -1, reader)
		result <- err
	}()
	if _, err := writer.Write(uploadPNG[:50]); err != nil {
		t.Fatal(err)
	}
	_, _, err := receive(u, link, uploadPNG)
	refusedUpload(t, err, 404, apperr.CodeNotFound, "upload link does not exist")
	_, _, err = u.Take("sess", link.ID, "image")
	refusedUpload(t, err, 400, apperr.CodeBadRequest, "Nothing was uploaded yet")
	if _, err := writer.Write(uploadPNG[50:]); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(writer.Close(), <-result); err != nil {
		t.Fatal(err)
	}
}

func TestUploadExpires(t *testing.T) {
	now := uploadClock(t)
	u := NewUploads(maxUpload)
	unused, staged, sending := newUpload(t, u, "sess", "image", 100), newUpload(t, u, "sess", "image", 100), newUpload(t, u, "sess", "image", 100)
	if want := now.Add(10 * time.Minute); !staged.ExpiresAt.Equal(want) {
		t.Fatal(staged.ExpiresAt)
	}
	for _, link := range []UploadLink{staged, sending} {
		if _, _, err := receive(u, link, uploadPNG); err != nil {
			t.Fatal(err)
		}
	}
	file := u.items[staged.ID].file
	*now = now.Add(10*time.Minute - time.Millisecond)
	_, done, err := u.Take("sess", sending.ID, "image")
	if err != nil || u.RemoveExpired() != 0 {
		t.Fatal("expired early", err)
	}
	*now = now.Add(time.Millisecond)
	_, _, err = receive(u, unused, uploadPNG)
	refusedUpload(t, err, 404, apperr.CodeNotFound, "has expired")
	_, _, err = u.Take("sess", staged.ID, "image")
	refusedUpload(t, err, 404, apperr.CodeNotFound, "has expired")
	if got := u.RemoveExpired(); got != 2 {
		t.Fatalf("removed %d, want the two that no request uses", got)
	}
	if _, err := file.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("the bytes are still on the disk: %v", err)
	}
	done(false)
	if got := u.RemoveExpired(); got != 1 || len(u.items) != 0 {
		t.Fatal(got, u.items)
	}
}

// expiringReader lets the link expire while its body arrives.
type expiringReader struct {
	now  *time.Time
	body io.Reader
}

func (r expiringReader) Read(p []byte) (int, error) {
	*r.now = r.now.Add(10 * time.Minute)
	return r.body.Read(p)
}

func TestUploadExpiresWhileItArrives(t *testing.T) {
	now := uploadClock(t)
	u := NewUploads(maxUpload)
	link := newUpload(t, u, "sess", "image", 100)
	_, _, err := u.Receive(link.Token, 100, expiringReader{now, bytes.NewReader(uploadPNG)})
	refusedUpload(t, err, 404, apperr.CodeNotFound, "has expired")
	if got := u.RemoveExpired(); got != 1 {
		t.Fatal(got)
	}
}

func TestUploadLimits(t *testing.T) {
	now := uploadClock(t)
	u := NewUploads(maxUpload)
	_, err := u.Create("sess", "image", maxUpload+1)
	refusedUpload(t, err, 413, apperr.CodePayloadTooLarge, "larger than 1000 bytes")

	first := newUpload(t, u, "a", "image", 100)
	for range 9 {
		newUpload(t, u, "a", "image", 100)
	}
	_, err = u.Create("a", "image", 1)
	refusedUpload(t, err, 429, apperr.CodeRateLimited, "Too many uploads")
	if _, _, err := receive(u, first, uploadPNG); err != nil {
		t.Fatal(err)
	}
	_, done, err := u.Take("a", first.ID, "image")
	if err != nil {
		t.Fatal(err)
	}
	done(true)
	newUpload(t, u, "a", "image", 100)

	// 1,000 bytes are reserved by now, of 20,000 for all sessions.
	for _, session := range []string{"b", "c"} {
		for range 9 {
			newUpload(t, u, session, "image", maxUpload)
		}
	}
	big := newUpload(t, u, "d", "image", maxUpload)
	_, err = u.Create("e", "image", 1)
	refusedUpload(t, err, 429, apperr.CodeRateLimited, "The space for uploads is full")
	// A file that is smaller than announced gives the rest back.
	if _, _, err := receive(u, big, uploadPNG); err != nil {
		t.Fatal(err)
	}
	newUpload(t, u, "e", "image", 900)

	// Expired links do not wait for the job to make room.
	*now = now.Add(10 * time.Minute)
	newUpload(t, u, "a", "image", maxUpload)
	if len(u.items) != 1 {
		t.Fatal(len(u.items))
	}
}

func TestUploadFits(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		kind, mimeType string
		want           bool
	}{
		{"image", "image/png", true},
		{"image", "video/mp4", false},
		{"image", "audio/mp4", false},
		{"image", "text/html", false},
		{"image", octetStream, false},
		{"video", "video/mp4", true},
		{"video", "video/quicktime", true},
		{"video", "image/gif", false},
		{"video", "audio/mpeg", false},
		{"video", "audio/mp4", true},
		{"video", "application/ogg", false},
		{"audio", "audio/mpeg", true},
		{"audio", "application/ogg", true},
		{"audio", "video/mp4", true},
		{"audio", "video/webm", true},
		{"audio", "video/3gpp", true},
		{"audio", "video/quicktime", false},
		{"audio", "image/png", false},
		{"document", "application/pdf", true},
		{"document", "image/png", true},
		{"document", octetStream, true},
	} {
		if got := uploadFits(tc.kind, tc.mimeType); got != tc.want {
			t.Errorf("%s as %s: %v", tc.mimeType, tc.kind, got)
		}
	}
}
