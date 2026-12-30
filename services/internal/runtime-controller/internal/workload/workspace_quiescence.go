package workload

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// workspaceObservationPageSize leaves room in the poll deadline for both the Kubernetes
// reads and the owner acknowledgement and release after each observation page.
// workspaceObservationPageSize оставляет время и на чтение из Kubernetes, и на квитанцию
// владельца и освобождение Pod после каждой страницы наблюдений.
const workspaceObservationPageSize int64 = 4

// WorkspaceQuiescenceObservation carries authenticated frozen input and a current owned terminal witness.
// No field is a new execution grant; consumers commit the past fact before releasing retained resources.
// WorkspaceQuiescenceObservation содержит authenticated frozen input и current owned terminal witness.
// Поля не являются новым execution grant; past fact фиксируется до освобождения retained resources.
type WorkspaceQuiescenceObservation struct {
	Input       runtimecontract.RunnerInput
	Record      runtimecontract.WorkspaceQuiescence
	BlockReason string
	UnboundStop *runtimecontract.WorkspaceUnboundStop
	// StopRemaining requests a graceful stop only. The record is not proof of complete Pod termination.
	// StopRemaining разрешает только запрос штатной остановки. Запись не подтверждает завершение всего Pod.
	StopRemaining bool
}

// WorkspacePodAbsent reports only authoritative API NotFound for the frozen lease-derived Pod name.
// This is not a quiescence proof: the owner must already retain the exact positive writer record.
// WorkspacePodAbsent сообщает только authoritative API NotFound для frozen lease-derived Pod name.
// Это не quiescence proof: owner уже должен хранить exact positive writer record.
func (manager *Manager) WorkspacePodAbsent(ctx context.Context, input runtimecontract.RunnerInput) (bool, error) {
	if input.WorkspaceStorage == nil || input.WorkspaceStorage.ValidateForInput(input) != nil {
		return false, errors.New("runtime workspace absence input is invalid")
	}
	_, err := manager.client.CoreV1().Pods(manager.config.RuntimeNamespace).Get(ctx, runtimecontract.RuntimeTurnPodName(input.LeaseRef), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, errors.New("runtime workspace absence readback is unavailable")
	}
	return false, nil
}

// stopWorkspacePod requests only a graceful exact-UID stop while retaining the finalizer and callbacks.
// A missing object is unknown, never evidence of stopped writers or permission to erase dependencies.
// stopWorkspacePod запрашивает только graceful exact-UID stop, сохраняя finalizer и callbacks.
// Missing object означает unknown, а не stopped writer или разрешение удалить dependencies.
func (manager *Manager) stopWorkspacePod(ctx context.Context, input runtimecontract.RunnerInput) error {
	pod, err := manager.client.CoreV1().Pods(manager.config.RuntimeNamespace).Get(ctx, runtimecontract.RuntimeTurnPodName(input.LeaseRef), metav1.GetOptions{})
	if err != nil || !manager.workspaceStoragePodMatches(input, pod) || !slices.Contains(pod.Finalizers, workspaceWriterFinalizer) {
		return errors.New("runtime workspace stopped writer is unconfirmed")
	}
	if pod.DeletionTimestamp != nil {
		return nil
	}
	uid := pod.UID
	if err := manager.client.CoreV1().Pods(manager.config.RuntimeNamespace).Delete(ctx, pod.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}}); err != nil {
		return errors.New("request runtime workspace writer stop")
	}
	return nil
}

