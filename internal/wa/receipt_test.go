package wa

import (
	"reflect"
	"testing"

	"go.mau.fi/whatsmeow"
)

// TestNoReadReceiptSurface: whatsmeow sends read receipts through Client.MarkRead. The
// production adapter does not expose it, so no engine path can send one (§14.3).
// TestReadSendsNoReceipt in internal/app drives the read routes against a recording client.
func TestNoReadReceiptSurface(t *testing.T) {
	adapter := reflect.TypeOf((*meowClient)(nil))
	for _, name := range []string{"MarkRead", "SendReceipt"} {
		if _, ok := adapter.MethodByName(name); ok {
			t.Fatalf("%s exposes %s; zappaz never sends read receipts (§14.3)", adapter, name)
		}
	}
	if _, ok := reflect.TypeOf((*whatsmeow.Client)(nil)).MethodByName("MarkRead"); !ok {
		t.Fatal("whatsmeow renamed MarkRead; point this test at the new receipt method")
	}
}
