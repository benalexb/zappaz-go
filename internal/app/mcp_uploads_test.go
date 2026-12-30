package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/httpapi"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/wa"
	"go.mau.fi/whatsmeow"
)

const uploadNumber = "5511999999999"

var uploadFiles = map[string][]byte{
	"image":    append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 92)...),
	"video":    append([]byte("\x00\x00\x00\x18ftypisom"), make([]byte, 88)...),
	"audio":    append([]byte("ID3\x04\x00\x00\x00\x00\x00\x0a"), make([]byte, 90)...),
	"document": []byte("%PDF-1.4\n"),
}

// sentBytes keeps what the send tools give to WhatsApp.
type sentBytes struct{ data []byte }

func (s *sentBytes) Upload(_ context.Context, data []byte, _ whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
	s.data = data
	return whatsmeow.UploadResponse{}, nil
}

// uploadTools are the MCP tools of a session together with the HTTP server that takes the uploads.
type uploadTools struct {
	*chatTools
	sent *sentBytes
}

func newUploadTools(t *testing.T) *uploadTools {
	t.Helper()
	c := &uploadTools{chatTools: newChatTools(t), sent: &sentBytes{}}
	c.backend.messages.PrepareUpload = func(string) wa.MediaUploader { return c.sent }
	c.backend.uploads = media.NewUploads(1 << 20)
	api := httpapi.New(&config.Config{MediaRequestBodyBytes: 2 << 20}, c.pool, httpapi.WithUploads(c.backend.uploads))
	t.Cleanup(api.Close)
	web := httptest.NewServer(api)
	t.Cleanup(web.Close)
	c.backend.appURL = web.URL
	return c
}

func (c *uploadTools) create(t *testing.T, args map[string]any) mcpUploadLink {
	t.Helper()
	text, isErr := c.call(t, "create_media_upload", args)
	var link mcpUploadLink
	if err := json.Unmarshal([]byte(text), &link); isErr || err != nil {
		t.Fatal(text, err)
	}
	return link
}

func putFile(t *testing.T, url string, body []byte) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	answer, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(answer)
}

// The whole way of an agent: a link, the file over HTTP, and the send tool.
func TestMCPUploadAndSend(t *testing.T) {
	c := newUploadTools(t)
	mimes := map[string]string{"image": "image/png", "video": "video/mp4", "audio": "audio/mpeg", "document": "application/pdf"}
	for kind, file := range uploadFiles {
		link := c.create(t, map[string]any{"kind": kind, "size": len(file)})
		if !strings.HasPrefix(link.UploadURL, c.backend.appURL+"/api/mcp/upload/zappaz_") || !strings.HasPrefix(link.Source, "upload:") || !strings.HasSuffix(link.ExpiresAt, "Z") {
			t.Fatalf("%+v", link)
		}
		send := map[string]any{"data": map[string]any{"number": uploadNumber, "source": link.Source, "fileName": "my file"}}
		tool := "send_" + kind + "_message"
		c.refused(t, tool, send, "Nothing was uploaded yet. Send the file with PUT to uploadUrl first")
		if status, answer := putFile(t, link.UploadURL, file); status != http.StatusOK || !strings.Contains(answer, mimes[kind]) {
			t.Fatal(kind, status, answer)
		}
		if text, isErr := c.call(t, tool, send); isErr {
			t.Fatal(kind, text)
		}
		content := c.sender.req.Content
		got := content.GetImageMessage().GetMimetype() + content.GetVideoMessage().GetMimetype() + content.GetAudioMessage().GetMimetype() + content.GetDocumentMessage().GetMimetype()
		if string(c.sender.req.Type) != kind || got != mimes[kind] || !bytes.Equal(c.sent.data, file) {
			t.Fatalf("%s: sent %s %s with %d bytes", kind, c.sender.req.Type, got, len(c.sent.data))
		}
		c.refused(t, tool, send, "This upload does not exist, was already sent, or has expired. Create a new one with create_media_upload")
		if status, _ := putFile(t, link.UploadURL, file); status != http.StatusNotFound {
			t.Fatal(kind, status)
		}
	}
}

func TestMCPUploadSurvivesAFailedSend(t *testing.T) {
	c := newUploadTools(t)
	link := c.create(t, map[string]any{"kind": "document", "size": 100})
	if status, answer := putFile(t, link.UploadURL, []byte{0, 1, 2, 3}); status != http.StatusOK {
		t.Fatal(status, answer)
	}
	// Only the name can tell the type of these bytes.
	send := map[string]any{"data": map[string]any{"number": uploadNumber, "source": link.Source, "fileName": "table.xls"}}
	c.sender.err = apperr.New(400, apperr.CodeRecipientNotOnWhatsApp, "The recipient is not on WhatsApp")
	c.refused(t, "send_document_message", send, "The recipient is not on WhatsApp")
	c.sender.err = errors.New("connection lost")
	c.refused(t, "send_document_message", send, "Internal server error")
	c.sender.err = nil
	c.refused(t, "send_image_message", send, "This upload was created with kind document, and this tool sends kind image")
	if text, isErr := c.call(t, "send_document_message", send); isErr {
		t.Fatal(text)
	}
	if doc := c.sender.req.Content.GetDocumentMessage(); doc.GetFileName() != "table.xls" || doc.GetMimetype() != "application/vnd.ms-excel" {
		t.Fatal(doc)
	}
}

