package integrationpolicy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/codex-k8s/kodex/libs/go/dnsresolver"
	shared "github.com/codex-k8s/kodex/libs/go/integrationegresspolicy"
)

// timedResolver lets a test stall a DNS refresh without using a host resolver or real timers.
// timedResolver позволяет задержать обновление DNS без системного DNS и настоящих таймеров.
type timedResolver struct {
	resolverFixture
	refresh func(context.Context, string) (dnsresolver.Snapshot, error)
}

// Refresh delegates the lookup to the current test's deterministic DNS schedule.
// Refresh передаёт запрос расписанию DNS текущей проверки.
func (r *timedResolver) Refresh(ctx context.Context, host string) (dnsresolver.Snapshot, error) {
	return r.refresh(ctx, host)
}

// TestRefreshBudget reserves renewal capacity under a full cold queue, shares the limit
// across both listeners and joins pending and active checks on cancellation.
// TestRefreshBudget проверяет резерв продления при полной очереди новых имён, общий предел
// двух портов и завершение ожидающих и начатых проверок после отмены.
func TestRefreshBudget(t *testing.T) {
	doc := document(t)
	host := doc.Destinations[0].Hostname
	const second = "backup.example.test"
	doc.Destinations = append(doc.Destinations, shared.Destination{Hostname: second, Port: 443, Addresses: []string{"8.8.8.8"}})
	var other []string
	for i := 2; i < shared.MaximumDestinations; i++ {
		name := fmt.Sprintf("chat%02d.example.test", i)
		other = append(other, name)
		doc.InteractionDestinations = append(doc.InteractionDestinations, shared.Destination{Hostname: name, Port: 443, Addresses: []string{"9.9.9.9"}})
	}
	doc.SourceDigest = shared.ScopedSourceDigest([]string{host, second}, other)
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	active, err := Load(raw, doc.Digest(), base(t))
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var pending, renewals atomic.Int32
		resolver := &timedResolver{refresh: func(ctx context.Context, h string) (dnsresolver.Snapshot, error) {
			if (h == host || h == second) && renewals.Add(1) <= 2 {
				return dnsresolver.Snapshot{Addresses: []netip.Addr{netip.MustParseAddr("8.8.8.8")}, ExpiresAt: time.Now().Add(time.Second)}, nil
			}
			pending.Add(1)
			defer pending.Add(-1)
			<-ctx.Done()
			return dnsresolver.Snapshot{}, ctx.Err()
		}}
		openapi := NewReadiness(active, resolver)
		interaction := openapi.Interaction()
		done := make(chan error, 2)
		go func() { done <- openapi.Run(30 * time.Second)(ctx) }()
		synctest.Wait()
		go func() { done <- interaction.Run(30 * time.Second)(ctx) }()
		synctest.Wait()
		if pending.Load() != refreshLimit-1 {
			t.Fatalf("cold queries: %d", pending.Load())
		}
		if ok, _ := interaction.ReadyFor(host); ok {
			t.Fatal("admission crossed listener boundary")
		}
		time.Sleep(500 * time.Millisecond)
		synctest.Wait()
		if pending.Load() != refreshLimit || renewals.Load() != 3 {
			t.Fatal("renewal blocked or global budget exceeded")
		}
		time.Sleep(500 * time.Millisecond)
		if ok, _ := openapi.Ready(); ok {
			t.Fatal("pending renewal extended the authoritative TTL")
		}
		cancel()
		for range 2 {
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatalf("unexpected worker result: %v", err)
			}
		}
		if pending.Load() != 0 || len(openapi.budget.all) != 0 || len(openapi.budget.cold) != 0 {
			t.Fatal("refresh work outlived cancellation")
		}
	})
}

// TestRefreshBackoff checks the retry cap, half-TTL scheduling, reset after success and fail-closed cancellation.
// TestRefreshBackoff проверяет предел повторов, половину TTL, сброс задержки после успеха и закрытие при отмене.
func TestRefreshBackoff(t *testing.T) {
	doc := document(t)
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	active, err := Load(raw, doc.Digest(), base(t))
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var calls atomic.Int32
		resolver := &timedResolver{refresh: func(context.Context, string) (dnsresolver.Snapshot, error) {
			if calls.Add(1) == 5 {
				return dnsresolver.Snapshot{Addresses: []netip.Addr{netip.MustParseAddr("8.8.8.8")}, ExpiresAt: time.Now().Add(time.Second)}, nil
			}
			return dnsresolver.Snapshot{}, errors.New("DNS unavailable")
		}}
		readiness := NewReadiness(active, resolver)
		done := make(chan error, 1)
		go func() { done <- readiness.Run(3 * time.Second)(ctx) }()
		synctest.Wait()
		for i, delay := range []time.Duration{time.Second, 2 * time.Second, 3 * time.Second, 3 * time.Second, 500 * time.Millisecond, time.Second} {
			time.Sleep(delay - time.Nanosecond)
			synctest.Wait()
			if calls.Load() != int32(i+1) {
				t.Fatalf("retry %d began too early", i)
			}
			time.Sleep(time.Nanosecond)
			synctest.Wait()
			if calls.Load() != int32(i+2) {
				t.Fatalf("retry %d did not start", i)
			}
			if ready, _ := readiness.Ready(); ready != (i == 3) {
				t.Fatalf("wrong admission after retry %d", i)
			}
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("worker exit: %v", err)
		}
	})
}
