package media

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
)

// WriteBase64 streams a success envelope.
// MEDIA_MAX_FILE_SIZE_MB can be 1024, so the object is encoded into w instead of being buffered.
func WriteBase64(w io.Writer, body io.Reader, mimeType, fileName *string) error {
	if _, err := io.WriteString(w, `{"status":"success","data":{"media":"`); err != nil {
		return fmt.Errorf("write base64 prefix: %w", err)
	}
	enc := base64.NewEncoder(base64.StdEncoding, w)
	if _, err := io.Copy(enc, body); err != nil {
		return fmt.Errorf("encode base64 media: %w", err)
	}
	// Close flushes the last quantum. The suffix must follow that padding.
	if err := enc.Close(); err != nil {
		return fmt.Errorf("finish base64 media: %w", err)
	}
	mimeJSON, err := json.Marshal(mimeType)
	if err != nil {
		return fmt.Errorf("encode mimeType: %w", err)
	}
	nameJSON, err := json.Marshal(fileName)
	if err != nil {
		return fmt.Errorf("encode fileName: %w", err)
	}
	if _, err := io.WriteString(w, `","mimeType":`); err != nil {
		return fmt.Errorf("write mimeType field: %w", err)
	}
	if _, err := w.Write(mimeJSON); err != nil {
		return fmt.Errorf("write mimeType: %w", err)
	}
	if _, err := io.WriteString(w, `,"fileName":`); err != nil {
		return fmt.Errorf("write fileName field: %w", err)
	}
	if _, err := w.Write(nameJSON); err != nil {
		return fmt.Errorf("write fileName: %w", err)
	}
	if _, err := io.WriteString(w, `}}`); err != nil {
		return fmt.Errorf("write base64 suffix: %w", err)
	}
	return nil
}
