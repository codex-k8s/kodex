package workload

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/libs/go/runtimepolicywire"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

// imagePreparationFixture supplies distinct synthetic role and relay images tied to the controller contract.
// imagePreparationFixture задаёт разные тестовые образы роли и relay, связанные с контрактом контроллера.
func imagePreparationFixture(t *testing.T) (*Manager, runtimecontract.RuntimeImagePreparationWork) {
	t.Helper()
	config := testManagerConfig()
	manager := &Manager{config: config}
	roleDigest := "sha256:" + strings.Repeat("a", 64)
	work := runtimecontract.RuntimeImagePreparationWork{
		Profile: runtimecontract.RuntimeImagePreparationProfile,
		TaskRef: "rip_fixture123", TaskAttempt: 1, ExecutionAttempt: 1,
		Scope:      runtimecontract.WorkspaceStorageScope{OrganizationRef: "org_fixture123", ProjectRef: "prj_fixture123", SessionRef: "ses_fixture123", AgentRef: "agt_fixture123"},
		RootRunRef: "run_fixture_root", RunRef: "run_fixture_child", NodeRef: "node_fixture123", TurnRef: "turn_fixture123",
		CandidateDigest: strings.Repeat("c", 64), DeadlineUnix: 1_798_000_100,
		RoleImage:                   runtimecontract.RuntimeImagePreparationImage{Reference: config.PromotedRoleImageRepository + "@" + roleDigest, Digest: roleDigest},
		RelayImage:                  runtimecontract.RuntimeImagePreparationImage{Reference: config.DefaultRoleImageReference, Digest: testDefaultDigest},
		RoleRuntimeContractRevision: config.RoleRuntimeContractRevision,
		RoleRuntimeContractSHA256:   config.RoleRuntimeContractSHA256,
	}
	digest, err := work.Digest()
	if err != nil {
		t.Fatal(err)
	}
	work.InputDigest = digest
	return manager, work
}

// TestRuntimeImagePreparationPodIsCredentialFree exercises the actual Pod producer for a custom image, a shared default image and a foreign reference.
// TestRuntimeImagePreparationPodIsCredentialFree проверяет producer Pod для пользовательского образа, общего базового образа и чужой ссылки.
func TestRuntimeImagePreparationPodIsCredentialFree(t *testing.T) {
	manager, work := imagePreparationFixture(t)
	render := func(work runtimecontract.RuntimeImagePreparationWork, target string) (*corev1.Pod, error) {
		t.Helper()
		digest, err := work.Digest()
		if err != nil {
			t.Fatal(err)
		}
		work.InputDigest = digest
		return manager.runtimeImagePreparationPod(work, target)
	}
	pod, err := render(work, "worker-2.fixture.invalid")
	if err != nil {
		t.Fatal(err)
	}
	if pod.Spec.AutomountServiceAccountToken == nil || *pod.Spec.AutomountServiceAccountToken ||
		pod.Spec.NodeName != "" || pod.Spec.HostNetwork || len(pod.Spec.ImagePullSecrets) != 0 ||
		pod.Spec.RestartPolicy != corev1.RestartPolicyNever || len(pod.Spec.Volumes) != 2 || len(pod.Spec.Containers) != 2 {
		t.Fatal("preparation Pod contains an unexpected grant, direct node bind or workload shape")
	}
	rule := pod.Spec.Affinity.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[0].MatchFields[0]
	if rule.Key != "metadata.name" || rule.Operator != corev1.NodeSelectorOpIn || len(rule.Values) != 1 || rule.Values[0] != "worker-2.fixture.invalid" {
		t.Fatal("preparation Pod did not keep the trusted scheduler restriction")
	}
	for index, container := range pod.Spec.Containers {
		expected := []string{work.RoleImage.Reference, work.RelayImage.Reference}[index]
		if container.Image != expected || len(container.Env) != 0 || len(container.EnvFrom) != 0 ||
			len(container.Command) != 0 ||
			len(container.Args) != 1 || container.Args[0] != "runtime-prepare-workspace" ||
			len(container.VolumeMounts) != 1 || pod.Spec.Volumes[index].EmptyDir == nil {
			t.Fatal("preparation Pod did not constrain the protected command and scratch mount")
		}
	}
	if pod.Spec.ActiveDeadlineSeconds == nil || *pod.Spec.ActiveDeadlineSeconds != 180 {
		t.Fatal("default preparation lifetime changed")
	}
	work.ImagePreparationSeconds = 1200
	work.RoleImage = work.RelayImage
	pod, err = render(work, "")
	if err != nil || len(pod.Spec.Containers) != 1 || pod.Spec.ActiveDeadlineSeconds == nil || *pod.Spec.ActiveDeadlineSeconds != 1200 {
		t.Fatal("one default image should use a single preparation container")
	}
	work.RoleImage.Reference = "foreign.example/kodex/roles@" + work.RoleImage.Digest
	if _, err := render(work, ""); err == nil {
		t.Fatal("accepted a foreign image during preparation")
	}
}

