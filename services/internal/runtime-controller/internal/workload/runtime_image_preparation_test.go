package workload

import (
	"errors"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/libs/go/runtimepolicywire"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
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
	for cause, want := range map[string]string{
		"exceeded quota: synthetic, requested: pods=1, used: pods=3, limited: pods=3":                                                                                            runtimecontract.RuntimeImagePreparationSchedulingBlocked,
		"exceeded quota: synthetic, requested: requests.cpu=50m,requests.memory=128Mi, used: requests.cpu=975m,requests.memory=1Gi, limited: requests.cpu=1,requests.memory=1Gi": runtimecontract.RuntimeImagePreparationSchedulingBlocked,
		"exceeded quota: synthetic, requested: pods=1, used: pods=0, limited: pods=0":                                                                                            runtimecontract.RuntimeImagePreparationImageRejected,
		"exceeded quota: synthetic, requested: limits.cpu=1,limits.memory=512Mi, used: limits.cpu=500m,limits.memory=1Gi, limited: limits.cpu=1,limits.memory=128Mi":             runtimecontract.RuntimeImagePreparationImageRejected,
		"exceeded quota: synthetic, requested: requests.cpu=50m, used: requests.cpu=20m, limited: requests.cpu=2":                                                                runtimecontract.RuntimeImagePreparationImageRejected,
		"exceeded quota: synthetic, requested: pods=1, used: cpu=1, limited: pods=1":                                                                                             runtimecontract.RuntimeImagePreparationImageRejected,
		"exceeded quota: synthetic, requested: pods=1,pods=1, used: pods=1, limited: pods=1":                                                                                     runtimecontract.RuntimeImagePreparationImageRejected,
		"exceeded quota: synthetic": runtimecontract.RuntimeImagePreparationImageRejected,
		"rejected by admission":     runtimecontract.RuntimeImagePreparationImageRejected,
	} {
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

// TestRuntimeImagePreparationPinnedWorkspaceAdmission keeps a pinned probe off a pressured node,
// checks permanent local volume failure and allows a new observation once the same node is ready.
// TestRuntimeImagePreparationPinnedWorkspaceAdmission не размещает проверку закреплённого тома
// при давлении на ноду, различает потерю тома и повторяет проверку после освобождения ноды.
func TestRuntimeImagePreparationPinnedWorkspaceAdmission(t *testing.T) {
	manager, work := imagePreparationFixture(t)
	now := time.Now()
	work.ActiveBudgetSeconds = 90
	work.DeadlineUnix = now.Add(90 * time.Second).Unix()
	work.WorkspacePVCUID = "30000000-0000-4000-8000-000000000001"
	var err error
	work.InputDigest, err = work.Digest()
	if err != nil {
		t.Fatal(err)
	}
	name, err := runtimecontract.SessionPVCName(work.Scope.SessionRef)
	if err != nil {
		t.Fatal(err)
	}
	labels, annotations, err := runtimecontract.SessionVolumeMetadata(work.Scope.OrganizationRef, work.Scope.ProjectRef, work.Scope.SessionRef)
	if err != nil {
		t.Fatal(err)
	}
	node := schedulingNodeFixture("worker")
	annotations["volume.kubernetes.io/selected-node"] = node.Name
	class := "local-path"
	pvc := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: manager.config.RuntimeNamespace, UID: types.UID(work.WorkspacePVCUID), Labels: labels, Annotations: annotations},
		Spec:       corev1.PersistentVolumeClaimSpec{StorageClassName: &class, VolumeName: "synthetic-volume"},
		Status:     corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound},
	}
	check := func(want string) {
		t.Helper()
		client := fake.NewSimpleClientset(pvc.DeepCopy(), node.DeepCopy())
		manager.client = client
		observation, err := manager.ReconcileRuntimeImagePreparation(t.Context(), work, now)
		if err != nil || want != "" && (observation == nil || observation.Failure != want) || want == "" && observation != nil {
			t.Fatal("unexpected admission for pinned workspace", want, err)
		}
		created := 0
		for _, action := range client.Actions() {
			switch action.GetVerb() + "/" + action.GetResource().Resource {
			case "get/pods", "get/persistentvolumeclaims", "list/nodes":
			case "create/pods":
				created++
			default:
				t.Fatal("unexpected authorization boundary in preparation")
			}
		}
		if want != "" && created != 0 || want == "" && created != 1 {
			t.Fatal("incorrect number of preparation Pods", created)
		}
	}
	node.Spec.Unschedulable = true
	check(runtimecontract.RuntimeImagePreparationSchedulingBlocked)
	node.Spec.Unschedulable = false
	check("")
	node.Status.Allocatable[corev1.ResourceCPU] = resource.MustParse("10m")
	check(runtimecontract.RuntimeImagePreparationWorkspaceUnavailable)
	pvc.Status.Phase = corev1.ClaimLost
	check(runtimecontract.RuntimeImagePreparationWorkspaceUnavailable)
}

