//go:build load

package load

import (
	"math"
	"runtime"
	"sort"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/app"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

const (
	loadTarget   = 1000
	loadWarmup   = time.Second
	loadWindow   = 60 * time.Second
	loadSettle   = 200 * time.Millisecond
	loadBody     = "oi"
	loadFixture  = "5511888000001"
	goroutineCap = 8
)

// countingForwarder drops every payload. The count shows the hook ran; nothing is delivered.
type countingForwarder struct{ n atomic.Uint64 }

func (f *countingForwarder) Forward(string, string, any) { f.n.Add(1) }

// TestInboundHandle pushes synthetic inbound messages through Runtime.handle.
// One call at a time matches one whatsmeow client. The database write is the measured work.
func TestInboundHandle(t *testing.T) {
	pool := testdb.New(t)
	session := fixtures.Session(t, pool, fixtures.SessionOpts{})
	sink := app.LoadSink(chat.New(pool))
	fwd := &countingForwarder{}
	drive, err := wa.OpenLoadSession(session.ID, session.UserID, sink, fwd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(drive.Close)

	jid := types.NewJID(loadFixture, types.DefaultUserServer)
	var seq uint64
	pump(t, drive, jid, loadWarmup, &seq, false)
	beforeG, beforeH := snapshot()
	samples, elapsed := pump(t, drive, jid, loadWindow, &seq, true)
	if len(samples) == 0 {
		t.Fatal("measured window produced no calls")
	}

	var stored int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM wa_messages WHERE session_id = $1`, session.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	calls := len(samples)
	p := p99(samples)
	// Drop the durations before the heap sample. KeepAlive stops the compiler from retaining the slice.
	samples = nil
	runtime.KeepAlive(samples)
	// handle returns only after the wait group is done. The pause lets stray runtime goroutines exit.
	time.Sleep(loadSettle)
	afterG, afterH := snapshot()

	rate := float64(calls) / elapsed.Seconds()
	t.Logf("load forwarder: no-op counter forwards=%d", fwd.n.Load())
	t.Logf("load rate: %.2f/s calls=%d window=%.3fs target=%d/s", rate, calls, elapsed.Seconds(), loadTarget)
	t.Logf("load p99: %s (%dns)", p, p.Nanoseconds())
	t.Logf("load goroutines: before=%d after=%d", beforeG, afterG)
	t.Logf("load heap_alloc: before=%d after=%d", beforeH, afterH)

	if stored != int(seq) {
		t.Fatalf("stored messages %d handle calls %d", stored, seq)
	}
	if got := fwd.n.Load(); got != seq {
		t.Fatalf("forward count %d handle calls %d", got, seq)
	}
	if afterG > beforeG+goroutineCap {
		t.Fatalf("goroutines %d -> %d", beforeG, afterG)
	}
	if afterH > beforeH*2 {
		t.Fatalf("heap alloc %d -> %d", beforeH, afterH)
	}
}

// pump issues loadTarget calls per second unless handle is still running.
// The sleep only waits out a finished slot. It does not pad a slow handler up to the target rate.
func pump(t *testing.T, drive *wa.LoadSession, jid types.JID, window time.Duration, seq *uint64, record bool) (samples []time.Duration, elapsed time.Duration) {
	t.Helper()
	start := time.Now()
	deadline := start.Add(window)
	next := start
	step := time.Second / loadTarget
	for time.Now().Before(deadline) {
		if wait := time.Until(next); wait > 0 {
			time.Sleep(wait)
		}
		if !time.Now().Before(deadline) {
			break
		}
		*seq++
		dur, ok := drive.Handle(inboundText(jid, *seq))
		if !ok {
			t.Fatal("handle returned false")
		}
		if record {
			samples = append(samples, dur)
		}
		next = next.Add(step)
	}
	return samples, time.Since(start)
}

func inboundText(jid types.JID, n uint64) *events.Message {
	return &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: jid, Sender: jid},
			ID:            "m" + strconv.FormatUint(n, 10),
			Timestamp:     time.Unix(1_700_000_000, 0),
		},
		Message: &waE2E.Message{Conversation: proto.String(loadBody)},
	}
}

func p99(samples []time.Duration) time.Duration {
	if len(samples) == 0 {
		return 0
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	idx := int(math.Ceil(0.99*float64(len(samples)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(samples) {
		idx = len(samples) - 1
	}
	return samples[idx]
}

func snapshot() (goroutines int, heap uint64) {
	runtime.GC()
	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return runtime.NumGoroutine(), stats.HeapAlloc
}
