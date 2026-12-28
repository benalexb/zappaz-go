package normalize

import (
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"go.mau.fi/whatsmeow/proto/waE2E"
)

// Limits in UTF-16 code units.
const (
	maxAdURL  = 2048
	maxAdText = 1024
)

// adOf returns the ad that the message came from. WhatsApp uses the same field for previews that are not ads.
func adOf(ctx *waE2E.ContextInfo) *Ad {
	info := ctx.GetExternalAdReply()
	if info.GetSourceType() != "ad" && info.GetCtwaClid() == "" {
		return nil
	}
	return &Ad{
		SourceType: adValue(info.SourceType, maxAdText),
		SourceID:   adValue(info.SourceID, maxAdText),
		SourceURL:  adValue(info.SourceURL, maxAdURL),
		SourceApp:  adValue(info.SourceApp, maxAdText),
		Title:      adText(info.Title),
		Body:       adText(info.Body),
		CtwaClid:   adValue(info.CtwaClid, maxAdText),
	}
}

// adValue leaves out a value over the limit: a part of an ID or of a link names something else, or nothing.
func adValue(value *string, limit int) *string {
	if value == nil || *value == "" || jsutil.LenUTF16(*value) > limit {
		return nil
	}
	return value
}

func adText(value *string) *string {
	if value == nil || *value == "" {
		return nil
	}
	text := jsutil.TruncateUTF16(*value, maxAdText)
	return &text
}
