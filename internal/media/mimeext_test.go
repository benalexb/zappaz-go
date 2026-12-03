package media

import "testing"

func TestTypeForExtension(t *testing.T) {
	cases := []struct {
		name, want string
	}{
		{name: "a.jpg", want: "image/jpeg"},
		{name: "a.jpeg", want: "image/jpeg"},
		{name: "a.JPG", want: "image/jpeg"},
		{name: "dir/a.PNG", want: "image/png"},
		{name: `dir\a.pdf`, want: "application/pdf"},
		{name: "a.b.pdf", want: "application/pdf"},
		{name: "voice.ogg", want: "application/ogg"},
		{name: "song.mp3", want: "audio/mpeg"},
		{name: "clip.mp4", want: "video/mp4"},
		{name: "still.webp", want: "image/webp"},
		{name: ".env", want: ""},
		{name: "noext", want: ""},
		{name: "file.", want: ""},
		{name: "a.gz", want: ""},
	}
	for _, tc := range cases {
		if got := TypeForExtension(tc.name); got != tc.want {
			t.Errorf("TypeForExtension(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
	for ext, mime := range extensionMIME {
		if got := TypeForExtension("file." + ext); got != mime {
			t.Errorf("file.%s: got %q want %q", ext, got, mime)
		}
	}
}
