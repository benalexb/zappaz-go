package media

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestWriteBase64(t *testing.T) {
	const n = 5 << 20
	var buf bytes.Buffer
	mimeType := "text/plain"
	fileName := "a.txt"
	err := WriteBase64(&buf, bytes.NewReader(bytes.Repeat([]byte{0x61}, n)), &mimeType, &fileName)
	if err != nil {
		t.Fatal(err)
	}
	raw := buf.String()
	if !strings.HasPrefix(raw, `{"status":"success","data":{"media":"`) {
		t.Fatalf("prefix %q", raw[:min(80, len(raw))])
	}
	if !strings.HasSuffix(raw, `","mimeType":"text/plain","fileName":"a.txt"}}`) {
		t.Fatalf("suffix %q", raw[max(0, len(raw)-80):])
	}
	var got struct {
		Status string `json:"status"`
		Data   struct {
			Media    string  `json:"media"`
			MimeType *string `json:"mimeType"`
			FileName *string `json:"fileName"`
		} `json:"data"`
	}
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != "success" || got.Data.MimeType == nil || *got.Data.MimeType != mimeType || got.Data.FileName == nil || *got.Data.FileName != fileName {
		t.Fatalf("envelope status=%s mime=%v name=%v", got.Status, got.Data.MimeType, got.Data.FileName)
	}
	decoded, err := base64.StdEncoding.DecodeString(got.Data.Media)
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded) != n || bytes.Count(decoded, []byte{0x61}) != n {
		t.Fatalf("payload len %d", len(decoded))
	}

	buf.Reset()
	if err := WriteBase64(&buf, strings.NewReader(""), nil, nil); err != nil {
		t.Fatal(err)
	}
	const nulls = `{"status":"success","data":{"media":"","mimeType":null,"fileName":null}}`
	if buf.String() != nulls {
		t.Fatalf("nulls %s", buf.String())
	}

	errFull := errors.New("full")
	if err := WriteBase64(failWriter{errFull}, strings.NewReader("a"), nil, nil); !errors.Is(err, errFull) {
		t.Fatalf("write %v", err)
	}
	errRead := errors.New("read")
	if err := WriteBase64(&buf, failReader{errRead}, nil, nil); !errors.Is(err, errRead) {
		t.Fatalf("read %v", err)
	}
}

type failWriter struct{ err error }

func (w failWriter) Write([]byte) (int, error) { return 0, w.err }

type failReader struct{ err error }

func (r failReader) Read([]byte) (int, error) { return 0, r.err }
