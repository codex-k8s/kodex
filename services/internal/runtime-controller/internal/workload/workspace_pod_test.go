package workload

import (
	"context"
	k8stesting "k8s.io/client-go/testing"
	"strings"
	"testing"
	"time"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// stoppedWorkspaceContainerFixture represents the API status produced when CRI reports an exited container.
// stoppedWorkspaceContainerFixture воспроизводит статус API для завершённого контейнера по данным CRI.
func stoppedWorkspaceContainerFixture(name string) corev1.ContainerStatus {
	id := "containerd://synthetic-" + name
	return corev1.ContainerStatus{Name: name, ContainerID: id, State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
		ContainerID: id, Reason: "Completed", StartedAt: metav1.NewTime(time.Unix(1000, 0)), FinishedAt: metav1.NewTime(time.Unix(2000, 0)),
	}}}
}

// workspaceStoragePodFixture builds the actual Pod producer with safe V2 scope and fake Kubernetes objects.
// It performs no network and never treats fake UID values as a production ownership proof.
// workspaceStoragePodFixture вызывает actual Pod producer с safe V2 scope и fake Kubernetes objects.
// Сети нет; fake UID не считается production ownership proof.
func workspaceStoragePodFixture(t *testing.T) (*Manager, *fake.Clientset, runtimecontract.RunnerInput, *corev1.Pod) {
	t.Helper()
	client := fake.NewSimpleClientset()
	manager := newTestManager(t, client)
	manager.config.StorageClass = "local-path"
	execution := testExecution(false)
	execution.Revision.SessionRef, execution.Revision.AgentRef = "ses_workspace000", "agt_workspace000"
	execution.Revision.RoleRuntimeContractRevision = runtimecontract.WorkspaceStorageRuntimeContractRevision
	execution.Revision.WorkspaceStorage = &controlplanev1.RuntimeWorkspaceStorage{Profile: runtimecontract.WorkspaceStorageProfile,
		Scope: &controlplanev1.RuntimeWorkspaceScope{OrganizationRef: execution.Revision.OrganizationRef, ProjectRef: execution.Run.ProjectRef,
			SessionRef: execution.Revision.SessionRef, AgentRef: execution.Revision.AgentRef}, WorkspaceRef: "wks_workspace000", Generation: 1}
	storage := execution.Revision.WorkspaceStorage
	storage.VolumeReady = &controlplanev1.RuntimeWorkspaceVolumeReady{Schema: runtimecontract.WorkspaceVolumeReadySchema, Device: 31, Inode: 47,
		Preparation: &controlplanev1.RuntimeWorkspaceVolumePreparation{Scope: storage.Scope,
			WorkspaceRef: storage.WorkspaceRef, TaskRef: "svt_workspace000", PvcUid: "30000000-0000-4000-8000-000000000001", VolumeGeneration: 1}}
	sealTestTurnExecution(execution)
	manager.config.RoleRuntimeContractRevision = runtimecontract.WorkspaceStorageRuntimeContractRevision
	input, binding, err := manager.BuildTurnInput(execution)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runtimecontract.EncodeRunnerInput(input); err != nil {
		t.Fatalf("V2 fixture is not a valid immutable input: %v", err)
	}
	labels, annotations, err := runtimecontract.SessionVolumeMetadata(input.OrganizationRef, input.ProjectRef, input.SessionRef)
	if err != nil {
		t.Fatal(err)
	}
	annotations["workspace.kodex.dev/workspace-ref"] = storage.WorkspaceRef
	annotations["workspace.kodex.dev/volume-generation"] = "1"
	pvcName, err := runtimecontract.SessionPVCName(input.SessionRef)
	if err != nil {
		t.Fatal(err)
	}
	mode, storageClass := corev1.PersistentVolumeFilesystem, manager.config.StorageClass
	pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: pvcName, Namespace: manager.config.RuntimeNamespace,
		UID: "30000000-0000-4000-8000-000000000001", ResourceVersion: "1", Labels: labels, Annotations: annotations},
		Spec: corev1.PersistentVolumeClaimSpec{StorageClassName: &storageClass, VolumeMode: &mode, VolumeName: "pv-workspace-fixture",
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources:   corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: manager.pvcRequest.DeepCopy()}}},
		Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound}}
	if _, err := client.CoreV1().PersistentVolumeClaims(manager.config.RuntimeNamespace).Create(t.Context(), pvc, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	credentials := testCredentialProjection(input)
	pod := manager.runtimePod(input, binding, &credentials, ticketName(input.LeaseRef), runtimecontract.RuntimeTurnPodName(input.LeaseRef), "turn")
	if pod == nil {
		t.Fatal("actual V2 Pod producer rejected fixture")
	}
	pod.UID = "20000000-0000-4000-8000-000000000001"
	return manager, client, input, pod
}