// PendingWorkspaceQuiescence scans retained owned Pods without removing incomplete or ambiguous evidence.
// It survives controller replacement through immutable ticket/input pins; absence remains unconfirmed.
// PendingWorkspaceQuiescence читает retained owned Pods, не удаляя incomplete или ambiguous evidence.
// Controller replacement использует immutable ticket/input pins; отсутствие остаётся unconfirmed.
func (manager *Manager) PendingWorkspaceQuiescence(ctx context.Context) ([]WorkspaceQuiescenceObservation, error) {
	manager.workspaceObservationMu.Lock()
	previous := manager.workspaceObservationContinue
	tickets, err := manager.client.CoreV1().Secrets(manager.config.RuntimeNamespace).List(ctx, metav1.ListOptions{
		LabelSelector: managedLabel + "=true," + modeLabel + "=turn," + workspaceStorageProfileAnnotation + "=" + runtimecontract.WorkspaceStorageProfile,
		Limit:         workspaceObservationPageSize, Continue: previous})
	if err != nil {
		if apierrors.IsResourceExpired(err) {
			manager.workspaceObservationContinue = ""
		}
		manager.workspaceObservationMu.Unlock()
		return nil, errors.New("read retained runtime workspace tickets")
	}
	if len(tickets.Items) > int(workspaceObservationPageSize) || len(tickets.Continue) > 8192 || tickets.Continue != "" && tickets.Continue == previous {
		manager.workspaceObservationContinue = ""
		manager.workspaceObservationMu.Unlock()
		return nil, errors.New("runtime workspace ticket pagination is invalid")
	}
	manager.workspaceObservationContinue = tickets.Continue
	manager.workspaceObservationMu.Unlock()
	return manager.inspectWorkspaceTickets(ctx, tickets.Items), nil
}

// CompletedWorkspaceQuiescence checks only the tracked ticket, without advancing the recovery cursor.
// A missing ticket ends the optimization. A missing Pod still requires a committed owner receipt.
// CompletedWorkspaceQuiescence проверяет только билет завершившегося хода, сохраняя курсор общего обхода.
// Без билета ускоренный опрос прекращается. Отсутствие Pod по-прежнему требует квитанции владельца.
func (manager *Manager) CompletedWorkspaceQuiescence(ctx context.Context, tracked runtimecontract.RunnerInput) ([]WorkspaceQuiescenceObservation, bool) {
	ticket, err := manager.client.CoreV1().Secrets(manager.config.RuntimeNamespace).Get(ctx, ticketName(tracked.LeaseRef), metav1.GetOptions{})
	if err != nil {
		return nil, false
	}
	values := manager.inspectWorkspaceTickets(ctx, []corev1.Secret{*ticket})
	if len(values) == 0 {
		return nil, true
	}
	value := values[0]
	input := value.Input
	if input.LeaseRef != tracked.LeaseRef || input.LeaseGeneration != tracked.LeaseGeneration || input.LeaseFence != tracked.LeaseFence || input.InputDigest != tracked.InputDigest || input.ExecutionBindingDigest != tracked.ExecutionBindingDigest || input.RuntimeRevisionDigest != tracked.RuntimeRevisionDigest || tracked.WorkspaceStorage == nil || !reflect.DeepEqual(input.WorkspaceStorage, tracked.WorkspaceStorage) {
		return nil, false
	}
	if value.StopRemaining || value.UnboundStop != nil || value.BlockReason != "" && value.BlockReason != "POD_MISSING" {
		return nil, true
	}
	return values, true
}

