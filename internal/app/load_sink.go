//go:build load

package app

import (
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/wa"
)

// LoadSink returns the production chat sink used by the engine.
// The load test never logs out, so the session cleaner stays unset.
func LoadSink(store *chat.Store) wa.MessageSink {
	return engineSink{chat: store}
}
