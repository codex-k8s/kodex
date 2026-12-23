package platform

import (
	"testing"
	"time"
)

// TestInitialExecutionLease checks the opt-in boundary and both limits before duration conversion.
// TestInitialExecutionLease проверяет явный выбор режима и обе границы до преобразования секунд.
func TestInitialExecutionLease(t *testing.T) {
	if got := initialExecutionLease(true, nil); got != 30*time.Second {
		t.Fatalf("unconfigured lease = %v", got)
	}
	for _, test := range []struct {
		prepared      bool
		seconds, want int64
	}{
		{false, 180, 30}, {true, 10, 30}, {true, 45, 45}, {true, 60, 60}, {true, 180, 60}, {true, 1 << 62, 60},
	} {
		if got := initialExecutionLease(test.prepared, &test.seconds); got != time.Duration(test.want)*time.Second {
			t.Errorf("prepared=%v startup=%d got %v", test.prepared, test.seconds, got)
		}
	}
}
