package callback

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// callbackWriterPodUID gives the fake API the same writer identity on Get and List.
// callbackWriterPodUID задаёт подставному API одну идентичность писателя для Get и List.
const callbackWriterPodUID = "20000000-0000-4000-8000-000000000001"

// prepareWorkspaceCallbackVolume creates the accepted volume incarnation before turn materialization.
// prepareWorkspaceCallbackVolume создаёт подтверждённое поколение тома до материализации хода.
func prepareWorkspaceCallbackVolume(t *testing.T, client *fake.Clientset, input *runtimecontract.RunnerInput, storageClass string) {
	t.Helper()
	client.PrependReactor("create", "pods", func(action k8stesting.Action) (bool, k8sruntime.Object, error) {
		action.(k8stesting.CreateAction).GetObject().(*corev1.Pod).UID = callbackWriterPodUID
		return false, nil, nil
	})
	input.AssistantScope = runtimecontract.AssistantScopeNone
	input.SessionRef, input.AgentRef = "ses_workspace000", "agt_workspace000"
	scope := runtimecontract.WorkspaceStorageScope{OrganizationRef: input.OrganizationRef, ProjectRef: input.ProjectRef, SessionRef: input.SessionRef, AgentRef: input.AgentRef}
	preparation := runtimecontract.WorkspaceVolumePreparation{Scope: scope, WorkspaceRef: "wks_workspace000", TaskRef: "svt_workspace000", PVCUID: "30000000-0000-4000-8000-000000000001", VolumeGeneration: 1}
	input.WorkspaceStorage = &runtimecontract.WorkspaceStorageBinding{Profile: runtimecontract.WorkspaceStorageProfile, Scope: scope,
		WorkspaceRef: preparation.WorkspaceRef, Generation: 1, VolumeReady: &runtimecontract.WorkspaceVolumeReady{Schema: runtimecontract.WorkspaceVolumeReadySchema, Preparation: preparation, Device: 31, Inode: 47}}
	labels, annotations, err := runtimecontract.SessionVolumeMetadata(input.OrganizationRef, input.ProjectRef, input.SessionRef)
	if err != nil {
		t.Fatal(err)
	}
	annotations["workspace.kodex.dev/workspace-ref"] = preparation.WorkspaceRef
	annotations["workspace.kodex.dev/volume-generation"] = "1"
	name, err := runtimecontract.SessionPVCName(input.SessionRef)
	if err != nil {
		t.Fatal(err)
	}
	mode := corev1.PersistentVolumeFilesystem
	claim := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "kodex-runtime", UID: types.UID(preparation.PVCUID), ResourceVersion: "1", Labels: labels, Annotations: annotations},
		Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &storageClass, VolumeMode: &mode, VolumeName: "pv-runtime-test", AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("20Gi")}}},
		Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound}}
	if _, err := client.CoreV1().PersistentVolumeClaims(claim.Namespace).Create(t.Context(), claim, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
}

// workspaceBindOwner exposes only ObserveWorkspace. An accidental second RPC kind fails the test.
// workspaceBindOwner реализует только ObserveWorkspace. Любой посторонний RPC завершит тест ошибкой.
type workspaceBindOwner struct {
	controlplanev1.RuntimeWorkServiceClient
	observe func(*controlplanev1.ObserveWorkspaceRequest) (*controlplanev1.ObserveWorkspaceResponse, error)
}

// ObserveWorkspace records the exact request issued by the callback without opening a socket.
// ObserveWorkspace передаёт точный запрос обработчика тестовому наблюдателю без сетевых соединений.
func (owner workspaceBindOwner) ObserveWorkspace(_ context.Context, request *controlplanev1.ObserveWorkspaceRequest, _ ...grpc.CallOption) (*controlplanev1.ObserveWorkspaceResponse, error) {
	return owner.observe(request)
}