// inspectWorkspaceTickets uses the same immutable ownership and terminal evidence checks for both lookup paths.
// inspectWorkspaceTickets одинаково проверяет неизменяемые данные владельца и доказательства остановки при обоих способах поиска.
func (manager *Manager) inspectWorkspaceTickets(ctx context.Context, tickets []corev1.Secret) []WorkspaceQuiescenceObservation {
	var result []WorkspaceQuiescenceObservation
	for index := range tickets {
		ticket := &tickets[index]
		if ticket.Annotations[workspaceStorageProfileAnnotation] != runtimecontract.WorkspaceStorageProfile || ticket.Immutable == nil || !*ticket.Immutable {
			continue
		}
		input, err := runtimecontract.DecodeRunnerInput(ticket.Data[inputKey])
		if err != nil || input.WorkspaceStorage == nil || ticket.Name != ticketName(input.LeaseRef) || !managedMetadataMatches(ticket.ObjectMeta, metav1.ObjectMeta{Annotations: runtimeProjectionAnnotations(input, runtimecontract.RuntimeTurnPodName(input.LeaseRef))}) {
			continue
		}
		value := WorkspaceQuiescenceObservation{Input: input}
		pod, err := manager.client.CoreV1().Pods(manager.config.RuntimeNamespace).Get(ctx, runtimecontract.RuntimeTurnPodName(input.LeaseRef), metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			value.BlockReason = "POD_MISSING"
			result = append(result, value)
			continue
		}
		if err != nil {
			value.BlockReason = "POD_UNREACHABLE"
			result = append(result, value)
			continue
		}
		if !manager.workspaceStoragePodMatches(input, pod) || !slices.Contains(pod.Finalizers, workspaceWriterFinalizer) {
			value.BlockReason = "OWNERSHIP_CHANGED"
			result = append(result, value)
			continue
		}
		if workspacePodStatusUnreachable(pod) {
			value.BlockReason = "POD_UNREACHABLE"
			result = append(result, value)
			continue
		}
		if workspaceUnboundEvidence(pod) != "" {
			if stopped, stopErr := manager.ObserveWorkspaceUnboundStop(ctx, input); stopErr == nil {
				value.UnboundStop = &stopped
				value.BlockReason = "WRITER_JOIN_UNCONFIRMED"
				result = append(result, value)
				continue
			}
		}
		if !workspaceAllContainersTerminated(pod) && !workspaceStoppedBeforeMain(pod) {
			if record, ok := remainingWorkspaceContainers(input, pod); ok {
				value.Record, value.StopRemaining = record, true
				result = append(result, value)
				continue
			}
			if pod.DeletionTimestamp != nil && (pod.Status.Phase == corev1.PodFailed || pod.Status.Phase == corev1.PodSucceeded) {
				value.BlockReason = "WRITER_JOIN_UNCONFIRMED"
				result = append(result, value)
			}
			continue
		}
		found := false
		for _, status := range pod.Status.ContainerStatuses {
			if status.Name == "role-runtime" && status.State.Terminated != nil {
				value.Record, err = runtimecontract.DecodeWorkspaceQuiescence([]byte(status.State.Terminated.Message))
				found = err == nil && !value.Record.StoppedBeforeMain
			}
		}
		if !found {
			value.BlockReason = "WRITER_JOIN_UNCONFIRMED"
			result = append(result, value)
			continue
		}
		pvcName, _ := runtimecontract.SessionPVCName(input.SessionRef)
		pvc, err := manager.client.CoreV1().PersistentVolumeClaims(manager.config.RuntimeNamespace).Get(ctx, pvcName, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			value.BlockReason = "PVC_MISSING"
		} else if err != nil {
			value.BlockReason = "POD_UNREACHABLE"
		} else if string(pvc.UID) != value.Record.Writer.PVCUID {
			value.BlockReason = "PVC_REPLACED"
		} else if manager.ObserveWorkspaceQuiescence(ctx, input, value.Record) != nil {
			value.BlockReason = "OWNERSHIP_CHANGED"
		}
		result = append(result, value)
	}
	return result
}

