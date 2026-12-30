package platform

import (
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// TestPreservesBindingConditions checks each bound independently, including open ends,
// exact timestamp equality across time zones and the owner restriction on a pinned grant.
// TestPreservesBindingConditions проверяет каждую границу отдельно, включая открытые интервалы,
// равенство меток в разных часовых поясах и условие владельца у закреплённой версии.
func TestPreservesBindingConditions(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, time.December, 30, 10, 0, 0, 123456000, time.UTC)
	end := start.Add(time.Hour)
	earlier, later := start.Add(-time.Microsecond), end.Add(time.Microsecond)
	same := start.In(time.FixedZone("local", 4*3600))
	bounded := entity.AccessConditions{ValidFrom: &start, ValidUntil: &end}
	owned := bounded
	owned.RequireOwner = true
	for _, check := range []struct {
		name               string
		previous, proposed entity.AccessConditions
		allowed            bool
	}{
		{"same instant", bounded, entity.AccessConditions{ValidFrom: &same, ValidUntil: &end}, true},
		{"new interval", entity.AccessConditions{}, bounded, true},
		{"new owner condition", bounded, owned, true},
		{"remove owner condition", owned, bounded, false},
		{"earlier start", bounded, entity.AccessConditions{ValidFrom: &earlier, ValidUntil: &end}, false},
		{"later end", bounded, entity.AccessConditions{ValidFrom: &start, ValidUntil: &later}, false},
		{"remove start", bounded, entity.AccessConditions{ValidUntil: &end}, false},
		{"remove end", bounded, entity.AccessConditions{ValidFrom: &start}, false},
		{"replace end with start", entity.AccessConditions{ValidUntil: &end}, entity.AccessConditions{ValidFrom: &start}, false},
		{"keep open start", entity.AccessConditions{ValidUntil: &later}, entity.AccessConditions{ValidUntil: &end}, true},
		{"keep open end", entity.AccessConditions{ValidFrom: &earlier}, entity.AccessConditions{ValidFrom: &start}, true},
	} {
		t.Run(check.name, func(t *testing.T) {
			if got := preservesBindingConditions(check.previous, check.proposed); got != check.allowed {
				t.Fatalf("preserves conditions = %t, want %t", got, check.allowed)
			}
		})
	}
}
