package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"testing"
	"time"
)

// testLegacyEmailGatewayClaim passes a synthetic historical claim through private stdin and exposes only fixture locators to the caster.
// testLegacyEmailGatewayClaim передаёт историческую синтетическую заявку через закрытый stdin и открывает преобразователю лишь параметры оснастки.
func testLegacyEmailGatewayClaim(t *testing.T, item map[string]any, kind string) {
	t.Helper()
	binary := os.Getenv("KODEX_EMAIL_CASTER_TEST_BINARY")
	gateway := os.Getenv("KODEX_EMAIL_GATEWAY_TEST_BINARY")
	if binary == "" || gateway == "" || item["credential"] == nil {
		t.Fatal("legacy producer credential claim required")
	}
	raw, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, binary, "-test.run=^TestLegacyEmailClaimCasterFixture$", "-test.timeout=18s")
	child.Env = []string{"TMPDIR=" + t.TempDir(), "GOMAXPROCS=2", "KODEX_EMAIL_CLAIM_KIND=" + kind, "KODEX_EMAIL_LEGACY_CLAIM=1", "KODEX_EMAIL_GATEWAY_TEST_BINARY=" + gateway}
	child.Stdin = bytes.NewReader(raw)
	if err := child.Run(); err != nil {
		t.Fatal("old producer claim rejected")
	}
}
