package integrationpolicy

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/codex-k8s/kodex/libs/go/dnsresolver"
	"github.com/codex-k8s/kodex/libs/go/mailpolicy"
	"github.com/codex-k8s/kodex/services/external/egress-gateway/internal/policy"
)

// Resolver refreshes authoritative DNS snapshots per integration origin.
// Resolver обновляет авторитетные DNS-снимки каждого origin интеграции.
type Resolver interface {
	// Resolve obtains the current snapshot for one integration origin.
	// Resolve получает текущий снимок одного origin интеграции.
	Resolve(context.Context, string) (dnsresolver.Snapshot, error)
	// Refresh obtains a fresh authoritative snapshot for the same origin.
	// Refresh получает свежий авторитетный снимок того же origin.
	Refresh(context.Context, string) (dnsresolver.Snapshot, error)
}

// refreshLimit bounds concurrent background DNS lookups across both listeners.
// refreshLimit ограничивает одновременные фоновые проверки DNS на обоих портах вместе.
const refreshLimit = 4

// refreshBudget reserves one of the shared slots for renewing admitted origins.
// refreshBudget оставляет одно из общих мест для продления действующих допусков.
type refreshBudget struct {
	all  chan struct{}
	cold chan struct{}
}

// Readiness tracks each integration origin independently and denies an empty set.
// Readiness отслеживает каждый origin отдельно и отвергает пустой набор.
type Readiness struct {
	policy   *Active
	resolver Resolver
	budget   *refreshBudget
	mu       sync.RWMutex
	perHost  map[string]int64
}

// NewReadiness binds one integration projection to a DNS resolver.
// NewReadiness связывает одну проекцию интеграций с DNS-resolver.
func NewReadiness(active *Active, resolver Resolver) *Readiness {
	budget := &refreshBudget{all: make(chan struct{}, refreshLimit), cold: make(chan struct{}, refreshLimit-1)}
	return &Readiness{policy: active, resolver: resolver, budget: budget, perHost: make(map[string]int64)}
}

// Interaction shares the background budget but never an admission or an expiry with OpenAPI.
// Interaction разделяет с OpenAPI лимит фоновых проверок, сохраняя собственные допуски и сроки.
func (r *Readiness) Interaction() *Readiness {
	return &Readiness{policy: r.policy.Interaction(), resolver: r.resolver, budget: r.budget, perHost: make(map[string]int64)}
}

// Ready reports listener readiness when at least one origin has a fresh pin.
// Ready отмечает готовность listener при наличии свежего pin хотя бы одного origin.
func (r *Readiness) Ready() (bool, string) {
	if r != nil {
		r.mu.RLock()
		defer r.mu.RUnlock()
		now := time.Now().UnixNano()
		for _, until := range r.perHost {
			if now < until {
				return true, "ready"
			}
		}
	}
	return false, "integration projection is not ready"
}

// ReadyFor denies only the unavailable origin without blocking other origins.
// ReadyFor отклоняет только недоступный origin, не блокируя остальные.
func (r *Readiness) ReadyFor(host string) (bool, string) {
	if r != nil {
		r.mu.RLock()
		until := r.perHost[host]
		r.mu.RUnlock()
		if time.Now().UnixNano() < until {
			return true, "ready"
		}
	}
	return false, "integration destination is not ready"
}

// refresh checks only this origin, retaining neither failed nor expired admissions.
// refresh проверяет только этот адресат, сразу исключая просроченные и неподтверждённые допуски.
func (r *Readiness) refresh(ctx context.Context, d policy.Destination) time.Time {
	if ready, _ := r.ReadyFor(d.Hostname); !ready {
		select {
		case <-ctx.Done():
			return time.Time{}
		case r.budget.cold <- struct{}{}:
		}
		defer func() { <-r.budget.cold }()
	}
	select {
	case <-ctx.Done():
		return time.Time{}
	case r.budget.all <- struct{}{}:
	}
	defer func() { <-r.budget.all }()
	if ctx.Err() != nil {
		return time.Time{}
	}
	snapshot, err := r.resolver.Refresh(ctx, d.Hostname)
	var until time.Time
	if err == nil && ctx.Err() == nil && mailpolicy.ValidateAddresses(snapshot.Addresses) == nil && time.Now().Before(snapshot.ExpiresAt) {
		for _, address := range snapshot.Addresses {
			if r.policy.AllowsLiteral(d.Hostname, d.Port, address) {
				until = snapshot.ExpiresAt
				break
			}
		}
	}
	r.mu.Lock()
	if until.IsZero() {
		delete(r.perHost, d.Hostname)
	} else {
		r.perHost[d.Hostname] = until.UnixNano()
	}
	r.mu.Unlock()
	return until
}

// follow refreshes before the original DNS expiry and backs off only a failed destination.
// A zero interval requests one pass without a recurring timer.
// follow обновляет допуск до исходного срока DNS и замедляет повторы только у отказавшего адресата.
// Нулевой интервал задаёт однократную проверку без повторного запуска таймера.
func (r *Readiness) follow(ctx context.Context, d policy.Destination, interval time.Duration) {
	backoff := time.Second
	for ctx.Err() == nil {
		until := r.refresh(ctx, d)
		if interval == 0 || ctx.Err() != nil {
			return
		}
		delay := min(interval, backoff)
		if remaining := time.Until(until); remaining > 0 {
			delay = min(interval, max(100*time.Millisecond, remaining/2))
			backoff = time.Second
		} else {
			backoff = min(interval, backoff*2)
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// monitor joins one loop per validated destination, at most 64 across both projections.
// monitor дожидается каждого цикла из проверенного документа, до 64 адресатов на обе проекции вместе.
func (r *Readiness) monitor(ctx context.Context, interval time.Duration) {
	var workers sync.WaitGroup
	if r.policy != nil && r.resolver != nil {
		for _, d := range r.policy.Destinations() {
			workers.Go(func() { r.follow(ctx, d, interval) })
		}
	}
	workers.Wait()
	if interval > 0 {
		<-ctx.Done()
	}
	if ctx.Err() != nil {
		r.mu.Lock()
		clear(r.perHost)
		r.mu.Unlock()
	}
}

// Check refreshes each destination once, applying the same limits and validation as Run.
// Check однократно обновляет каждый адресат с теми же ограничениями и проверками, что и Run.
func (r *Readiness) Check(ctx context.Context) { r.monitor(ctx, 0) }

// Run maintains independent origin readiness until cancellation and joins all checks on exit.
// Run поддерживает независимую готовность адресатов до отмены и дожидается всех проверок при выходе.
func (r *Readiness) Run(interval time.Duration) func(context.Context) error {
	return func(ctx context.Context) error {
		if interval <= 0 {
			r.mu.Lock()
			clear(r.perHost)
			r.mu.Unlock()
			return errors.New("integration readiness refresh interval is invalid")
		}
		r.monitor(ctx, interval)
		return ctx.Err()
	}
}