// TestRuntimeImagePreparationEarlyImageFailure distinguishes a final image configuration error
// from a retryable pull. Neither untrusted kubelet text nor extra authorization may cross the report.
// TestRuntimeImagePreparationEarlyImageFailure отличает постоянную ошибку конфигурации образа
// от временной ошибки загрузки. Текст kubelet и дополнительные полномочия не попадают в отчёт.
func TestRuntimeImagePreparationEarlyImageFailure(t *testing.T) {
	manager, work := imagePreparationFixture(t)
	now := time.Now()
	work.ActiveBudgetSeconds = 90
	work.DeadlineUnix = now.Add(90 * time.Second).Unix()
	var err error
	work.InputDigest, err = work.Digest()
	if err != nil {
		t.Fatal(err)
	}
	pod, err := manager.runtimeImagePreparationPod(work, "")
	if err != nil {
		t.Fatal(err)
	}
	node := schedulingNodeFixture("worker")
	pod.Spec.NodeName = node.Name
	pod.Status.Phase = corev1.PodPending
	for _, test := range []struct {
		reason  string
		elapsed time.Duration
		want    string
	}{
		{"InvalidImageName", 0, runtimecontract.RuntimeImagePreparationImageRejected},
		{"ErrImageNeverPull", 0, runtimecontract.RuntimeImagePreparationImageRejected},
		{"ImagePullBackOff", 0, ""},
		{"ErrImagePull", 71 * time.Second, runtimecontract.RuntimeImagePreparationRegistryUnavailable},
		{"ContainerCreating", 90 * time.Second, runtimecontract.RuntimeImagePreparationDeadlineExceeded},
	} {
		pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "prepare-role", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: test.reason, Message: "synthetic internal details"}}}}
		manager.client = fake.NewSimpleClientset(pod.DeepCopy(), node.DeepCopy())
		got, err := manager.ReconcileRuntimeImagePreparation(t.Context(), work, now.Add(test.elapsed))
		if err != nil || test.want != "" && (got == nil || got.Failure != test.want) || test.want == "" && got != nil {
			t.Fatal("incorrect handling of image waiting reason", test.reason, err)
		}
	}
}

// TestRuntimeImagePreparationAdmissionIdentity rejects unrelated, malformed and unbounded errors
// even when their message resembles a valid temporary quota refusal.
// TestRuntimeImagePreparationAdmissionIdentity отклоняет посторонние, неполные и неограниченные
// ошибки, даже если их текст напоминает временное превышение квоты.
func TestRuntimeImagePreparationAdmissionIdentity(t *testing.T) {
	const cause = "exceeded quota: synthetic, requested: pods=1, used: pods=3, limited: pods=3"
	status := apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "probe", errors.New(cause))
	if !temporaryPreparationQuota(status, "probe") || temporaryPreparationQuota(status, "different") || temporaryPreparationQuota(errors.New(status.Error()), "probe") {
		t.Fatal("quota identity or typed status was ignored")
	}
	status.ErrStatus.Details.Kind = "nodes"
	if temporaryPreparationQuota(status, "probe") || preparationQuotaValues("requests.cpu=1e99999999") != nil {
		t.Fatal("invalid quota evidence accepted")
	}
}

