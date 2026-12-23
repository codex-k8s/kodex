package app

import (
	"strings"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/libs/go/sshcompose"
)

// TestSSHComposeCompletion checks the actual owner request after classification.
// Only an exact deployment receipt or a successful independent read may carry effect fields.
// TestSSHComposeCompletion проверяет запрос к владельцу после классификации ответа.
// Поля эффекта допустимы только для точной квитанции развёртывания или успешного чтения.
func TestSSHComposeCompletion(t *testing.T) {
	snapshot := sshcompose.Snapshot{
		Target:        sshcompose.Target{Ref: "target", ProjectRef: "project", RuntimeImage: "example.org/app@sha256:" + strings.Repeat("a", 64)},
		DeploymentRef: "inv_deploy", DeploymentInputDigest: "input", DeploymentEffectKey: "effect",
		MergedSHA: "merged", TreeSHA: "tree", BundleSHA256: "bundle",
	}
	// A report of an uncertain deployment requires both the owner's code and the uncertainty flag.
	// Отчёт о неопределённом развёртывании требует кода владельца вместе с признаком неопределённости.
	const unknown = "INTEGRATION_OUTCOME_UNKNOWN"
	for _, test := range []struct {
		name, operation, state, code string
		generation                   int64
		recovery                     bool
	}{
		{"inspect-offline", "inspect", "", "INTEGRATION_UNAVAILABLE", 0, false},
		{"status-offline", "status", "", "INTEGRATION_UNAVAILABLE", 0, false},
		{"status-no-receipt", "status", "missing", "INTEGRATION_RESPONSE_INVALID", 0, false},
		{"status-read-failure", "status", "FAILED", "", 1, false},
		{"status-read-uncertainty", "status", "UNKNOWN_OUTCOME", "", 1, false},
		{"deploy-disconnected", "deploy", "", unknown, 0, false},
		{"deploy-no-receipt", "deploy", "missing", unknown, 0, false},
		{"deploy-uncertain", "deploy", "UNKNOWN_OUTCOME", unknown, 2, false},
		{"deploy-cancelled", "deploy", "CANCELLED", "INTEGRATION_UNAVAILABLE", 2, false},
		{"deploy-failed", "deploy", "FAILED", "INTEGRATION_UNAVAILABLE", 2, false},
		{"stale-failure", "deploy", "FAILED", unknown, 1, false},
		{"stale-success", "deploy", "SUCCEEDED", unknown, 1, false},
		{"deploy-success", "deploy", "SUCCEEDED", "", 2, false},
		{"recover-unconfirmed", "deploy", "", unknown, 0, true},
		{"recover-uncertain", "deploy", "UNKNOWN_OUTCOME", unknown, 1, true},
		{"recover-wrong-generation", "deploy", "SUCCEEDED", unknown, 2, true},
		{"recover-success", "deploy", "SUCCEEDED", "", 1, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			claim := &cp.IntegrationInvocationClaim{
				Operation: "ssh.compose." + test.operation, InvocationRef: "inv_" + test.operation,
				EffectKey: "effect", InputDigest: "input", Lease: &cp.WorkLease{Ref: "lease", Fence: "fence", Generation: 2},
			}
			if test.recovery {
				claim.WorkMode = cp.IntegrationInvocationWorkMode_INTEGRATION_INVOCATION_WORK_MODE_RECOVER_READ_ONLY
			}
			var response sshcompose.Response
			var transportErr error
			if test.state == "" {
				transportErr = sshcompose.ErrorInvalid
			} else if test.state != "missing" {
				response.Receipt = &sshcompose.Receipt{
					Version: sshcompose.ProtocolVersion, TargetRef: snapshot.Target.Ref, ProjectRef: snapshot.Target.ProjectRef,
					DeploymentRef: snapshot.DeploymentRef, InputDigest: snapshot.DeploymentInputDigest, EffectKey: snapshot.DeploymentEffectKey,
					MergedSHA: snapshot.MergedSHA, TreeSHA: snapshot.TreeSHA, BundleSHA256: snapshot.BundleSHA256, Image: snapshot.Target.RuntimeImage,
					Generation: test.generation, State: test.state, HealthOK: test.state == "SUCCEEDED",
				}
			}
			result, err := sshComposeResult(claim, snapshot, nil, response, transportErr)
			fixture := &completionReceiptFixture{receipts: make(map[string]*cp.CompleteIntegrationInvocationRequest)}
			if err := completeInvocation(t.Context(), &controlplaneclient.Client{Runtime: fixture}, claim, result, err); err != nil || len(fixture.requests) != 1 {
				t.Fatal("expected exactly one SSH completion request")
			}
			request := fixture.requests[0]
			if request.SafeErrorCode != test.code || request.UnknownOutcome != (test.code == unknown) || request.Success != (test.code == "") {
				t.Fatalf("unexpected owner completion code %q", request.SafeErrorCode)
			}
			if request.Success {
				receipt := request.GetEffectReceipt()
				if receipt.GetEffectKey() != claim.EffectKey || receipt.GetInputDigest() != claim.InputDigest ||
					receipt.GetResponseDigest() != sshcompose.Digest([]byte(request.ResultSummary)) || request.ResultSummary == "" {
					t.Fatal("successful SSH result lost its owner pins")
				}
			} else if request.EffectReceipt != nil || request.ResultSummary != "" {
				t.Fatal("failed or uncertain SSH result carried success data")
			}
		})
	}
}
