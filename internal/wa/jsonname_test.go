package wa

import "testing"

func TestBaileysJSONName(t *testing.T) {
	tests := []struct{ in, want string }{
		{"URL", "url"},
		{"PTT", "ptt"},
		{"JPEGThumbnail", "jpegThumbnail"},
		{"fileSHA256", "fileSha256"},
		{"fileEncSHA256", "fileEncSha256"},
		{"stanzaID", "stanzaId"},
		{"remoteJID", "remoteJid"},
		{"mentionedJID", "mentionedJid"},
		{"attachmentJPEGThumbnail", "attachmentJpegThumbnail"},
		{"extendedTextMessage", "extendedTextMessage"},
		{"mediaKey", "mediaKey"},
		{"previewURL", "previewUrl"},
		{"otherC2STimestamp", "otherC2sTimestamp"},
		{"plainCDNURL", "plainCdnurl"},
		{"faviconMmsMetadata", "faviconMMSMetadata"},
		{"thumbnailCDNURL", "thumbnailCdnUrl"},
		{"profilePhotoCDNURL", "profilePhotoCdnUrl"},
		{"faviconCDNURL", "faviconCdnUrl"},
		{"keyIDs", "keyIds"},
		{"imageURLs", "imageUrls"},
		{"messageC2STimestamp", "messageC2STimestamp"},
		{"oldestMessageTimestampInWindow", "oldestMessageTimestamp"},
	}
	for _, tc := range tests {
		if got := BaileysJSONName(tc.in); got != tc.want {
			t.Errorf("BaileysJSONName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
