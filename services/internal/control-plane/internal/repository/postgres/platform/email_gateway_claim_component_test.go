package platform

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	transport "github.com/codex-k8s/kodex/services/internal/control-plane/internal/transport/grpc"
	"google.golang.org/protobuf/proto"
)

// testEmailGatewayClaim rejects generic credential data, then optionally casts and sends the owner
// claim through protobuf to a configured bounded gateway test binary; without that binary it
// returns without gateway validation.
// testEmailGatewayClaim отклоняет общие credential-данные, затем при настройке ограниченного test
// binary gateway преобразует и передаёт ему claim владельца через protobuf; без этого binary
// возвращается без проверки gateway.
func testEmailGatewayClaim(t *testing.T, item map[string]any, kind string) {
	t.Helper()
	if kind != "health" && kind != "invocation" {
		t.Fatal("unexpected managed email claim kind")
	}
	if item["credential"] != nil {
		t.Fatal("managed email claim contains generic credential")
	}
	binary := os.Getenv("KODEX_EMAIL_GATEWAY_TEST_BINARY")
	if binary == "" {
		return
	}
	var message proto.Message
	if kind == "health" {
		message = transport.CastIntegrationConnectionTestClaim(item)
	} else {
		message = transport.CastIntegrationInvocationClaim(item)
	}
	raw, err := proto.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, binary, "-test.run=^TestCPProducedEmailClaim$", "-test.timeout=15s")
	child.Env = []string{"TMPDIR=" + t.TempDir(), "GOMAXPROCS=2", "KODEX_EMAIL_CLAIM_KIND=" + kind}
	child.Stdin = bytes.NewReader(raw)
	if err := child.Run(); err != nil {
		t.Fatal("gateway CP claim rejected")
	}
}