// TestWorkspacePodMountsRequireBindBeforePrivateGenerationAccess checks actual producer ordering and isolation.
// Neither provider nor relay receives the full private PVC root or writable proof metadata.
// TestWorkspacePodMountsRequireBindBeforePrivateGenerationAccess проверяет actual producer ordering и isolation.
// Provider и relay не получают полный private PVC root или writable proof metadata.
func TestWorkspacePodMountsRequireBindBeforePrivateGenerationAccess(t *testing.T) {
	manager, _, input, pod := workspaceStoragePodFixture(t)
	if !manager.workspaceStoragePodMatches(input, pod) || pod.Spec.InitContainers[0].Args[0] != "runtime-bind-workspace" {
		t.Fatal("actual V2 Pod failed owned storage validation")
	}
	for _, mount := range pod.Spec.InitContainers[0].VolumeMounts {
		if mount.MountPath == runtimecontract.RuntimeWorkspaceWorkingRoot || mount.MountPath == "/workspace/.kodex/state" {
			t.Fatal("generation/state mounted before authenticated first BIND")
		}
	}
	for _, container := range pod.Spec.Containers {
		for _, mount := range container.VolumeMounts {
			if mount.MountPath == runtimecontract.WorkspaceStorageRootMount || mount.MountPath == runtimecontract.WorkspaceMountProofPath && !mount.ReadOnly ||
				container.Name == "provider-credential-relay" && mount.Name == "session" ||
				mount.Name == "session" && mount.SubPath == "" ||
				mount.MountPath == "/workspace/.kodex/state" && mount.SubPath != runtimecontract.WorkspaceProviderStateSubPath {
				t.Fatal("private or writable metadata leaked to a runtime consumer")
			}
		}
	}
}

// TestWorkspaceStorageWritersKeepPrimaryGroupAfterPrivateDirectoryRestore prevents new files below mode0700 from drifting to the provider's UID group.
// TestWorkspaceStorageWritersKeepPrimaryGroupAfterPrivateDirectoryRestore предотвращает смену group новых файлов под mode0700 на UID group провайдера.
func TestWorkspaceStorageWritersKeepPrimaryGroupAfterPrivateDirectoryRestore(t *testing.T) {
	_, _, _, pod := workspaceStoragePodFixture(t)
	for _, group := range [][]corev1.Container{pod.Spec.InitContainers, pod.Spec.Containers} {
		for _, container := range group {
			want := int64(29000)
			if container.Name == "provider-credential-relay" {
				want = 10003
			}
			if container.SecurityContext == nil || container.SecurityContext.RunAsGroup == nil || *container.SecurityContext.RunAsGroup != want {
				t.Fatal("V2 writer primary group does not preserve restored private directory ownership")
			}
		}
	}
}