// ObserveWorkspaceQuiescence verifies the positive record against all current owned terminal containers and PVC.
// Terminal phase, deletion timestamp, lease expiry or caller record alone never establishes this fact.
// ObserveWorkspaceQuiescence сверяет positive record со всеми current owned terminal containers и PVC.
// Terminal phase, deletion timestamp, lease expiry и caller record отдельно не доказывают этот факт.
func (manager *Manager) ObserveWorkspaceQuiescence(ctx context.Context, input runtimecontract.RunnerInput, record runtimecontract.WorkspaceQuiescence) error {
	denied := errors.New("runtime workspace quiescence is unconfirmed")
	if input.WorkspaceStorage == nil || input.WorkspaceStorage.ValidateForInput(input) != nil || record.Validate() != nil {
		return denied
	}
	pod, err := manager.client.CoreV1().Pods(manager.config.RuntimeNamespace).Get(ctx, runtimecontract.RuntimeTurnPodName(input.LeaseRef), metav1.GetOptions{})
	if err != nil || !manager.workspaceStoragePodMatches(input, pod) || (!workspaceAllContainersTerminated(pod) && !workspaceStoppedBeforeMain(pod)) || !slices.Contains(pod.Finalizers, workspaceWriterFinalizer) {
		return denied
	}
	if record.StoppedBeforeMain && !workspaceStoppedBeforeMain(pod) {
		return denied
	}
	raw, err := runtimecontract.EncodeWorkspaceQuiescence(record)
	if err != nil {
		return denied
	}
	found := false
	for _, status := range pod.Status.ContainerStatuses {
		if status.Name == "role-runtime" && status.State.Terminated != nil && status.State.Terminated.Message == string(raw) {
			found = true
		}
	}
	if !found && !workspaceStoppedBeforeMain(pod) {
		return denied
	}
	return manager.verifyWorkspaceVolume(ctx, input, pod, record)
}

// verifyWorkspaceVolume binds the same live PVC metadata and writer identity to both stop and release.
// verifyWorkspaceVolume связывает остановку и освобождение с теми же текущими данными PVC и идентификаторами писателя.
func (manager *Manager) verifyWorkspaceVolume(ctx context.Context, input runtimecontract.RunnerInput, pod *corev1.Pod, record runtimecontract.WorkspaceQuiescence) error {
	denied := errors.New("runtime workspace volume is unconfirmed")
	pvcName, err := runtimecontract.SessionPVCName(input.SessionRef)
	if err != nil {
		return denied
	}
	pvc, err := manager.client.CoreV1().PersistentVolumeClaims(manager.config.RuntimeNamespace).Get(ctx, pvcName, metav1.GetOptions{})
	labels, annotations, metadataErr := runtimecontract.SessionVolumeMetadata(input.OrganizationRef, input.ProjectRef, input.SessionRef)
	desired := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: pvcName, Namespace: manager.config.RuntimeNamespace, Labels: labels, Annotations: annotations},
		Spec: corev1.PersistentVolumeClaimSpec{AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: manager.pvcRequest}}}}
	if err != nil || metadataErr != nil || !sessionPVCMatches(pvc, desired, manager.config.StorageClass) || !record.Matches(input, *input.WorkspaceStorage, string(pod.UID), string(pvc.UID)) {
		return denied
	}
	return nil
}

// ReleaseWorkspacePod requires an exact authoritative owner ACK and rechecks positive physical quiescence.
// Only the owned finalizer changes under UID/resourceVersion CAS; no PVC or saved data is deleted here.
// ReleaseWorkspacePod требует exact authoritative owner ACK и повторно проверяет positive physical quiescence.
// По UID/resourceVersion CAS меняется только owned finalizer; PVC и saved data здесь не удаляются.
func (manager *Manager) ReleaseWorkspacePod(ctx context.Context, value WorkspaceQuiescenceObservation, ack runtimecontract.WorkspaceWriterAcknowledgement) error {
	if !ack.Matches(value.Input) || ack.Writer != value.Record.Writer || manager.ObserveWorkspaceQuiescence(ctx, value.Input, value.Record) != nil {
		return errors.New("runtime workspace owner acknowledgement does not match stopped writer")
	}
	pod, err := manager.client.CoreV1().Pods(manager.config.RuntimeNamespace).Get(ctx, runtimecontract.RuntimeTurnPodName(value.Input.LeaseRef), metav1.GetOptions{})
	if err != nil || string(pod.UID) != ack.Writer.PodUID || !manager.workspaceStoragePodMatches(value.Input, pod) || (!workspaceAllContainersTerminated(pod) && !workspaceStoppedBeforeMain(pod)) || pod.DeletionTimestamp == nil ||
		value.Record.StoppedBeforeMain && !workspaceStoppedBeforeMain(pod) {
		return errors.New("runtime workspace finalizer ownership is unconfirmed")
	}
	return manager.releaseWriterFinalizer(ctx, pod)
}

