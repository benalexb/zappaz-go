//go:build load || whatsapp

package app

import (
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/wa"
)

// EngineSink returns the production chat sink for the load and live WhatsApp tests.
// Neither test needs the session cleaner, so it stays unset.
func EngineSink(store *chat.Store) wa.MessageSink {
	return engineSink{chat: store}
}
