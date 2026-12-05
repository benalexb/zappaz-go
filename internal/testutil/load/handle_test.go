//go:build load

package load

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"sort"
	"strconv"
	"sync"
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

	// loadSessions share the process target. Each is offered 5% more than its share,
	// because a paced loop that keeps up ends a hair past the window and would report 999.9/s.
	loadSessions    = 4
	loadSessionRate = loadTarget * 105 / 100 / loadSessions
)

// countingForwarder drops every payload. The count shows the hook ran; nothing is delivered.
type countingForwarder struct{ n atomic.Uint64 }

func (f *countingForwarder) Forward(string, string, any) { f.n.Add(1) }

// TestInboundHandle pushes synthetic inbound messages through Runtime.handle on one session.
// One call at a time matches one whatsmeow client, so this is the per-session ceiling, not a pass/fail target.
func TestInboundHandle(t *testing.T) {
	res := runLoad(t, 1, loadTarget)
	res.log(t)
	res.assertFlat(t)
}

// TestInboundHandleSessions drives several sessions at once, each with its own row and fake client.
// Ingest is serial per session, so the 1,000/s process target is met across sessions.
func TestInboundHandleSessions(t *testing.T) {
	res := runLoad(t, loadSessions, loadSessionRate)
	res.log(t)
	res.assertFlat(t)
	if res.rate < loadTarget {
		t.Fatalf("total rate %.2f/s below %d/s", res.rate, loadTarget)
	}
}

type loadResult struct {
	sessions   int
	offered    int
	calls      int
	perSession []float64
	rate       float64
	window     time.Duration
	p99        time.Duration
	forwards   uint64
	beforeG    int
	afterG     int
	beforeH    uint64
	afterH     uint64
}

// runLoad opens n sessions on one engine and drives each from its own goroutine at perSecond for loadWindow.
// It fails the test when a row count or forward count does not match the handle calls.
func runLoad(t *testing.T, n, perSecond int) loadResult {
	t.Helper()
	pool := testdb.New(t)
	rows := make([]wa.LoadRow, n)
	for i := range rows {
		s := fixtures.Session(t, pool, fixtures.SessionOpts{})
		rows[i] = wa.LoadRow{ID: s.ID, UserID: s.UserID}
	}
	sink := app.EngineSink(chat.New(pool))
	fwd := &countingForwarder{}
	le, err := wa.OpenLoadSessions(rows, sink, fwd)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(le.Close)

	jid := types.NewJID(loadFixture, types.DefaultUserServer)
	drives := le.Sessions()
	seqs := make([]uint64, n)
	if _, err := pumpAll(drives, jid, perSecond, loadWarmup, seqs, false); err != nil {
		t.Fatal(err)
	}
	res := loadResult{sessions: n, offered: n * perSecond}
	res.beforeG, res.beforeH = snapshot()
	runs, err := pumpAll(drives, jid, perSecond, loadWindow, seqs, true)
	if err != nil {
		t.Fatal(err)
	}

	var samples []time.Duration
	for _, r := range runs {
		samples = append(samples, r.samples...)
		res.perSession = append(res.perSession, float64(len(r.samples))/r.elapsed.Seconds())
		res.window = max(res.window, r.elapsed)
	}
	if len(samples) == 0 {
		t.Fatal("measured window produced no calls")
	}
	res.calls = len(samples)
	res.rate = float64(res.calls) / res.window.Seconds()
	res.p99 = p99(samples)
	// Drop the durations before the heap sample. KeepAlive stops the compiler from retaining the slices.
	samples, runs = nil, nil
	runtime.KeepAlive(samples)
	runtime.KeepAlive(runs)
	// handle returns only after the wait group is done. The pause lets stray runtime goroutines exit.
	time.Sleep(loadSettle)
	res.afterG, res.afterH = snapshot()
	res.forwards = fwd.n.Load()

	var total uint64
	for i, r := range rows {
		var stored uint64
		if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM wa_messages WHERE session_id = $1`, r.ID).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		if stored != seqs[i] {
			t.Fatalf("session %d stored messages %d handle calls %d", i, stored, seqs[i])
		}
		total += seqs[i]
	}
	if res.forwards != total {
		t.Fatalf("forward count %d handle calls %d", res.forwards, total)
	}
	return res
}

func (r loadResult) log(t *testing.T) {
	t.Helper()
	t.Logf("load forwarder: no-op counter forwards=%d", r.forwards)
	t.Logf("load sessions: %d offered=%d/s target=%d/s", r.sessions, r.offered, loadTarget)
	t.Logf("load rate: %.2f/s calls=%d window=%.3fs", r.rate, r.calls, r.window.Seconds())
	for i, rate := range r.perSession {
		t.Logf("load session %d rate: %.2f/s", i, rate)
	}
	t.Logf("load p99: %s (%dns)", r.p99, r.p99.Nanoseconds())
	t.Logf("load goroutines: before=%d after=%d", r.beforeG, r.afterG)
	t.Logf("load heap_alloc: before=%d after=%d", r.beforeH, r.afterH)
}

func (r loadResult) assertFlat(t *testing.T) {
	t.Helper()
	if r.afterG > r.beforeG+goroutineCap {
		t.Fatalf("goroutines %d -> %d", r.beforeG, r.afterG)
	}
	if r.afterH > r.beforeH*2 {
		t.Fatalf("heap alloc %d -> %d", r.beforeH, r.afterH)
	}
}

type pumpRun struct {
	samples []time.Duration
	elapsed time.Duration
}

// pumpAll runs pump for every session at once and returns the first error.
// seqs carries each session's message counter across calls, so ids stay unique.
func pumpAll(drives []*wa.LoadSession, jid types.JID, perSecond int, window time.Duration, seqs []uint64, record bool) ([]pumpRun, error) {
	runs := make([]pumpRun, len(drives))
	errs := make([]error, len(drives))
	var wg sync.WaitGroup
	for i, d := range drives {
		wg.Go(func() {
			runs[i], errs[i] = pump(d, jid, perSecond, window, &seqs[i], record)
		})
	}
	wg.Wait()
	return runs, errors.Join(errs...)
}

// pump issues perSecond calls per second unless handle is still running.
// The sleep only waits out a finished slot. It does not pad a slow handler up to the target rate.
func pump(drive *wa.LoadSession, jid types.JID, perSecond int, window time.Duration, seq *uint64, record bool) (pumpRun, error) {
	var run pumpRun
	start := time.Now()
	deadline := start.Add(window)
	next := start
	step := time.Second / time.Duration(perSecond)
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
			return run, fmt.Errorf("handle returned false on call %d", *seq)
		}
		if record {
			run.samples = append(run.samples, dur)
		}
		next = next.Add(step)
	}
	run.elapsed = time.Since(start)
	return run, nil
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