// releaseWriterFinalizer commits only the observed finalizer list under UID and version checks after owner acknowledgement.
// releaseWriterFinalizer после квитанции владельца меняет только список finalizer со сверкой UID и версии.
func (manager *Manager) releaseWriterFinalizer(ctx context.Context, pod *corev1.Pod) error {
	finalizers := slices.DeleteFunc(slices.Clone(pod.Finalizers), func(name string) bool { return name == workspaceWriterFinalizer })
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{"uid": pod.UID, "resourceVersion": pod.ResourceVersion, "finalizers": finalizers}})
	if err != nil {
		return errors.New("encode runtime workspace finalizer acknowledgement")
	}
	if _, err := manager.client.CoreV1().Pods(manager.config.RuntimeNamespace).Patch(ctx, pod.Name, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
		return errors.New("commit runtime workspace finalizer acknowledgement")
	}
	return nil
}

// workspaceStoppedBeforeMain proves a deleting owned Pod stopped its initialized containers before any main start.
// This requires explicit failed init termination and waiting main statuses with no IDs, restarts or prior start.
// workspaceStoppedBeforeMain доказывает остановку deleting owned Pod до первого main start.
// Обязательны explicit failed init termination и waiting main statuses без IDs, restarts и prior start.
func workspaceStoppedBeforeMain(pod *corev1.Pod) bool {
	return pod != nil && pod.DeletionTimestamp != nil && workspaceFailedBeforeMain(pod)
}

// workspaceFailedBeforeMain proves a terminal init failure with no role process that could submit a callback.
// This observation alone never authorizes release of storage or deletion of a Pod.
// workspaceFailedBeforeMain подтверждает ошибку инициализации до старта исполнителя и возможности обратного вызова.
// Наблюдение само по себе не разрешает освобождать хранилище или удалять Pod.
func workspaceFailedBeforeMain(pod *corev1.Pod) bool {
	if workspacePodStatusUnreachable(pod) || pod.Status.Phase != corev1.PodFailed || len(pod.Spec.InitContainers) != 2 || (len(pod.Spec.Containers) != 3 && (len(pod.Spec.Containers) != 4 || pod.Spec.Containers[3].Name != workspaceExecutorName)) ||
		len(pod.Status.InitContainerStatuses) != 2 || len(pod.Status.ContainerStatuses) != len(pod.Spec.Containers) {
		return false
	}
	failed := false
	for index, container := range pod.Spec.InitContainers {
		count := 0
		for _, status := range pod.Status.InitContainerStatuses {
			if status.Name != container.Name {
				continue
			}
			count++
			if status.RestartCount != 0 || status.LastTerminationState.Terminated != nil {
				return false
			}
			if failed {
				if status.State.Waiting == nil || status.State.Running != nil || status.State.Terminated != nil || status.LastTerminationState != (corev1.ContainerState{}) || status.ContainerID != "" || status.Started != nil && *status.Started {
					return false
				}
			} else {
				if !workspaceContainerExited(status) {
					return false
				}
				if status.State.Terminated.ExitCode != 0 {
					failed = true
				}
				if index == 1 && !failed {
					return false
				}
			}
		}
		if count != 1 {
			return false
		}
	}
	if !failed {
		return false
	}
	for _, container := range pod.Spec.Containers {
		count := 0
		for _, status := range pod.Status.ContainerStatuses {
			if status.Name == container.Name {
				count++
				if status.State.Waiting == nil || status.State.Running != nil || status.State.Terminated != nil || status.LastTerminationState != (corev1.ContainerState{}) || status.ContainerID != "" || status.RestartCount != 0 || status.Started != nil && *status.Started {
					return false
				}
			}
		}
		if count != 1 {
			return false
		}
	}
	return true
}