// TestObserveRuntimeImagePreparationRejectsStaleAndPartialProof pins a successful two-image receipt to its exact non-replaced scheduling node.
// TestObserveRuntimeImagePreparationRejectsStaleAndPartialProof привязывает квитанцию двух образов к точной незаменённой ноде.
func TestObserveRuntimeImagePreparationRejectsStaleAndPartialProof(t *testing.T) {
	manager, work := imagePreparationFixture(t)
	const nodeName = "worker-2.fixture.invalid"
	observedAt := time.Unix(work.DeadlineUnix, 0).Add(-time.Minute)
	pod, err := manager.runtimeImagePreparationPod(work, nodeName)
	if err != nil {
		t.Fatal(err)
	}
	pod.UID = "40000000-0000-4000-8000-000000000001"
	pod.CreationTimestamp = metav1.NewTime(observedAt.Add(-10 * time.Second))
	pod.Spec.NodeName = nodeName
	pod.Status.Phase = corev1.PodSucceeded
	for _, container := range pod.Spec.Containers {
		pod.Status.ContainerStatuses = append(pod.Status.ContainerStatuses, corev1.ContainerStatus{
			Name: container.Name, Image: container.Image, ImageID: container.Image,
			ContainerID: "containerd://synthetic-" + container.Name,
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
				StartedAt: metav1.NewTime(observedAt.Add(-5 * time.Second)), FinishedAt: metav1.NewTime(observedAt.Add(-2 * time.Second)),
			}},
		})
	}
	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: nodeName, UID: "40000000-0000-4000-8000-000000000002",
			CreationTimestamp: metav1.NewTime(observedAt.Add(-time.Hour))},
		Status: corev1.NodeStatus{Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue},
			{Type: corev1.NodeDiskPressure, Status: corev1.ConditionFalse}}},
	}
	if receipt, ok := manager.observeRuntimeImagePreparation(work, nodeName, pod, node, observedAt, runtimeImagePreparationReportEvidenceAge); !ok || !receipt.Matches(work) {
		t.Fatal("did not accept the exact successful prepare Pod on its original ready node")
	}
	// An observation near the finish-evidence limit cannot support a full handoff.
	// Наблюдение рядом с пределом возраста завершения не оставляет полный срок передачи.
	nearExpiry := observedAt.Add(runtimeImagePreparationReportEvidenceAge)
	if _, ok := manager.observeRuntimeImagePreparation(work, nodeName, pod, node, nearExpiry, runtimeImagePreparationReportEvidenceAge); ok {
		t.Fatal("issued a receipt without time for a complete handoff")
	}
	if _, ok := manager.observeRuntimeImagePreparation(work, nodeName, pod, node, nearExpiry, runtimeImagePreparationFinishedEvidenceAge); !ok {
		t.Fatal("rejected the same observation within the existing handoff limit")
	}
	if _, ok := manager.observeRuntimeImagePreparation(work, nodeName, pod, node, nearExpiry.Add(runtimecontract.RuntimeImagePreparationMaximumAge), runtimeImagePreparationFinishedEvidenceAge); ok {
		t.Fatal("accepted a handoff after completed evidence expired")
	}
	for name, modify := range map[string]func(*corev1.Pod, *corev1.Node){
		"missing relay": func(pod *corev1.Pod, _ *corev1.Node) {
			pod.Status.ContainerStatuses = pod.Status.ContainerStatuses[:1]
		},
		"wrong role": func(pod *corev1.Pod, _ *corev1.Node) {
			pod.Status.ContainerStatuses[0].ImageID = work.RelayImage.Reference
		},
		"replaced node": func(pod *corev1.Pod, node *corev1.Node) {
			node.CreationTimestamp = metav1.NewTime(pod.CreationTimestamp.Add(time.Second))
		},
		"disk pressure": func(_ *corev1.Pod, node *corev1.Node) {
			node.Status.Conditions[1].Status = corev1.ConditionTrue
		},
		"wrong affinity": func(pod *corev1.Pod, _ *corev1.Node) {
			pod.Spec.Affinity = nil
		},
		"credential injected": func(pod *corev1.Pod, _ *corev1.Node) {
			pod.Spec.Containers[0].EnvFrom = []corev1.EnvFromSource{{SecretRef: &corev1.SecretEnvSource{}}}
		},
		"changed task digest": func(pod *corev1.Pod, _ *corev1.Node) {
			pod.Annotations["runtime.kodex.dev/image-preparation-input-digest"] = strings.Repeat("f", 64)
		},
	} {
		t.Run(name, func(t *testing.T) {
			changedPod, changedNode := pod.DeepCopy(), node.DeepCopy()
			modify(changedPod, changedNode)
			if _, ok := manager.observeRuntimeImagePreparation(work, nodeName, changedPod, changedNode, observedAt, runtimeImagePreparationFinishedEvidenceAge); ok {
				t.Fatal("accepted a partial or changed preparation receipt")
			}
		})
	}
}

