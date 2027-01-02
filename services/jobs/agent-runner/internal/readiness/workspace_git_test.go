package readiness

import (
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestGitModelRouteRejectsDirectUse keeps six bound operations private and verifies that the
// checked bytes of unrelated requests reach the existing callback without reserialization.
// TestGitModelRouteRejectsDirectUse закрывает шесть операций и проверяет передачу исходных
// байтов остальных запросов существующему обработчику без повторной сериализации.
func TestGitModelRouteRejectsDirectUse(t *testing.T) {
	input := runtimecontract.RunnerInput{}
	for _, provider := range []string{"github", "gitlab"} {
		for _, operation := range []string{"fetch", "push", "propose"} {
			input.IntegrationGrants = append(input.IntegrationGrants, runtimecontract.RunnerIntegrationGrant{
				Ref: "grt_" + provider + "_" + operation, Operation: provider + ".git." + operation,
			})
		}
	}
	check := func(raw string, expected bool) {
		t.Helper()
		req := httptest.NewRequest("POST", "/mcp", strings.NewReader(raw))
		if allowModelIntegration(req, input) != expected {
			t.Fatalf("unexpected admission for %s", raw)
		}
		if expected {
			buf, err := io.ReadAll(req.Body)
			if err != nil || string(buf) != raw {
				t.Fatal("checked request changed")
			}
		}
	}
	call := func(ref string) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0", "id":12, "method":"tools/call","params":{"name":"invoke_integration","arguments":{"grant_ref":%q,"input":{}}}}`, ref)
	}
	for _, grant := range input.IntegrationGrants {
		check(call(grant.Ref), false)
	}
	check(call("grt_fixture_other"), true)
	check(`{"jsonrpc":"2.0","method":"initialize","params":{}}`, true)
	check(`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"get_integration_catalog","arguments":{}}}`, true)
	git := call(input.IntegrationGrants[0].Ref)
	check("["+git+"]", false)
	check(strings.Replace(git, `"method":`, `"method":"initialize","method":`, 1), false)
	check(strings.Replace(git, `"method":`, `"Method":"initialize","method":`, 1), false)
	check(strings.Replace(git, `"arguments":`, `"Arguments":{},"arguments":`, 1), false)
	check(strings.Replace(git, `"grant_ref":`, `"grant_ref":"grt_other","grant_ref":`, 1), false)
	check(strings.Replace(git, `"grant_ref":`, `"Grant_ref":"grt_other","grant_ref":`, 1), false)
}
