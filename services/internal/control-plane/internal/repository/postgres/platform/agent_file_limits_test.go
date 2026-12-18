package platform

import (
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
)

// TestAgentFileLimitInheritance covers exact bounds, inheritance and attempts to loosen system policy.
// TestAgentFileLimitInheritance проверяет границу в байтах, наследование и попытку ослабить общие правила.
func TestAgentFileLimitInheritance(t *testing.T) {
	for _, c := range []struct{ system, agent, want int32 }{{512, 0, 512}, {64, 3, 3}, {2, 4, 2}, {8, 1, 1}} {
		n := int64(c.want) << 20
		if exceedsFileLimit(n, c.system, c.agent) || !exceedsFileLimit(n+1, c.system, c.agent) {
			t.Fatalf("incorrect limit for %+v", c)
		}
	}
	for _, c := range []struct {
		file, delivery int32
		ok             bool
	}{{-1, 2, false}, {512, 8, true}, {0, 0, true}, {1, 9, false}, {513, 0, false}, {3, -1, false}} {
		if validAgentFileLimits(command.AgentInput{FileSizeLimitMib: &c.file, DeliverySizeLimitMib: &c.delivery}) != c.ok {
			t.Fatalf("unexpected validation for %+v", c)
		}
	}
}
