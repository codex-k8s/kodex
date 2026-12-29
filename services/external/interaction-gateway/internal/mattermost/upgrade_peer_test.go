//go:build mattermost_real_peer && mattermost_upgrade_peer

package mattermost_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/interaction-gateway/internal/app"
	"github.com/codex-k8s/kodex/services/external/interaction-gateway/internal/mattermost"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/local"
	"google.golang.org/grpc/metadata"
)

// TestMattermostUpgradePeer connects the real gateway poller to the owner of the migrated queue.
// The provider accepts the post, but its response is discarded before completing the lease.
// TestMattermostUpgradePeer соединяет штатный опрос шлюза с владельцем обновлённой очереди.
// Сервер сохраняет сообщение, а его ответ теряется до завершения аренды.
func TestMattermostUpgradePeer(t *testing.T) {
	mattermost.RunLocalMattermostPeer(t, func(adapter *mattermost.Adapter, pins map[string]string) {
		ctx, cancel := context.WithTimeout(t.Context(), 130*time.Second)
		defer cancel()
		owner := exec.CommandContext(ctx, "/fixture/owner.test", "-test.run=^TestMattermostUpgradeOwner$", "-test.timeout=125s")
		owner.Dir = t.TempDir()
		owner.Env = []string{"GOMAXPROCS=1", "KODEX_WORKFLOW_REVIEW_QA_UPGRADE_DISPOSABLE=dedicated-loopback-container", "KODEX_WORKFLOW_REVIEW_QA_UPGRADE_DSN=postgresql://control_plane_migrator@127.0.0.1:5432/control_plane?sslmode=disable"}
		owner.Stderr = os.Stderr
		stdout, err := owner.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		result := bufio.NewScanner(io.TeeReader(stdout, os.Stderr))
		input, err := owner.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err = owner.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() {
			_ = input.Close()
			for result.Scan() {
			}
			if err := result.Err(); err != nil {
				t.Error("owner verification output lost")
			}
			if err := owner.Wait(); err != nil {
				t.Errorf("owner database verification failed: %v", err)
			}
		}()
		if json.NewEncoder(input).Encode(pins) != nil {
			t.Fatal("write peer coordinates")
		}
		// Создаём клиент только после проверки всех промежуточных версий базы.
		if !result.Scan() || result.Text() != "owner ready" {
			t.Fatal("transactional upgrade did not finish")
		}
		conn, err := grpc.NewClient("unix://"+filepath.Join(owner.Dir, "owner.sock"), grpc.WithTransportCredentials(local.NewCredentials()))
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		rpc := cp.NewInteractionWorkServiceClient(conn)
		ctx = metadata.AppendToOutgoingContext(ctx, "x-kodex-rpc-profile", "service-v1")
		version := int64(7)
		replay := func(key string) {
			t.Helper()
			result, err := rpc.AcceptInteractionMessage(ctx, &cp.AcceptInteractionMessageRequest{
				Mutation:      &cp.MutationContext{IdempotencyKey: key, ExpectedVersion: &version},
				ConnectionRef: "conn_mm_migration", ExternalTeamRef: pins["team"], ExternalChannelRef: pins["channel"],
				ExternalUserDigest: pins["author"], ExternalEventRef: pins["root"], ExternalPostRef: pins["root"], Message: "Prepare report",
			})
			if err != nil || result.GetOutcome() != cp.InteractionMessageOutcome_INTERACTION_MESSAGE_OUTCOME_DUPLICATE || result.GetAcceptedResourceRef() != "run_mm_migration" {
				t.Fatalf("inherited event replay was not deduplicated: %v", err)
			}
		}
		replay("peer-before")
		err = app.ProcessUpgradePeer(ctx, rpc, adapter)
		if ok, code := mattermost.Outcome(err); ok || code != "INTERACTION_UNAVAILABLE" || mattermost.ConfirmedNoEffect(err) {
			t.Fatalf("expected unconfirmed delivery, got %v", err)
		}
		replay("peer-after")
		if err = app.ProcessUpgradePeer(ctx, rpc, adapter); err != nil {
			t.Fatalf("poll after response loss: %v", err)
		}
		if _, err = fmt.Fprintln(input, "verify"); err != nil {
			t.Fatal(err)
		}
	})
}