// TestWorkspacePodRejectsStorageDrift proves exact subPath, UID, mode and nested mount violations fail closed.
// TestWorkspacePodRejectsStorageDrift доказывает closed отказ при изменении subPath, UID, mode и nested mount.
func TestWorkspacePodRejectsStorageDrift(t *testing.T) {
	manager, _, input, pod := workspaceStoragePodFixture(t)
	for name, mutate := range map[string]func(*corev1.Pod){
		"old provider primary group":    func(value *corev1.Pod) { value.Spec.Containers[1].SecurityContext.RunAsGroup = int64Pointer(10002) },
		"old initializer primary group": func(value *corev1.Pod) { value.Spec.InitContainers[0].SecurityContext.RunAsGroup = int64Pointer(10001) },
		"full PVC through provider state": func(value *corev1.Pod) {
			for index := range value.Spec.Containers[1].VolumeMounts {
				if value.Spec.Containers[1].VolumeMounts[index].MountPath == "/workspace/.kodex/state" {
					value.Spec.Containers[1].VolumeMounts[index].SubPath = ""
				}
			}
		},
		"history points at private generations": func(value *corev1.Pod) {
			for index := range value.Spec.Containers[0].VolumeMounts {
				if value.Spec.Containers[0].VolumeMounts[index].MountPath == "/workspace/.kodex/state" {
					value.Spec.Containers[0].VolumeMounts[index].SubPath = "workspaces"
				}
			}
		},
		"missing pod security": func(value *corev1.Pod) { value.Spec.SecurityContext = nil },
		"recursive group change": func(value *corev1.Pod) {
			value.Spec.SecurityContext.FSGroupChangePolicy = fsGroupChangePolicyPointer(corev1.FSGroupChangeAlways)
		},
		"wrong pod group": func(value *corev1.Pod) { value.Spec.SecurityContext.FSGroup = int64Pointer(0) },
		"foreign generation": func(value *corev1.Pod) {
			value.Spec.Containers[0].VolumeMounts = append(value.Spec.Containers[0].VolumeMounts, corev1.VolumeMount{Name: "session", MountPath: "/foreign", SubPath: "workspaces/wks_foreign000/g1/tree"})
		},
		"nested work mount": func(value *corev1.Pod) {
			value.Spec.Containers[0].VolumeMounts = append(value.Spec.Containers[0].VolumeMounts, corev1.VolumeMount{Name: "tmp", MountPath: "/workspace/work/nested"})
		},
		"untrusted root": func(value *corev1.Pod) {
			value.Spec.Containers[1].VolumeMounts = append(value.Spec.Containers[1].VolumeMounts, corev1.VolumeMount{Name: "session", MountPath: runtimecontract.WorkspaceStorageRootMount})
		},
		"wrong provider UID":   func(value *corev1.Pod) { value.Spec.Containers[1].SecurityContext.RunAsUser = int64Pointer(10001) },
		"wrong owner metadata": func(value *corev1.Pod) { value.Annotations[executionBindingAnnotation] = "foreign" },
	} {
		t.Run(name, func(t *testing.T) {
			changed := pod.DeepCopy()
			mutate(changed)
			if manager.workspaceStoragePodMatches(input, changed) {
				t.Fatal("storage drift accepted")
			}
		})
	}
}

// TestWorkspaceBindRejectsLiveSecondConsumer proves RWO is not used as single-writer evidence.
// The first observation is read-only and returns exact actual UIDs; adding a consumer closes admission.
// TestWorkspaceBindRejectsLiveSecondConsumer доказывает, что RWO не является single-writer evidence.
// Первая read-only observation возвращает actual UID; новый consumer закрывает admission.
func TestWorkspaceBindRejectsLiveSecondConsumer(t *testing.T) {
	manager, client, input, pod := workspaceStoragePodFixture(t)
	ctx := context.Background()
	if err := manager.ensureSessionPVC(ctx, input); err != nil {
		t.Fatal(err)
	}
	name, _ := runtimecontract.SessionPVCName(input.SessionRef)
	pvc, err := client.CoreV1().PersistentVolumeClaims(manager.config.RuntimeNamespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pvc.UID = "30000000-0000-4000-8000-000000000001"
	if _, err := client.CoreV1().PersistentVolumeClaims(manager.config.RuntimeNamespace).Update(ctx, pvc, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().Pods(manager.config.RuntimeNamespace).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	observation, err := manager.ObserveWorkspaceBind(ctx, input)
	if err != nil || observation.PodUID != string(pod.UID) || observation.PVCUID != string(pvc.UID) {
		t.Fatalf("owned observation rejected: %v", err)
	}
	other := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "other-writer", Namespace: manager.config.RuntimeNamespace, UID: "40000000-0000-4000-8000-000000000001"},
		Spec: corev1.PodSpec{Volumes: []corev1.Volume{{Name: "work", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: name}}}}}}
	if _, err := client.CoreV1().Pods(manager.config.RuntimeNamespace).Create(ctx, other, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.ObserveWorkspaceBind(ctx, input); err == nil {
		t.Fatal("second PVC consumer accepted")
	}
}