// QuiescenceBeforeMain derives a past fact only after authoritative ACK and current owned init-only stop proof.
// It cannot synthesize a model result, capture receipt or new writer admission.
// QuiescenceBeforeMain выводит past fact только после authoritative ACK и current owned init-only stop proof.
// Model result, capture receipt или новый writer admission не создаются.
func (manager *Manager) QuiescenceBeforeMain(ctx context.Context, input runtimecontract.RunnerInput, ack runtimecontract.WorkspaceWriterAcknowledgement) (runtimecontract.WorkspaceQuiescence, bool) {
	if !ack.Matches(input) {
		return runtimecontract.WorkspaceQuiescence{}, false
	}
	pod, err := manager.client.CoreV1().Pods(manager.config.RuntimeNamespace).Get(ctx, runtimecontract.RuntimeTurnPodName(input.LeaseRef), metav1.GetOptions{})
	if err != nil || !workspaceStoppedBeforeMain(pod) || !manager.workspaceStoragePodMatches(input, pod) || string(pod.UID) != ack.Writer.PodUID {
		return runtimecontract.WorkspaceQuiescence{}, false
	}
	record := runtimecontract.WorkspaceQuiescence{Schema: runtimecontract.WorkspaceQuiescenceSchema, Scope: ack.Scope, WorkspaceRef: ack.WorkspaceRef, Generation: ack.Generation, Joined: true, Writer: ack.Writer, StoppedBeforeMain: true}
	return record, manager.ObserveWorkspaceQuiescence(ctx, input, record) == nil
}

// CleanupWorkspaceDependencies requires a matching committed past fact and an absent or released stopped Pod.
// Unknown deletion/readback never permits cleanup; PVC and saved work are always retained here.
// CleanupWorkspaceDependencies требует matching committed past fact и absent либо released stopped Pod.
// Unknown deletion/readback запрещает cleanup; PVC и saved work здесь всегда сохраняются.
func (manager *Manager) CleanupWorkspaceDependencies(ctx context.Context, value WorkspaceQuiescenceObservation, ack runtimecontract.WorkspaceWriterAcknowledgement) error {
	if !ack.Matches(value.Input) || ack.Writer != value.Record.Writer || !value.Record.Matches(value.Input, *value.Input.WorkspaceStorage, ack.Writer.PodUID, ack.Writer.PVCUID) {
		return errors.New("runtime workspace cleanup proof is invalid")
	}
	pod, err := manager.client.CoreV1().Pods(manager.config.RuntimeNamespace).Get(ctx, runtimecontract.RuntimeTurnPodName(value.Input.LeaseRef), metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return errors.New("runtime workspace cleanup readback is unavailable")
	}
	if err == nil && (string(pod.UID) != ack.Writer.PodUID || slices.Contains(pod.Finalizers, workspaceWriterFinalizer) || !manager.workspaceStoragePodMatches(value.Input, pod) || !workspaceAllContainersTerminated(pod) && !workspaceStoppedBeforeMain(pod)) {
		return errors.New("runtime workspace cleanup is not released")
	}
	return manager.cleanupReleasedWorkspaceDependencies(ctx, value.Input)
}

