package callback

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	k8stesting "k8s.io/client-go/testing"
)

// TestCommittedMemoryObservationIsBoundedReadOnlyAndClosed checks fake-Pod
// completion cases permit one read only after a new failed owner commit, distinguish
// current OOMKilled from exit137/history and keep unavailable/mismatched evidence
// explicit. Success, rejected owner commit and replay add no read/log; private canaries
// never enter diagnostics. No real cluster or resource limit is changed.
// TestCommittedMemoryObservationIsBoundedReadOnlyAndClosed проверяет fake-Pod
// completion cases с одним read лишь после нового failed owner commit,отличает current
// OOMKilled от exit137/history и явно сохраняет unavailable/mismatched evidence.
// Success,rejected owner commit/replay не дают read/log,private canaries не попадают
// в diagnostics. Реальный cluster/resource limit не меняется.
func TestCommittedMemoryObservationIsBoundedReadOnlyAndClosed(t *testing.T) {
	for _, scenario := range []string{"current OOM", "Evicted", "Storage", "message only", "missing UID", "lease mismatch", "managed mismatch", "unknown container", "exit137", "previous OOM", "revision mismatch", "missing Pod", "read failure", "success", "owner failure", "replay"} {
		t.Run(scenario, func(t *testing.T) {
			manager, kube, input, _, _ := providerCredentialRefreshRouteFixture(t)
			name := runtimecontract.RuntimeTurnPodName(input.LeaseRef)
			pod, err := kube.CoreV1().Pods("kodex-runtime").Get(t.Context(), name, metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			pod.UID = "current-observed-pod-uid"
			pod.Status.Phase = corev1.PodFailed
			pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "provider-runtime", State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{Reason: "OOMKilled", ExitCode: 137, Message: "PRIVATE_POD_MESSAGE"}}}}
			if scenario == "Evicted" || scenario == "message only" {
				pod.Status.ContainerStatuses = nil
				pod.Status.Message = "PRIVATE_POD_MESSAGE Evicted storage pressure"
			}
			if scenario == "Evicted" {
				pod.Status.Reason = "Evicted"
			}
			if scenario == "Storage" {
				pod.Status.ContainerStatuses = nil
				pod.Status.Reason = "Evicted"
				pod.Status.Message = `Usage of EmptyDir volume "provider-tmp" exceeds the limit "512Mi". `
			}
			if scenario == "missing UID" {
				pod.UID = ""
			}
			if scenario == "lease mismatch" {
				pod.Annotations["runtime.kodex.dev/lease-ref"] = "foreign"
			}
			if scenario == "managed mismatch" {
				pod.Labels["runtime.kodex.dev/managed"] = "false"
			}
			if scenario == "unknown container" {
				pod.Status.ContainerStatuses[0].Name = "PRIVATE_CONTAINER"
			}
			if scenario == "exit137" || scenario == "previous OOM" {
				pod.Status.ContainerStatuses[0].State.Terminated.Reason = "Error"
				pod.Status.ContainerStatuses[0].LastTerminationState.Terminated = &corev1.ContainerStateTerminated{Reason: "OOMKilled", ExitCode: 137}
			}
			if scenario == "revision mismatch" {
				pod.Annotations["runtime.kodex.dev/revision-digest"] = strings.Repeat("f", 64)
			}
			if _, err := kube.CoreV1().Pods("kodex-runtime").Update(t.Context(), pod, metav1.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
			if scenario == "missing Pod" {
				if err := kube.CoreV1().Pods("kodex-runtime").Delete(t.Context(), name, metav1.DeleteOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			reads := 0
			kube.PrependReactor("get", "pods", func(k8stesting.Action) (bool, k8sruntime.Object, error) {
				reads++
				if scenario == "read failure" {
					return true, nil, errors.New("PRIVATE_READ_FAILURE")
				}
				return false, nil, nil
			})
			var logs bytes.Buffer
			server := &Server{manager: manager, logger: slog.New(slog.NewJSONHandler(&logs, nil))}
			payload := runtimecontract.RunnerCompletionRequest{SafeErrorCode: "PROVIDER_UNAVAILABLE", ResultSummary: "PRIVATE_PAYLOAD"}
			var ownerError error
			if scenario == "success" {
				payload.Success = true
			}
			if scenario == "owner failure" {
				ownerError = errors.New("PRIVATE_OWNER_ERROR")
			}
			if scenario == "replay" {
				ownerError = status.Error(codes.AlreadyExists, "PRIVATE_OWNER_ERROR")
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			before := payload
			server.logCommittedProviderDiagnostic(ctx, input, payload, ownerError)
			if !reflect.DeepEqual(payload, before) {
				t.Fatal("observation changed callback intent")
			}
			if scenario == "success" || scenario == "owner failure" || scenario == "replay" {
				if reads != 0 || logs.Len() != 0 {
					t.Fatal("non-commit acquired a memory observation")
				}
				return
			}
			if reads != 1 {
				t.Fatalf("reads = %d", reads)
			}
			want := `"pod_memory_observation":"UNAVAILABLE"`
			if scenario == "current OOM" {
				want = `"pod_memory_observation":"OBSERVED"`
			}
			if !strings.Contains(logs.String(), want) {
				t.Fatal("observation guessed a resource failure")
			}
			if scenario == "Evicted" {
				if !strings.Contains(logs.String(), `"pod_reason":"ENVIRONMENT_EVICTED"`) || !strings.Contains(logs.String(), `"observed_pod_uid":"current-observed-pod-uid"`) {
					t.Fatal("typed eviction was not independently observed")
				}
			} else if scenario == "Storage" {
				if !strings.Contains(logs.String(), `"pod_reason":"TEMP_STORAGE_EXHAUSTED"`) || !strings.Contains(logs.String(), `"observed_pod_uid":"current-observed-pod-uid"`) {
					t.Fatal("temporary storage observation lost its reason or UID")
				}
			} else if scenario != "current OOM" && strings.Contains(logs.String(), `"pod_observation":"OBSERVED"`) {
				t.Fatal("unbound or untyped observation claimed a resource reason")
			}

			for _, private := range []string{"PRIVATE_POD_MESSAGE", "Usage of EmptyDir", "provider-tmp", "PRIVATE_READ_FAILURE", "PRIVATE_PAYLOAD", "PRIVATE_OWNER_ERROR", input.LeaseFence} {
				if private != "" && strings.Contains(logs.String(), private) {
					t.Fatal("memory observation exposed private data")
				}
			}
		})
	}
}
