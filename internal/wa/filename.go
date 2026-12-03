package wa

import (
	"strings"

	"github.com/gabriel-vasile/mimetype"
)

// FileName is the document name WhatsApp shows.
// A dot after the first character is an extension and is replaced.
// ".env" keeps its stem: that dot is the first character, not an extension.
func FileName(name, mimeType string) string {
	if name == "" {
		name = "file"
	}
	if i := strings.LastIndex(name, "."); i > 0 {
		name = name[:i]
	}
	return name + "." + mimeExtension(mimeType)
}

func mimeExtension(mimeType string) string {
	found := mimetype.Lookup(mimeType)
	if found == nil {
		return "bin"
	}
	ext := strings.TrimPrefix(found.Extension(), ".")
	if ext == "" {
		return "bin"
	}
	return ext
}