// cleanupReleasedWorkspaceDependencies removes exact old-attempt access objects after separate
// bound or unbound physical-proof guards; it never touches PVCs or stored content.
// cleanupReleasedWorkspaceDependencies удаляет exact old-attempt access objects после отдельных
// bound либо unbound physical-proof guards; PVC и stored content не затрагивает.
func (manager *Manager) cleanupReleasedWorkspaceDependencies(ctx context.Context, input runtimecontract.RunnerInput) error {
	if err := manager.cleanupWorkspacePolicies(ctx, input); err != nil {
		return err
	}
	projection, err := manager.client.CoreV1().ConfigMaps(manager.config.RuntimeNamespace).Get(ctx, runtimeProjectionName(input), metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return errors.New("read acknowledged runtime workspace projection")
	}
	if err == nil {
		if !managedMetadataMatches(projection.ObjectMeta, metav1.ObjectMeta{Annotations: runtimeProjectionAnnotations(input, runtimecontract.RuntimeTurnPodName(input.LeaseRef))}) {
			return errors.New("runtime workspace projection ownership changed")
		}
		uid := projection.UID
		if uid == "" {
			return errors.New("runtime workspace projection identity is unavailable")
		}
		if err := manager.client.CoreV1().ConfigMaps(manager.config.RuntimeNamespace).Delete(ctx, projection.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}}); err != nil && !apierrors.IsNotFound(err) {
			return errors.New("delete acknowledged runtime workspace projection")
		}
	}
	ticket, err := manager.client.CoreV1().Secrets(manager.config.RuntimeNamespace).Get(ctx, ticketName(input.LeaseRef), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil || !runtimeTicketMatches(ticket, runtimecontract.RuntimeTurnPodName(input.LeaseRef), "turn", input, "", nil, nil) || ticket.UID == "" {
		return errors.New("runtime workspace ticket ownership changed")
	}
	uid := ticket.UID
	if err := manager.client.CoreV1().Secrets(manager.config.RuntimeNamespace).Delete(ctx, ticket.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}}); err != nil && !apierrors.IsNotFound(err) {
		return errors.New("delete acknowledged runtime workspace ticket")
	}
	return nil
}

// cleanupWorkspacePolicies deletes only exact previously owned policy objects using observed UID preconditions.
// Controller replacement compares the frozen creator identity, not the new controller's process UID.
// cleanupWorkspacePolicies удаляет лишь exact owned policy objects по observed UID preconditions.
// Controller replacement сравнивает frozen creator identity, не новый process UID контроллера.
func (manager *Manager) cleanupWorkspacePolicies(ctx context.Context, input runtimecontract.RunnerInput) error {
	expected := manager.executionMetadata(input)
	expected.Annotations[controllerAnnotation] = input.WorkloadInstance
	for _, entry := range []struct {
		read   func() (metav1.Object, error)
		remove func(types.UID) error
	}{
		{read: func() (metav1.Object, error) {
			return manager.client.CoreV1().ServiceAccounts(manager.config.RuntimeNamespace).Get(ctx, runtimecontract.RuntimeServiceAccountName(input.LeaseRef), metav1.GetOptions{})
		},
			remove: func(uid types.UID) error {
				return manager.client.CoreV1().ServiceAccounts(manager.config.RuntimeNamespace).Delete(ctx, runtimecontract.RuntimeServiceAccountName(input.LeaseRef), metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}})
			}},
		{read: func() (metav1.Object, error) {
			return manager.client.NetworkingV1().NetworkPolicies(manager.config.RuntimeNamespace).Get(ctx, runtimecontract.RuntimeNetworkPolicyName(input.LeaseRef), metav1.GetOptions{})
		},
			remove: func(uid types.UID) error {
				return manager.client.NetworkingV1().NetworkPolicies(manager.config.RuntimeNamespace).Delete(ctx, runtimecontract.RuntimeNetworkPolicyName(input.LeaseRef), metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}})
			}},
		{read: func() (metav1.Object, error) {
			return manager.client.RbacV1().Roles(manager.config.RuntimeNamespace).Get(ctx, runtimecontract.RuntimeRoleName(input.LeaseRef), metav1.GetOptions{})
		},
			remove: func(uid types.UID) error {
				return manager.client.RbacV1().Roles(manager.config.RuntimeNamespace).Delete(ctx, runtimecontract.RuntimeRoleName(input.LeaseRef), metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}})
			}},
		{read: func() (metav1.Object, error) {
			return manager.client.RbacV1().RoleBindings(manager.config.RuntimeNamespace).Get(ctx, runtimecontract.RuntimeRoleBindingName(input.LeaseRef), metav1.GetOptions{})
		},
			remove: func(uid types.UID) error {
				return manager.client.RbacV1().RoleBindings(manager.config.RuntimeNamespace).Delete(ctx, runtimecontract.RuntimeRoleBindingName(input.LeaseRef), metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}})
			}},
	} {
		object, err := entry.read()
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil || object == nil || object.GetUID() == "" || !managedMetadataMatches(metav1.ObjectMeta{Labels: object.GetLabels(), Annotations: object.GetAnnotations()}, expected) {
			return errors.New("runtime workspace policy ownership changed")
		}
		if err := entry.remove(object.GetUID()); err != nil && !apierrors.IsNotFound(err) {
			return errors.New("delete acknowledged runtime workspace policy")
		}
	}
	return nil
}