// TestWorkspaceBindCallback exercises the callback route with an issued ticket, a real workload
// manager over a fake client, and a synthetic owner. Only a fresh exact receipt may escape.
// TestWorkspaceBindCallback проверяет маршрут с выданным билетом, штатным менеджером поверх
// подставного клиента и тестовым владельцем. Наружу выходит только точная действующая квитанция.
func TestWorkspaceBindCallback(t *testing.T) {
	for _, test := range []struct {
		name          string
		status, calls int
	}{
		{"recovered_timeout", 200, 2}, {"timeout", 504, 3}, {"revoked", 409, 1},
		{"lost", 200, 2}, {"unavailable", 503, 3}, {"canceled", 503, 1}, {"denied", 404, 1}, {"wrong_ticket", 404, 0}, {"foreign_turn", 404, 0},
		{"pod_changed", 409, 1}, {"pvc_changed", 409, 1}, {"released", 503, 2}, {"stale_generation", 503, 2}, {"stale_lease", 503, 2},
		{"old_tuple", 503, 2}, {"stale_pod", 503, 2}, {"stale_pvc", 503, 2}, {"wrong_phase", 503, 2}, {"wrong_state", 503, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			manager, client, input, _, ticket := executionRouteFixture(t, true)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			pvcUID := input.WorkspaceStorage.VolumeReady.Preparation.PVCUID
			newUID := "50000000-0000-4000-8000-000000000001"
			ack := runtimecontract.WorkspaceWriterAcknowledgement{Schema: runtimecontract.WorkspaceWriterAcknowledgementSchema,
				Scope: input.WorkspaceStorage.Scope, WorkspaceRef: input.WorkspaceStorage.WorkspaceRef, Generation: input.WorkspaceStorage.Generation,
				Writer: runtimecontract.WorkspaceWriterCommitment{RunRef: input.RunRef, NodeRef: input.NodeRef, TurnRef: input.TurnRef,
					RuntimeRevisionRef: input.RuntimeRevisionRef, RuntimeRevisionVersion: input.RuntimeRevisionVersion,
					RuntimeRevisionDigest: input.RuntimeRevisionDigest, ExecutionBindingDigest: input.ExecutionBindingDigest, InputDigest: input.InputDigest,
					LeaseRef: input.LeaseRef, LeaseGeneration: input.LeaseGeneration, Attempt: input.Attempt, PodUID: callbackWriterPodUID, PVCUID: pvcUID}}
			if !ack.Matches(input) {
				t.Fatal("invalid current writer fixture")
			}
			reads, calls := 0, 0
			client.PrependReactor("get", "secrets", func(action k8stesting.Action) (bool, k8sruntime.Object, error) {
				if calls > 0 && test.name == "revoked" {
					return true, nil, context.Canceled
				}
				return false, nil, nil
			})
			client.PrependReactor("get", "pods", func(action k8stesting.Action) (bool, k8sruntime.Object, error) {
				if calls == 0 || test.name != "pod_changed" {
					return false, nil, nil
				}
				obj, err := client.Tracker().Get(action.GetResource(), action.GetNamespace(), action.(k8stesting.GetAction).GetName())
				if err != nil {
					return true, nil, err
				}
				obj.(*corev1.Pod).UID = types.UID(newUID)
				return true, obj, nil
			})
			client.PrependReactor("get", "persistentvolumeclaims", func(action k8stesting.Action) (bool, k8sruntime.Object, error) {
				reads++
				if calls == 0 || test.name != "pvc_changed" {
					return false, nil, nil
				}
				obj, err := client.Tracker().Get(action.GetResource(), action.GetNamespace(), action.(k8stesting.GetAction).GetName())
				if err != nil {
					return true, nil, err
				}
				obj.(*corev1.PersistentVolumeClaim).UID = types.UID(newUID)
				return true, obj, nil
			})
			want := &controlplanev1.ObserveWorkspaceRequest{Mutation: &controlplanev1.MutationContext{IdempotencyKey: stableKey(input.LeaseRef, "workspace:"+runtimecontract.WorkspaceObserveBind)},
				LeaseRef: input.LeaseRef, Fence: input.LeaseFence, Generation: input.LeaseGeneration, RuntimeRevisionDigest: input.RuntimeRevisionDigest,
				ExecutionBindingDigest: input.ExecutionBindingDigest, WorkspaceRef: ack.WorkspaceRef, WorkspaceGeneration: ack.Generation,
				Phase: controlplanev1.RuntimeWorkspaceObservationPhase_RUNTIME_WORKSPACE_OBSERVATION_PHASE_BIND, PodUid: callbackWriterPodUID, PvcUid: pvcUID}
			owner := workspaceBindOwner{observe: func(in *controlplanev1.ObserveWorkspaceRequest) (*controlplanev1.ObserveWorkspaceResponse, error) {
				calls++
				if !proto.Equal(want, in) || reads != calls*2 {
					t.Fatal("BIND changed identity or skipped physical readback")
				}
				if test.name == "denied" {
					return nil, status.Error(codes.PermissionDenied, "fixture-owner")
				}
				if test.name == "canceled" {
					cancel()
				}
				if test.name == "timeout" || calls == 1 && (test.name == "recovered_timeout" || test.name == "revoked") {
					return nil, status.Error(codes.DeadlineExceeded, "fixture-owner")
				}
				if calls == 1 || test.name == "unavailable" {
					return nil, status.Error(codes.Unavailable, "fixture-owner")
				}
				receipt := &controlplanev1.ObserveWorkspaceResponse{CurrentTuple: true, StorageState: "WRITING", CommittedPhase: runtimecontract.WorkspaceObserveBind}
				candidate := ack
				switch test.name {
				case "released":
					receipt.WriterReleased = true
				case "old_tuple":
					receipt.CurrentTuple = false
				case "wrong_state":
					receipt.StorageState = "BLOCKED"
				case "wrong_phase":
					receipt.CommittedPhase = runtimecontract.WorkspaceObserveQuiescent
				case "stale_generation":
					candidate.Generation++
				case "stale_lease":
					candidate.Writer.LeaseGeneration++
				case "stale_pod":
					candidate.Writer.PodUID = newUID
				case "stale_pvc":
					candidate.Writer.PVCUID = newUID
				}
				raw, err := runtimecontract.EncodeWorkspaceWriterAcknowledgement(candidate)
				if err != nil {
					t.Fatal("invalid encoded receipt", err)
				}
				receipt.WriterAcknowledgement = raw
				return receipt, nil
			}}
			server := &Server{manager: manager, config: Config{RequestTimeout: 3 * time.Second}, control: &controlplaneclient.Client{Runtime: owner}}
			body, err := json.Marshal(runtimecontract.RunnerWorkspaceObservation{RuntimeRevisionDigest: input.RuntimeRevisionDigest,
				Phase: runtimecontract.WorkspaceObserveBind, WorkspaceRef: ack.WorkspaceRef, Generation: ack.Generation})
			if err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/executions/"+input.LeaseRef+"/workspace", bytes.NewReader(body))
			if test.name == "wrong_ticket" {
				ticket = strings.Repeat("0", 64)
			}
			request.Header.Set("Authorization", "Bearer "+ticket)
			bindTestExecutionHeaders(request, input, "workspace")
			if test.name == "foreign_turn" {
				request.Header.Set("X-Kodex-Turn-Ref", "turn_another0")
			}
			response := httptest.NewRecorder()
			client.ClearActions()
			server.route(response, request)
			if response.Code != test.status || calls != test.calls {
				t.Fatalf("HTTP %d, owner calls %d, volume reads %d", response.Code, calls, reads)
			}
			if test.calls == 0 && reads != 0 {
				t.Fatal("unauthorized request reached volume")
			}
			if test.status == 200 {
				decoded, err := runtimecontract.DecodeWorkspaceWriterAcknowledgement(response.Body.Bytes())
				if err != nil || decoded != ack || !decoded.Matches(input) {
					t.Fatal("lost exact acknowledgement")
				}
			} else if strings.Contains(response.Body.String(), "fixture-owner") || strings.Contains(response.Body.String(), input.LeaseRef) || strings.Contains(response.Body.String(), ack.WorkspaceRef) || bytes.Contains(response.Body.Bytes(), []byte("writer")) {
				t.Fatal("error disclosed writer or upstream details")
			}
			for _, action := range client.Actions() {
				if action.GetVerb() != "get" && action.GetVerb() != "list" {
					t.Fatal("BIND mutated a workload")
				}
			}
		})
	}
}