// The type of the message comes from the bytes, the kind and the name.
func TestMCPUploadType(t *testing.T) {
	opus := append([]byte("OggS\x00\x02"), make([]byte, 100)...)
	opus[26] = 1
	copy(opus[28:], "OpusHead")
	mp4 := func(brand string) []byte { return append([]byte("\x00\x00\x00\x18ftyp"+brand), make([]byte, 88)...) }
	c := newUploadTools(t)
	for _, tc := range []struct {
		name, kind, fileName, want string
		file                       []byte
	}{
		{"voice note", "audio", "", "audio/ogg; codecs=opus", opus},
		{"sound in an MP4", "audio", "", "audio/mp4", mp4("isom")},
		{"video of Sony", "video", "", "video/mp4", mp4("MSNV")},
		{"unknown document", "document", "backup.dat", "application/octet-stream", []byte{0, 1, 2, 3}},
		{"unknown document without a name", "document", "", "application/octet-stream", []byte{0, 1, 2, 3}},
	} {
		link := c.create(t, map[string]any{"kind": tc.kind, "size": 200})
		if status, answer := putFile(t, link.UploadURL, tc.file); status != http.StatusOK {
			t.Fatal(tc.name, status, answer)
		}
		data := map[string]any{"number": uploadNumber, "source": link.Source, "fileName": tc.fileName}
		if tc.kind == "audio" {
			data["asVoiceNote"] = true
		}
		if text, isErr := c.call(t, "send_"+tc.kind+"_message", map[string]any{"data": data}); isErr {
			t.Fatal(tc.name, text)
		}
		content := c.sender.req.Content
		if got := content.GetVideoMessage().GetMimetype() + content.GetAudioMessage().GetMimetype() + content.GetDocumentMessage().GetMimetype(); got != tc.want {
			t.Errorf("%s: %s", tc.name, got)
		}
	}
}

func TestMCPUploadArguments(t *testing.T) {
	c := newUploadTools(t)
	invalid := "Input validation error: Invalid arguments for tool create_media_upload: "
	c.refused(t, "create_media_upload", map[string]any{"kind": "sticker", "size": 0},
		invalid+`kind: Invalid option: expected one of "image"|"video"|"audio"|"document", size: Too small: expected number to be >=1`)
	c.refused(t, "create_media_upload", map[string]any{"kind": "image", "size": 1.5}, invalid+"size: Invalid input: expected int, received number")
	c.refused(t, "create_media_upload", map[string]any{"kind": "image", "size": 1<<20 + 1}, "The file is larger than 1048576 bytes")
	for range 10 {
		c.create(t, map[string]any{"kind": "image", "size": 1})
	}
	c.refused(t, "create_media_upload", map[string]any{"kind": "image", "size": 1}, "Too many uploads are waiting to be sent. Send them, or wait up to 10 minutes until they expire")
}

// The user preset names the session in each call, and an upload stays in the session it was made for.
func TestMCPUploadStaysInItsSession(t *testing.T) {
	c := newUploadTools(t)
	c.client = mcpClient(t, connectedBackend{c.backend}, mcpGate{user: auth.User{ID: "admin", Role: "ADMIN"}}, map[string]string{"X-Zappaz-Preset": "user"})
	other := fixtures.Session(t, c.pool, fixtures.SessionOpts{}).ID
	link := c.create(t, map[string]any{"kind": "image", "size": 100, "sessionId": c.session})
	if status, answer := putFile(t, link.UploadURL, uploadFiles["image"]); status != http.StatusOK {
		t.Fatal(status, answer)
	}
	data := map[string]any{"number": uploadNumber, "source": link.Source}
	c.refused(t, "send_image_message", map[string]any{"data": data, "sessionId": other},
		"This upload does not exist, was already sent, or has expired. Create a new one with create_media_upload")
	if text, isErr := c.call(t, "send_image_message", map[string]any{"data": data, "sessionId": c.session}); isErr {
		t.Fatal(text)
	}
}

// Base64 still works next to the uploads, and the tools for pictures do not take one.
func TestMCPUploadOtherSources(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://unused")
	t.Setenv("CLIENT_SECRET", strings.Repeat("s", 32))
	c := newUploadTools(t)
	data := map[string]any{"number": uploadNumber, "source": base64.StdEncoding.EncodeToString(uploadFiles["image"])}
	if text, isErr := c.call(t, "send_image_message", map[string]any{"data": data}); isErr || !bytes.Equal(c.sent.data, uploadFiles["image"]) {
		t.Fatal(text)
	}
	c.refused(t, "update_display_picture", map[string]any{"data": map[string]any{"identifier": uploadNumber, "source": "upload:x"}},
		"Input validation error: Invalid arguments for tool update_display_picture: data.source: Expected base64 media or a permitted HTTP/HTTPS URL")
}
