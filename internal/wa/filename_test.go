package wa

import "testing"

func TestFileName(t *testing.T) {
	cases := []struct {
		name, mime, want string
	}{
		{name: "file", mime: "image/jpeg", want: "file.jpg"},
		{name: "a.b.pdf", mime: "application/pdf", want: "a.b.pdf"},
		{name: "report.final.pdf", mime: "application/pdf", want: "report.final.pdf"},
		{name: "a.b.pdf", mime: "image/jpeg", want: "a.b.jpg"},
		{name: ".env", mime: "image/jpeg", want: ".env.jpg"},
		{name: ".env", mime: "application/x-unknown", want: ".env.bin"},
		{name: ".env.bak", mime: "text/plain", want: ".env.txt"},
		{name: "file", mime: "application/octet-stream", want: "file.bin"},
		{name: "notes", mime: "not/a-type", want: "notes.bin"},
		{name: "", mime: "image/png", want: "file.png"},
		{name: "song", mime: "audio/mpeg", want: "song.mp3"},
		{name: "note", mime: "audio/ogg; codecs=opus", want: "note.oga"},
		{name: "file.", mime: "image/jpeg", want: "file.jpg"},
	}
	for _, tc := range cases {
		if got := FileName(tc.name, tc.mime); got != tc.want {
			t.Errorf("FileName(%q, %q) = %q, want %q", tc.name, tc.mime, got, tc.want)
		}
	}
}