// remainingWorkspaceContainers distinguishes an exited role with a signed-off workspace from a live role.
// It does not certify the other containers or permit a second writer.
// remainingWorkspaceContainers отличает завершившую работу с каталогом роль от работающей.
// Статус других контейнеров не подтверждается и новый писатель не допускается.
func remainingWorkspaceContainers(input runtimecontract.RunnerInput, pod *corev1.Pod) (runtimecontract.WorkspaceQuiescence, bool) {
	var empty runtimecontract.WorkspaceQuiescence
	if input.WorkspaceStorage == nil || input.WorkspaceStorage.VolumeReady == nil || workspacePodStatusUnreachable(pod) || pod.Status.Phase != corev1.PodRunning ||
		pod.DeletionTimestamp != nil || pod.Spec.RestartPolicy != corev1.RestartPolicyNever ||
		pod.ResourceVersion == "" || !slices.Contains(pod.Finalizers, workspaceWriterFinalizer) {
		return empty, false
	}
	for _, container := range pod.Spec.Containers {
		if container.Name == "role-runtime" && (container.RestartPolicy != nil || len(container.RestartPolicyRules) > 0) {
			return empty, false
		}
	}
	var record runtimecontract.WorkspaceQuiescence
	found := false
	for _, status := range pod.Status.ContainerStatuses {
		if status.Name != "role-runtime" {
			continue
		}
		if found || !workspaceContainerExited(status) {
			return empty, false
		}
		decoded, err := runtimecontract.DecodeWorkspaceQuiescence([]byte(status.State.Terminated.Message))
		if err != nil || decoded.StoppedBeforeMain || !decoded.Matches(input, *input.WorkspaceStorage, string(pod.UID), input.WorkspaceStorage.VolumeReady.Preparation.PVCUID) {
			return empty, false
		}
		record, found = decoded, true
	}
	return record, found
}

// StopRemainingWorkspaceContainers rechecks the Pod after leader replacement and requests normal termination
// under UID and version preconditions. It never removes the finalizer, ticket, volume or writer lease.
// StopRemainingWorkspaceContainers повторно сверяет Pod после смены лидера и запрашивает штатную остановку
// с проверкой UID и версии. Метод сохраняет finalizer, билет, том и аренду писателя.
func (manager *Manager) StopRemainingWorkspaceContainers(ctx context.Context, value WorkspaceQuiescenceObservation) error {
	input := value.Input
	denied := errors.New("workspace sidecar stop is unconfirmed")
	if !value.StopRemaining || value.UnboundStop != nil || value.BlockReason != "" || input.WorkspaceStorage == nil || input.WorkspaceStorage.ValidateForInput(input) != nil {
		return denied
	}
	pods := manager.client.CoreV1().Pods(manager.config.RuntimeNamespace)
	pod, err := pods.Get(ctx, runtimecontract.RuntimeTurnPodName(input.LeaseRef), metav1.GetOptions{})
	if err != nil || !manager.workspaceStoragePodMatches(input, pod) {
		return denied
	}
	record, ok := remainingWorkspaceContainers(input, pod)
	if !ok || record != value.Record || manager.verifyWorkspaceVolume(ctx, input, pod, record) != nil {
		return denied
	}
	return pods.Delete(ctx, pod.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &pod.UID, ResourceVersion: &pod.ResourceVersion}})
}
