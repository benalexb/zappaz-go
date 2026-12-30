//go:build load

package app

import (
	"context"
	"database/sql"
	"net"

	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/wa"
)

// ServeReplay is Serve with clients that never open a connection to WhatsApp. It calls ready in a goroutine when the
// server listens. The rest is the production path. See docs/benchmarks/README.md.
func ServeReplay(ctx context.Context, cfg *config.Config, ready func(*wa.Engine)) error {
	var engine *wa.Engine
	open := func(_ *sql.DB, store wa.Store, sink wa.MessageSink) *wa.Engine {
		engine = wa.OpenReplay(store, sink)
		return engine
	}
	return serve(ctx, cfg, open, func(port int) (net.Listener, error) {
		ln, err := listen(port)
		if err == nil {
			go ready(engine)
		}
		return ln, err
	})
}
