//go:build load

// Command replay is the zappaz-go side of the benchmark: the real server, whose sessions get messages from a corpus
// instead of WhatsApp. tools/bench/replay-lite.ts is its twin, so change both together. tools/bench/run.ts starts them.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/benalexb/zappaz-go/internal/app"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/benalexb/zappaz-go/internal/testutil/corpus"
	"github.com/benalexb/zappaz-go/internal/wa"
	"go.mau.fi/whatsmeow/types/events"
)

type options struct {
	corpus   string
	sessions int
	rate     float64 // messages per second for each session. 0 is as fast as possible.
	warmup   int     // messages for each session that are not measured
	messages int     // measured messages for each session
}

// percentiles are in milliseconds.
type percentiles struct {
	P50 float64 `json:"p50"`
	P99 float64 `json:"p99"`
	Max float64 `json:"max"`
}

type result struct {
	Event    string      `json:"event"`
	Messages int         `json:"messages"`
	Seconds  float64     `json:"seconds"`
	Handler  percentiles `json:"handlerMs"`  // from the start of the handler until the message is stored
	Schedule percentiles `json:"scheduleMs"` // from the time when the message was due
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "replay: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) > 1 && os.Args[1] == "corpus" {
		set := flag.NewFlagSet("corpus", flag.ExitOnError)
		n := set.Int("messages", 30000, "number of messages")
		seed := set.Uint64("seed", 1, "seed")
		_ = set.Parse(os.Args[2:])
		return corpus.Write(os.Stdout, *seed, *n)
	}
	var opts options
	flag.StringVar(&opts.corpus, "corpus", "", "corpus file")
	flag.IntVar(&opts.sessions, "sessions", 1, "sessions in the database: bench-0000, bench-0001 and so on")
	flag.Float64Var(&opts.rate, "rate", 0, "messages per second for each session, 0 is as fast as possible")
	flag.IntVar(&opts.warmup, "warmup", 0, "messages for each session before the measurement")
	flag.IntVar(&opts.messages, "messages", 100, "measured messages for each session")
	flag.Parse()

	f, err := os.Open(opts.corpus)
	if err != nil {
		return err
	}
	records, err := corpus.Read(bufio.NewReader(f), opts.warmup+opts.messages)
	_ = f.Close()
	if err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	slog.SetDefault(logging.New(cfg))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var driveErr error
	err = app.ServeReplay(ctx, cfg, func(engine *wa.Engine) {
		defer cancel()
		driveErr = drive(ctx, engine, opts, records)
	})
	return errors.Join(err, driveErr)
}

func drive(ctx context.Context, engine *wa.Engine, opts options, records []corpus.Record) error {
	sessions := make([]*wa.LoadSession, opts.sessions)
	for i := range sessions {
		wait, cancel := context.WithTimeout(ctx, 30*time.Second)
		s, err := wa.ReplaySession(wait, engine, fmt.Sprintf("bench-%04d", i))
		cancel()
		if err != nil {
			return err
		}
		if _, ok := s.Handle(&events.Connected{}); !ok {
			return errors.New("a session did not open")
		}
		sessions[i] = s
	}
	next := bufio.NewReader(os.Stdin)
	if err := say(next, map[string]string{"event": "loaded"}); err != nil {
		return err
	}
	if _, err := replay(sessions, records[:opts.warmup], 0); err != nil {
		return err
	}
	if err := say(next, map[string]string{"event": "warm"}); err != nil {
		return err
	}
	res, err := replay(sessions, records[opts.warmup:], opts.rate)
	if err != nil {
		return err
	}
	return say(next, res)
}

// say reports to run.ts and waits for its answer. The prefix tells these lines from the log.
func say(next *bufio.Reader, v any) error {
	line, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(os.Stdout, "BENCH %s\n", line); err != nil {
		return err
	}
	if _, err := next.ReadString('\n'); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

// replay gives every session all the records, one at a time for each session, as whatsmeow does. With a rate, a message
// is due at a fixed time, also when the one before it was slow. The sessions are spread over the first interval.
func replay(sessions []*wa.LoadSession, records []corpus.Record, rate float64) (result, error) {
	total := len(sessions) * len(records)
	handler := make([]time.Duration, total)
	schedule := make([]time.Duration, total)
	errs := make([]error, len(sessions))
	var step time.Duration
	if rate > 0 {
		step = time.Duration(float64(time.Second) / rate)
	}
	start := time.Now() //nolint:forbidigo // measures time; clock.Now cuts it to a millisecond
	var wg sync.WaitGroup
	for i, s := range sessions {
		wg.Go(func() {
			first := start.Add(step * time.Duration(i) / time.Duration(len(sessions)))
			for j, rec := range records {
				due := first.Add(step * time.Duration(j))
				if step > 0 {
					time.Sleep(time.Until(due))
				}
				began := time.Now() //nolint:forbidigo // measures time; clock.Now cuts it to a millisecond
				if step == 0 {
					due = began
				}
				evt, err := rec.Event()
				if err != nil {
					errs[i] = err
					return
				}
				if _, ok := s.Handle(evt); !ok {
					errs[i] = fmt.Errorf("session %d did not store message %d", i, j)
					return
				}
				end := time.Now() //nolint:forbidigo // measures time; clock.Now cuts it to a millisecond
				handler[i*len(records)+j] = end.Sub(began)
				schedule[i*len(records)+j] = end.Sub(due)
			}
		})
	}
	wg.Wait()
	elapsed := time.Since(start)
	return result{
		Event: "result", Messages: total, Seconds: elapsed.Seconds(),
		Handler: summarize(handler), Schedule: summarize(schedule),
	}, errors.Join(errs...)
}

// summarize uses the nearest rank, as replay-lite.ts does.
func summarize(d []time.Duration) percentiles {
	if len(d) == 0 {
		return percentiles{}
	}
	sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
	at := func(percent int) float64 {
		rank := (percent*len(d) + 99) / 100
		return float64(d[max(rank, 1)-1]) / float64(time.Millisecond)
	}
	return percentiles{P50: at(50), P99: at(99), Max: at(100)}
}
