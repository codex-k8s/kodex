package callback

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"google.golang.org/grpc"
)

// parallelInputOwner holds the first synthetic owner stream until both read-only
// executions occupy the same controller spool, with independent callback tickets.
// parallelInputOwner удерживает первый тестовый поток до одновременного занятия
// обоих мест контроллера двумя разными билетами исполнителей с правом чтения.
type parallelInputOwner struct {
	*artifactProjectionClient
	started chan struct{}
	release chan struct{}
}

// StreamExecutionArtifact respects cancellation while waiting for the second
// lease to pass authorization. No content is sent before the barrier opens.
// StreamExecutionArtifact учитывает отмену во время проверки второго доступа.
// До подтверждения двух параллельных чтений содержимое не передаётся.
func (owner *parallelInputOwner) StreamExecutionArtifact(ctx context.Context, req *cp.StreamExecutionArtifactRequest, opts ...grpc.CallOption) (cp.RuntimeWorkService_StreamExecutionArtifactClient, error) {
	owner.started <- struct{}{}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-owner.release:
		return owner.artifactProjectionClient.StreamExecutionArtifact(ctx, req, opts...)
	}
}

// TestParallelReadOnlyInputs shares the production transfer spool across two
// synthetic ticket stores and verifies both exact bytes and independent leases.
// TestParallelReadOnlyInputs проверяет общую очередь передачи реального контроллера
// с двумя тестовыми хранилищами билетов, целостность данных и независимость аренд.
func TestParallelReadOnlyInputs(t *testing.T) {
	spool := fixtureArtifactSpool(t)
	started, release := make(chan struct{}, 2), make(chan struct{})
	content := []byte("public synthetic input")
	sum := sha256.Sum256(content)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	var group sync.WaitGroup
	defer group.Wait()
	defer close(release)
	for _, suffix := range []string{"abcdefgh", "ijklmnop"} {
		manager, _, input, _, ticket := providerCredentialRefreshRouteFixture(t, func(in *runtimecontract.RunnerInput) {
			in.LeaseRef, in.AgentRef, in.SessionRef, in.TurnRef = "lease_"+suffix, "agent_"+suffix, "session_"+suffix, "turn_"+suffix
			in.ContextSnapshot.AgentRef = in.AgentRef
			in.ContextSnapshot.Digest, _ = in.ContextSnapshot.ComputeDigest()
			var err error
			in.EffectiveKubernetesAccess, err = runtimecontract.RuntimeKubernetesAccessForExecution(in.EnvironmentPolicy.KubernetesAccess,
				runtimecontract.RuntimeServiceAccountName(in.LeaseRef), runtimecontract.RuntimeTurnPodName(in.LeaseRef))
			if err != nil {
				t.Fatal(err)
			}
			in.InputArtifacts = []runtimecontract.RunnerInputArtifact{{
				Ref: "artifact_abcdefgh", FileName: "knowledge.txt", MediaType: "text/plain", Digest: digest, SizeBytes: int64(len(content)), Revision: 1, Version: 2,
				Scope: runtimecontract.AttachmentScopeKnowledge, Position: 1, Source: "KNOWLEDGE_SOURCE", AttachmentPurpose: "PROJECT_KNOWLEDGE", Provenance: "PROJECT_BINDING",
			}}
		})
		if input.WorkspaceAccess != "read-only" {
			t.Fatal("fixture requires read-only access")
		}
		pin := input.InputArtifacts[0]
		owner := &parallelInputOwner{artifactProjectionClient: &artifactProjectionClient{response: &cp.ReadExecutionArtifactResponse{Artifact: &cp.Artifact{
			Ref: pin.Ref, ProjectRef: input.ProjectRef, FileName: pin.FileName, MediaType: pin.MediaType, Digest: pin.Digest, SizeBytes: pin.SizeBytes, Revision: 1, Version: 2,
		}, Content: content}}, started: started, release: release}
		server := &Server{config: Config{RequestTimeout: 5 * time.Second, FileTransferTimeout: 10 * time.Second}, manager: manager, spool: spool,
			control: &controlplaneclient.Client{Runtime: owner}}
		req := httptest.NewRequest(http.MethodGet, "/v1/executions/"+input.LeaseRef+"/artifacts/"+pin.Ref, nil)
		req.Header.Set("Authorization", "Bearer "+ticket)
		bindTestExecutionHeaders(req, input, "artifact")
		group.Go(func() {
			writer := httptest.NewRecorder()
			server.route(writer, req)
			if writer.Code != http.StatusOK || writer.Body.String() != string(content) || writer.Header().Get("X-Kodex-Artifact-Digest") != digest ||
				len(owner.requests) != 1 || owner.requests[0].GetLeaseRef() != input.LeaseRef || owner.requests[0].GetFence() != input.LeaseFence || owner.requests[0].GetGeneration() != input.LeaseGeneration {
				t.Errorf("parallel read lost execution pins or bytes: status=%d", writer.Code)
			}
		})
	}
	for range 2 {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("read-only transfers did not overlap")
		}
	}
}
