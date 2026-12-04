package media

import (
	"mime"
	"os"
	"strings"

	"github.com/gabriel-vasile/mimetype"
)

const (
	// sniffLimit is the prefix every sniff site in this process reads.
	// Longer inputs can hide a signature past the window the TypeScript file-type check used.
	sniffLimit = 3072

	octetStream = "application/octet-stream"
)

// Sniff returns the media type of head with parameters removed.
// An empty head is application/octet-stream: mimetype reports text/plain
// when its binary-byte scan is given no bytes to fail on.
func Sniff(head []byte) string {
	if len(head) == 0 {
		return octetStream
	}
	if len(head) > sniffLimit {
		head = head[:sniffLimit]
	}
	detected := mimetype.Detect(head)
	if detected == nil {
		return octetStream
	}
	mediaType, _, err := mime.ParseMediaType(detected.String())
	if err != nil || mediaType == "" {
		return octetStream
	}
	return mediaType
}

// SniffFile sniffs the start of f.
// ReadAt does not move the offset, and a short file still yields its whole head.
func SniffFile(f *os.File) string {
	buf := make([]byte, sniffLimit)
	n, err := f.ReadAt(buf, 0)
	if n == 0 && err != nil {
		return octetStream
	}
	return Sniff(buf[:n])
}

// ExtensionFor returns the extension for mimeType without the leading dot.
// Parameters are removed before the lookup. Unknown types, and types stored
// with an empty extension, are bin so a saved name always has a suffix.
func ExtensionFor(mimeType string) string {
	found := mimetype.Lookup(mediaTypeOf(mimeType))
	if found == nil {
		return "bin"
	}
	ext := strings.TrimPrefix(found.Extension(), ".")
	if ext == "" {
		return "bin"
	}
	return ext
}

// mediaTypeOf keeps the type/subtype and drops parameters.
// Callers compare that token, never the codec or charset parameter.
func mediaTypeOf(mimeType string) string {
	mediaType, _, _ := strings.Cut(mimeType, ";")
	return strings.ToLower(strings.TrimSpace(mediaType))
}