// TestWorkspaceBindAcceptsJoinedPreparationWithoutInitContainers exercises the owner observer
// with a completed preparation Pod still present during acknowledgement cleanup. Every declared
// container needs positive terminal identity; phase alone and missing statuses remain denied.
// TestWorkspaceBindAcceptsJoinedPreparationWithoutInitContainers проверяет owner observer,
// пока завершённый preparation Pod ещё виден при очистке после ACK. Каждый объявленный
// container требует positive terminal identity; одной phase и неполных statuses недостаточно.
func TestWorkspaceBindAcceptsJoinedPreparationWithoutInitContainers(t *testing.T) {
	manager, client, input, pod := workspaceStoragePodFixture(t)
	ctx := t.Context()
	if _, err := client.CoreV1().Pods(manager.config.RuntimeNamespace).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	name, _ := runtimecontract.SessionPVCName(input.SessionRef)
	helper := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "volume-preparation", Namespace: manager.config.RuntimeNamespace, UID: "40000000-0000-4000-8000-000000000001"},
		Spec:   corev1.PodSpec{Containers: []corev1.Container{{Name: "volume"}}, Volumes: []corev1.Volume{{Name: "session", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: name}}}}},
		Status: corev1.PodStatus{Phase: corev1.PodSucceeded, ContainerStatuses: []corev1.ContainerStatus{stoppedWorkspaceContainerFixture("volume")}}}
	if _, err := client.CoreV1().Pods(manager.config.RuntimeNamespace).Create(ctx, helper, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	client.ClearActions()
	observed, err := manager.ObserveWorkspaceBind(ctx, input)
	if err != nil || observed.PodUID != string(pod.UID) {
		t.Fatalf("positively joined preparation blocks BIND: %v", err)
	}
	for _, action := range client.Actions() {
		if action.GetVerb() != "get" && action.GetVerb() != "list" {
			t.Fatal("observation mutated physical resources", action.GetVerb())
		}
	}
	for name, change := range map[string]func(*corev1.Pod){
		"missing status": func(p *corev1.Pod) { p.Status.ContainerStatuses = nil },
		"waiting": func(p *corev1.Pod) {
			p.Status.ContainerStatuses[0].State = corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{}}
		},
		"kubelet synthetic termination preserves old container ID": func(p *corev1.Pod) {
			p.Status.Phase = corev1.PodFailed
			p.Status.ContainerStatuses[0].State = corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 137, Reason: "ContainerStatusUnknown"}}
		},
		"different termination container ID": func(p *corev1.Pod) {
			p.Status.ContainerStatuses[0].State.Terminated.ContainerID = "containerd://other-container"
		},
		"missing finish timestamp": func(p *corev1.Pod) {
			p.Status.ContainerStatuses[0].State.Terminated.FinishedAt = metav1.Time{}
		},
		"finish before start": func(p *corev1.Pod) {
			p.Status.ContainerStatuses[0].State.Terminated.FinishedAt = metav1.NewTime(time.Unix(999, 0))
		},
		"all exited before Pod became terminal": func(p *corev1.Pod) { p.Status.Phase = corev1.PodRunning },
		"node lost": func(p *corev1.Pod) {
			p.Status.Phase, p.Status.Reason = corev1.PodFailed, "NodeLost"
		},
		"missing container identity": func(p *corev1.Pod) { p.Status.ContainerStatuses[0].ContainerID = "" },
		"prior restart":              func(p *corev1.Pod) { p.Status.ContainerStatuses[0].RestartCount = 1 },
		"unexpected init status":     func(p *corev1.Pod) { p.Status.InitContainerStatuses = p.Status.ContainerStatuses },
		"no declared writers":        func(p *corev1.Pod) { p.Spec.Containers = nil; p.Status.ContainerStatuses = nil },
	} {
		t.Run(name, func(t *testing.T) {
			changed := helper.DeepCopy()
			change(changed)
			if workspaceAllContainersTerminated(changed) {
				t.Fatal("uncertain preparation considered joined")
			}
		})
	}
}

