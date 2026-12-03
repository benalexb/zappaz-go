package media

import (
	"path"
	"strings"
)

// extensionMIME is the fallback when sniffing returns application/octet-stream.
// Values are the primary types from mimetype v1.4.16, not the host MIME database.
// .opus is absent there; audio/opus is the IANA type.
var extensionMIME = map[string]string{
	"jpg":  "image/jpeg",
	"jpeg": "image/jpeg",
	"png":  "image/png",
	"gif":  "image/gif",
	"webp": "image/webp",
	"heic": "image/heic",
	"mp4":  "video/mp4",
	"3gp":  "video/3gpp",
	"mov":  "video/quicktime",
	"webm": "video/webm",
	"mkv":  "video/matroska",
	"mp3":  "audio/mpeg",
	"ogg":  "application/ogg",
	"oga":  "audio/ogg",
	"opus": "audio/opus",
	"m4a":  "audio/x-m4a",
	"aac":  "audio/aac",
	"wav":  "audio/wav",
	"amr":  "audio/amr",
	"pdf":  "application/pdf",
	"txt":  "text/plain",
	"csv":  "text/csv",
	"json": "application/json",
	"xml":  "text/xml",
	"html": "text/html",
	"zip":  "application/zip",
	"rar":  "application/vnd.rar",
	"7z":   "application/x-7z-compressed",
	"doc":  "application/msword",
	"docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	"xls":  "application/vnd.ms-excel",
	"xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	"ppt":  "application/vnd.ms-powerpoint",
	"pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	"odt":  "application/vnd.oasis.opendocument.text",
	"ods":  "application/vnd.oasis.opendocument.spreadsheet",
	"odp":  "application/vnd.oasis.opendocument.presentation",
	"rtf":  "text/rtf",
	"apk":  "application/vnd.android.package-archive",
	"vcf":  "text/vcard",
}

// TypeForExtension returns the media type for a file name, or "" when the extension is unknown.
func TypeForExtension(fileName string) string {
	base := fileName
	if i := strings.LastIndexAny(base, `/\`); i >= 0 {
		base = base[i+1:]
	}
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(base)), ".")
	return extensionMIME[ext]
}