// TestRuntimeImagePreparationSchedulingSignal distinguishes an exact scheduling delay, quota refusal and permanent rejection.
// TestRuntimeImagePreparationSchedulingSignal различает ожидание размещения точного Pod, отказ по квоте и постоянный отказ.
func TestRuntimeImagePreparationSchedulingSignal(t *testing.T) {
	manager, work := imagePreparationFixture(t)
	now := time.Now()
	work.DeadlineUnix = now.Add(90 * time.Second).Unix()
	work.ActiveBudgetSeconds = 90
	digest, err := work.Digest()
	if err != nil {
		t.Fatal(err)
	}
	work.InputDigest = digest
	roundtrip, ok := runtimepolicywire.ImagePreparationFromProto(runtimepolicywire.ImagePreparationToProto(work))
	if !ok || roundtrip != work {
		t.Fatal("preparation budget changed in transit")
	}
	desired, err := manager.runtimeImagePreparationPod(work, "")
	if err != nil {
		t.Fatal(err)
	}
	desired.Status = corev1.PodStatus{Phase: corev1.PodPending, Conditions: []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: corev1.PodReasonUnschedulable, Message: "synthetic internal details"}}}
	manager.client = fake.NewSimpleClientset(desired)
	result, err := manager.ReconcileRuntimeImagePreparation(t.Context(), work, now)
	if err != nil || result == nil || result.Failure != runtimecontract.RuntimeImagePreparationSchedulingBlocked {
		t.Fatal("scheduler refusal did not pause the unassigned preparation", err)
	}
	report, valid := runtimepolicywire.ImagePreparationObservationFromProto(runtimepolicywire.ImagePreparationObservationToProto(*result))
	if !valid || report != *result {
		t.Fatal("scheduler report changed in transit")
	}
	for cause, want := range map[string]string{"exceeded quota: synthetic": runtimecontract.RuntimeImagePreparationSchedulingBlocked, "rejected by admission": runtimecontract.RuntimeImagePreparationImageRejected} {
		client := fake.NewSimpleClientset()
		client.PrependReactor("create", "pods", func(ktesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, desired.Name, errors.New(cause))
		})
		manager.client = client
		result, err = manager.ReconcileRuntimeImagePreparation(t.Context(), work, now)
		if err != nil || result == nil || result.Failure != want {
			t.Fatal("quota and permanent refusal were not distinguished", want, err)
		}
	}
}