// TestWorkspaceQuiescenceRequiresClosedRoleAndSidecars checks independent proof of role join and
// every container's exit before releasing a Pod finalizer.
// TestWorkspaceQuiescenceRequiresClosedRoleAndSidecars проверяет отдельные подтверждения join
// исполнителя и выхода каждого контейнера перед снятием finalizer.
func TestWorkspaceQuiescenceRequiresClosedRoleAndSidecars(t *testing.T) {
	manager, client, input, pod := workspaceStoragePodFixture(t)
	ctx := t.Context()
	storage := input.WorkspaceStorage
	record, raw := workspaceExitFixture(t, input, pod)
	writer := record.Writer
	pod.Status.Phase = corev1.PodFailed
	for _, container := range pod.Spec.InitContainers {
		pod.Status.InitContainerStatuses = append(pod.Status.InitContainerStatuses, stoppedWorkspaceContainerFixture(container.Name))
	}
	for _, container := range pod.Spec.Containers {
		status := stoppedWorkspaceContainerFixture(container.Name)
		if container.Name == "role-runtime" {
			status.State.Terminated.Message = string(raw)
		}
		pod.Status.ContainerStatuses = append(pod.Status.ContainerStatuses, status)
	}
	deletion := metav1.NewTime(time.Unix(2100, 0))
	pod.DeletionTimestamp = &deletion
	if _, err := client.CoreV1().Pods(manager.config.RuntimeNamespace).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := manager.ObserveWorkspaceQuiescence(ctx, input, record); err != nil {
		t.Fatalf("complete init and main exit evidence was rejected: %v", err)
	}
	if err := manager.ensureTicket(ctx, ticketName(input.LeaseRef), pod.Name, "turn", input, strings.Repeat("a", 64), nil, nil); err != nil {
		t.Fatal(err)
	}
	manager.workspaceObservationContinue = "later-page"
	client.ClearActions()
	observations, again := manager.CompletedWorkspaceQuiescence(ctx, input)
	if !again || len(observations) != 1 || observations[0].Record != record || manager.workspaceObservationContinue != "later-page" {
		t.Fatal("targeted workspace observation missed exact completion")
	}
	for _, action := range client.Actions() {
		if action.GetVerb() != "get" {
			t.Fatal("targeted workspace observation must only read individual objects")
		}
	}
	stale := input
	stale.LeaseGeneration++
	if values, again := manager.CompletedWorkspaceQuiescence(ctx, stale); again || len(values) != 0 {
		t.Fatal("stale tracker obtained a newer completion")
	}
	ack := runtimecontract.WorkspaceWriterAcknowledgement{Schema: runtimecontract.WorkspaceWriterAcknowledgementSchema,
		Scope: storage.Scope, WorkspaceRef: storage.WorkspaceRef, Generation: storage.Generation, Writer: writer}
	for name, mutate := range map[string]func(*corev1.Pod){
		"synthetic sidecar exit": func(candidate *corev1.Pod) {
			candidate.Status.ContainerStatuses[1].State.Terminated = &corev1.ContainerStateTerminated{
				Reason: "ContainerStatusUnknown", ExitCode: 137,
			}
		},
		"real role exit without join": func(candidate *corev1.Pod) {
			ended := candidate.Status.ContainerStatuses[0].State.Terminated
			ended.Reason, ended.ExitCode, ended.Message = "Error", 137, ""
		},
		"executor diagnostic after acknowledged callback and exit zero": func(candidate *corev1.Pod) {
			ended := candidate.Status.ContainerStatuses[0].State.Terminated
			ended.Reason, ended.ExitCode = "Completed", 0
			ended.Message = `{"schema":"kodex.workspace-quiescence-failure.v1","stage":"EXECUTOR_JOIN"}`
		},
	} {
		t.Run(name, func(t *testing.T) {
			candidate := pod.DeepCopy()
			mutate(candidate)
			if _, err := client.CoreV1().Pods(manager.config.RuntimeNamespace).UpdateStatus(ctx, candidate, metav1.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
			if values, _ := manager.CompletedWorkspaceQuiescence(ctx, input); len(values) != 0 {
				t.Fatal("targeted observation trusted incomplete exit evidence")
			}
			if manager.ObserveWorkspaceQuiescence(ctx, input, record) == nil || manager.ReleaseWorkspacePod(ctx, WorkspaceQuiescenceObservation{Input: input, Record: record}, ack) == nil {
				t.Fatal("unconfirmed writer observation permitted Pod release")
			}
			retained, err := client.CoreV1().Pods(manager.config.RuntimeNamespace).Get(ctx, pod.Name, metav1.GetOptions{})
			if err != nil || len(retained.Finalizers) != len(pod.Finalizers) {
				t.Fatal("unconfirmed Pod lost finalizer custody")
			}
		})
	}
}

// TestWorkspaceStoppedBeforeMainProvenance proves that only exact init failure with every main
// container unstarted yields the controller marker and permits matching Pod release.
// TestWorkspaceStoppedBeforeMainProvenance проверяет выдачу метки контроллера и освобождение
// точного Pod только при сбое init до запуска всех основных контейнеров.
func TestWorkspaceStoppedBeforeMainProvenance(t *testing.T) {
	for _, spec := range []struct {
		name   string
		change func(*corev1.Pod, string)
		want   bool
	}{
		{name: "bound init failed", want: true},
		{name: "main start without a current ID", change: func(pod *corev1.Pod, _ string) {
			started := true
			pod.Status.ContainerStatuses[0].Started = &started
		}},
		{name: "main status absent", change: func(pod *corev1.Pod, _ string) {
			pod.Status.ContainerStatuses = pod.Status.ContainerStatuses[:1]
		}},
		{name: "main previously exited", change: func(pod *corev1.Pod, _ string) {
			pod.Status.ContainerStatuses[0].LastTerminationState = corev1.ContainerState{
				Terminated: &corev1.ContainerStateTerminated{ExitCode: 0},
			}
		}},
		{name: "forged runner termination record", change: func(pod *corev1.Pod, raw string) {
			for index := range pod.Spec.Containers {
				status := stoppedWorkspaceContainerFixture(pod.Spec.Containers[index].Name)
				if status.Name == "role-runtime" {
					status.State.Terminated.Message = raw
				}
				pod.Status.ContainerStatuses[index] = status
			}
		}},
		{name: "different pod UID", change: func(pod *corev1.Pod, _ string) {
			pod.UID = "00000000-0000-4000-8000-000000000057"
		}},
	} {
		t.Run(spec.name, func(t *testing.T) {
			manager, client, input, pod := workspaceStoragePodFixture(t)
			ctx := t.Context()
			storage := input.WorkspaceStorage
			writer := runtimecontract.WorkspaceWriterCommitment{
				RunRef: input.RunRef, NodeRef: input.NodeRef, TurnRef: input.TurnRef, RuntimeRevisionRef: input.RuntimeRevisionRef,
				RuntimeRevisionVersion: input.RuntimeRevisionVersion, RuntimeRevisionDigest: input.RuntimeRevisionDigest,
				ExecutionBindingDigest: input.ExecutionBindingDigest, InputDigest: input.InputDigest, LeaseRef: input.LeaseRef,
				LeaseGeneration: input.LeaseGeneration, Attempt: input.Attempt, PodUID: string(pod.UID), PVCUID: storage.VolumeReady.Preparation.PVCUID,
			}
			ack := runtimecontract.WorkspaceWriterAcknowledgement{Schema: runtimecontract.WorkspaceWriterAcknowledgementSchema,
				Scope: storage.Scope, WorkspaceRef: storage.WorkspaceRef, Generation: storage.Generation, Writer: writer}
			expected := runtimecontract.WorkspaceQuiescence{Schema: runtimecontract.WorkspaceQuiescenceSchema,
				Scope: ack.Scope, WorkspaceRef: ack.WorkspaceRef, Generation: ack.Generation, Joined: true, Writer: ack.Writer, StoppedBeforeMain: true}
			raw, err := runtimecontract.EncodeWorkspaceQuiescence(expected)
			if err != nil {
				t.Fatal(err)
			}
			deletion := metav1.NewTime(time.Unix(2100, 0))
			pod.DeletionTimestamp, pod.Status.Phase = &deletion, corev1.PodFailed
			for _, container := range pod.Spec.InitContainers {
				pod.Status.InitContainerStatuses = append(pod.Status.InitContainerStatuses, stoppedWorkspaceContainerFixture(container.Name))
			}
			pod.Status.InitContainerStatuses[1].State.Terminated.ExitCode = 1
			for _, container := range pod.Spec.Containers {
				pod.Status.ContainerStatuses = append(pod.Status.ContainerStatuses, corev1.ContainerStatus{
					Name: container.Name, State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "PodInitializing"}},
				})
			}
			if spec.change != nil {
				spec.change(pod, string(raw))
			}
			if _, err := client.CoreV1().Pods(manager.config.RuntimeNamespace).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			proof, ok := manager.QuiescenceBeforeMain(ctx, input, ack)
			attempt := WorkspaceQuiescenceObservation{Input: input, Record: expected}
			if !spec.want {
				if ok || manager.ObserveWorkspaceQuiescence(ctx, input, expected) == nil || manager.ReleaseWorkspacePod(ctx, attempt, ack) == nil {
					t.Fatal("uncertain or runner-supplied data authorized pre-main release")
				}
				return
			}
			if !ok || proof != expected || manager.ReleaseWorkspacePod(ctx, attempt, ack) != nil {
				t.Fatal("exact stopped-before-main proof did not permit writer release")
			}
		})
	}
}