// TestRuntimeImagePreparationColdHandoff replays a 59-second image pull across a controller restart.
// The isolated registry fixture may supply its verified manifest digest and measured duration.
// The complete receipt must remain fresh through the last Kubernetes read before credential materialization.
// TestRuntimeImagePreparationColdHandoff воспроизводит загрузку образа за 59 секунд с перезапуском контроллера.
// Изолированный тест реестра может передать проверенный дайджест манифеста и измеренную длительность.
// Квитанция должна оставаться свежей до последнего чтения Kubernetes перед выдачей учётных данных.
func TestRuntimeImagePreparationColdHandoff(t *testing.T) {
	pull := 59 * time.Second
	measured := os.Getenv("KODEX_TEST_COLD_PULL_DURATION")
	digest := os.Getenv("KODEX_TEST_COLD_PULL_DIGEST")
	if measured != "" || digest != "" {
		var err error
		pull, err = time.ParseDuration(measured)
		if err != nil || pull < 59*time.Second || pull >= 95*time.Second || digest == "" {
			t.Fatal("invalid cold pull fixture")
		}
	}
	synctest.Test(t, func(t *testing.T) {
		manager, work := imagePreparationFixture(t)
		if digest != "" {
			work.RoleImage.Digest = digest
			work.RoleImage.Reference = manager.config.PromotedRoleImageRepository + "@" + digest
		}
		work.DeadlineUnix = time.Now().Add(180 * time.Second).Unix()
		var err error
		work.InputDigest, err = work.Digest()
		if err != nil {
			t.Fatal(err)
		}
		pod, err := manager.runtimeImagePreparationPod(work, "")
		if err != nil {
			t.Fatal(err)
		}
		node := schedulingNodeFixture("cold-worker")
		node.UID = "40000000-0000-4000-8000-000000000002"
		node.CreationTimestamp = metav1.NewTime(time.Now().Add(-time.Hour))
		pod.UID = "40000000-0000-4000-8000-000000000001"
		pod.CreationTimestamp = metav1.Now()
		pod.Spec.NodeName = node.Name
		pod.Status.Phase = corev1.PodPending
		client := fake.NewSimpleClientset(pod, &node)
		manager.client = client
		time.Sleep(31 * time.Second)
		if observed, err := manager.ReconcileRuntimeImagePreparation(t.Context(), work, time.Now()); observed != nil || err != nil {
			t.Fatal("cold preparation closed at the projection deadline", err)
		}
		restarted := &Manager{config: manager.config, client: client}
		time.Sleep(pull - 31*time.Second)
		started := metav1.Now()
		time.Sleep(time.Second)
		pod.Status.Phase = corev1.PodSucceeded
		for _, container := range pod.Spec.Containers {
			pod.Status.ContainerStatuses = append(pod.Status.ContainerStatuses, corev1.ContainerStatus{
				Name: container.Name, Image: container.Image, ImageID: container.Image,
				ContainerID: "containerd://synthetic-" + container.Name,
				State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
					StartedAt: started, FinishedAt: metav1.Now(),
				}},
			})
		}
		if _, err := client.CoreV1().Pods(pod.Namespace).UpdateStatus(t.Context(), pod, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		observed, err := restarted.ReconcileRuntimeImagePreparation(t.Context(), work, time.Now())
		if err != nil || observed == nil || observed.Failure != "" || !observed.Matches(work) || observed.PodUID != string(pod.UID) {
			t.Fatal("restarted controller did not rejoin the exact prepared pod", err)
		}
		input := runtimecontract.RunnerInput{
			OrganizationRef: work.Scope.OrganizationRef, ProjectRef: work.Scope.ProjectRef, SessionRef: work.Scope.SessionRef, AgentRef: work.Scope.AgentRef,
			RunRef: work.RunRef, NodeRef: work.NodeRef, TurnRef: work.TurnRef, Attempt: work.ExecutionAttempt,
			ImageReference: work.RoleImage.Reference, ImageManifestDigest: work.RoleImage.Digest,
			RoleRuntimeContractRevision: work.RoleRuntimeContractRevision, RoleRuntimeContractSHA256: work.RoleRuntimeContractSHA256,
		}
		if err := restarted.VerifyRuntimeImagePreparationHandoff(t.Context(), work, observed.RuntimeImagePreparationReceipt, input, time.Now()); err != nil {
			t.Fatal("fresh handoff refused after a cold pull", err)
		}
		time.Sleep(runtimecontract.RuntimeImagePreparationMaximumAge - time.Second)
		client.PrependReactor("list", "nodes", func(ktesting.Action) (bool, runtime.Object, error) {
			time.Sleep(2 * time.Second)
			return false, nil, nil
		})
		if err := restarted.VerifyRuntimeImagePreparationHandoff(t.Context(), work, observed.RuntimeImagePreparationReceipt, input, time.Now()); err == nil {
			t.Fatal("receipt expired during node read but handoff remained authorized")
		}
	})
}
