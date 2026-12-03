package realtime

import (
	"fmt"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
)

func TestBudgetLimits(t *testing.T) {
	start := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	clock.Set(t, func() time.Time { return start })
	store := NewStore()

	var held []func()
	for i := 0; i < budgetInFlight; i++ {
		release := store.Begin("user:1", true)
		if release == nil {
			t.Fatalf("slot %d", i)
		}
		held = append(held, release)
	}
	if store.Begin("user:1", true) != nil {
		t.Fatal("fifth in-flight slot")
	}
	held[0]()
	held[0]()
	release := store.Begin("user:1", true)
	if release == nil {
		t.Fatal("slot after release")
	}
	release()
	for _, item := range held[1:] {
		item()
	}

	for i := 0; i < budgetMaxOps; i++ {
		op := store.Begin("user:ops", false)
		if op == nil {
			t.Fatalf("op %d", i)
		}
		op()
	}
	if store.Begin("user:ops", false) != nil {
		t.Fatal("operation 31")
	}

	var conns []func()
	for i := 0; i < budgetConns; i++ {
		_, rel := store.Connect("user:conns")
		if rel == nil {
			t.Fatalf("conn %d", i)
		}
		conns = append(conns, rel)
	}
	if _, rel := store.Connect("user:conns"); rel != nil {
		t.Fatal("sixth connection")
	}
	conns[0]()

	full := NewStore()
	for i := 0; i < budgetMaxIDs; i++ {
		if full.Begin(fmt.Sprintf("id-%d", i), false) == nil {
			t.Fatalf("identity %d", i)
		}
	}
	if full.Begin("overflow", false) != nil {
		t.Fatal("identity cap")
	}
	clock.Set(t, func() time.Time { return start.Add(61 * time.Second) })
	if full.Begin("after-sweep", false) == nil {
		t.Fatal("expired identities were kept")
	}
}