// workspaceExitFixture binds a canonical stop record to the test Pod and its prepared volume.
// workspaceExitFixture связывает каноническую запись об остановке с тестовым Pod и подготовленным томом.
func workspaceExitFixture(t *testing.T, input runtimecontract.RunnerInput, pod *corev1.Pod) (runtimecontract.WorkspaceQuiescence, []byte) {
	t.Helper()
	storage := input.WorkspaceStorage
	writer := runtimecontract.WorkspaceWriterCommitment{
		RunRef: input.RunRef, NodeRef: input.NodeRef, TurnRef: input.TurnRef, RuntimeRevisionRef: input.RuntimeRevisionRef,
		RuntimeRevisionVersion: input.RuntimeRevisionVersion, RuntimeRevisionDigest: input.RuntimeRevisionDigest,
		ExecutionBindingDigest: input.ExecutionBindingDigest, InputDigest: input.InputDigest, LeaseRef: input.LeaseRef,
		LeaseGeneration: input.LeaseGeneration, Attempt: input.Attempt, PodUID: string(pod.UID), PVCUID: storage.VolumeReady.Preparation.PVCUID,
	}
	record := runtimecontract.WorkspaceQuiescence{Schema: runtimecontract.WorkspaceQuiescenceSchema, Scope: storage.Scope,
		WorkspaceRef: storage.WorkspaceRef, Generation: storage.Generation, Joined: true, Writer: writer}
	raw, err := runtimecontract.EncodeWorkspaceQuiescence(record)
	if err != nil {
		t.Fatal(err)
	}
	return record, raw
}

// TestWorkspaceJoinedRoleStop retains the writer fence when leadership changes after the role exits.
// A replacement controller may request termination of the exact Pod, never infer a complete release.
// TestWorkspaceJoinedRoleStop проверяет защиту писателя при смене лидера после выхода роли.
// Новый контроллер запрашивает остановку точного Pod и не считает это освобождением.
func TestWorkspaceJoinedRoleStop(t *testing.T) {
	manager, client, input, pod := workspaceStoragePodFixture(t)
	ctx := t.Context()
	pod.ResourceVersion = "19"
	pod.Status.Phase = corev1.PodRunning
	record, raw := workspaceExitFixture(t, input, pod)
	role := stoppedWorkspaceContainerFixture("role-runtime")
	role.State.Terminated.Message = string(raw)
	role.State.Terminated.Reason = "Error"
	role.State.Terminated.ExitCode = 1
	pod.Status.ContainerStatuses = []corev1.ContainerStatus{role, {Name: "provider-runtime", State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}
	for name, mutate := range map[string]func(*corev1.Pod){
		"unknown": func(p *corev1.Pod) { p.Status.ContainerStatuses[0].State.Terminated.Reason = "ContainerStatusUnknown" },
		"running": func(p *corev1.Pod) {
			p.Status.ContainerStatuses[0].State = corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}
		},
		"restarted":   func(p *corev1.Pod) { p.Status.ContainerStatuses[0].RestartCount++ },
		"replacement": func(p *corev1.Pod) { p.UID = "20000000-0000-4000-8000-000000000002" },
		"truncated":   func(p *corev1.Pod) { p.Status.ContainerStatuses[0].State.Terminated.Message = "{" },
		"restartable": func(p *corev1.Pod) { p.Spec.RestartPolicy = corev1.RestartPolicyAlways },
		"duplicate":   func(p *corev1.Pod) { p.Status.ContainerStatuses = append(p.Status.ContainerStatuses, role) },
		"node lost":   func(p *corev1.Pod) { p.Status.Reason = "NodeLost" },
		"terminating": func(p *corev1.Pod) { now := metav1.Now(); p.DeletionTimestamp = &now },
	} {
		t.Run(name, func(t *testing.T) {
			candidate := pod.DeepCopy()
			mutate(candidate)
			if _, ok := remainingWorkspaceContainers(input, candidate); ok {
				t.Fatal("ambiguous role exit accepted")
			}
		})
	}
	if err := manager.ensureTicket(ctx, ticketName(input.LeaseRef), pod.Name, "turn", input, strings.Repeat("a", 64), nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CoreV1().Pods(manager.config.RuntimeNamespace).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	values, err := manager.PendingWorkspaceQuiescence(ctx)
	if err != nil || len(values) != 1 || !values[0].StopRemaining || values[0].Record != record {
		t.Fatalf("missing sidecar stop after role exit: %v", err)
	}
	if manager.ObserveWorkspaceQuiescence(ctx, input, record) == nil {
		t.Fatal("running provider counted as stopped")
	}
	stale := values[0]
	stale.Record.Generation++
	if manager.StopRemainingWorkspaceContainers(ctx, stale) == nil {
		t.Fatal("stale observation permitted stop")
	}
	claims := client.CoreV1().PersistentVolumeClaims(manager.config.RuntimeNamespace)
	pvcName, err := runtimecontract.SessionPVCName(input.SessionRef)
	if err != nil {
		t.Fatal(err)
	}
	pvc, err := claims.Get(ctx, pvcName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	replacement := pvc.DeepCopy()
	replacement.UID = "30000000-0000-4000-8000-000000000002"
	if _, err := claims.Update(ctx, replacement, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if manager.StopRemainingWorkspaceContainers(ctx, values[0]) == nil {
		t.Fatal("replaced volume permitted stop")
	}
	if _, err := claims.Update(ctx, pvc, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := manager.StopRemainingWorkspaceContainers(ctx, values[0]); err != nil {
		t.Fatal(err)
	}
	actions := client.Actions()
	deleted, ok := actions[len(actions)-1].(k8stesting.DeleteAction)
	if !ok || deleted.GetResource().Resource != "pods" || deleted.GetName() != pod.Name {
		t.Fatal("expected a Pod stop only")
	}
	opts := deleted.GetDeleteOptions()
	if opts.GracePeriodSeconds != nil || opts.Preconditions == nil || opts.Preconditions.UID == nil || *opts.Preconditions.UID != pod.UID || opts.Preconditions.ResourceVersion == nil || *opts.Preconditions.ResourceVersion != pod.ResourceVersion {
		t.Fatal("missing graceful stop preconditions")
	}
}
