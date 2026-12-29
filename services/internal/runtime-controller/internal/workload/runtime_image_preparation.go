package workload

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	resourcehelper "k8s.io/component-helpers/resource"
)

const (
	// runtimeImagePreparationMode selects isolated preparation without runtime credentials or user files.
	// runtimeImagePreparationMode выбирает изолированную подготовку без учётных данных выполнения и пользовательских файлов.
	runtimeImagePreparationMode = "image-preparation"
	// runtimeImagePreparationDeadlineSeconds bounds the lifetime of a scheduled preparation Pod.
	// runtimeImagePreparationDeadlineSeconds ограничивает время жизни назначенного Pod подготовки.
	runtimeImagePreparationDeadlineSeconds int64 = 180
	// runtimeImagePreparationDeadline records the owner deadline for bounded cleanup after controller replacement.
	// runtimeImagePreparationDeadline хранит срок владельца для ограниченной очистки после замены контроллера.
	runtimeImagePreparationDeadline = "runtime.kodex.dev/image-preparation-until"
	// runtimeImagePreparationDigestAnnotation commits matchable Pod identity without storing a reporting fence.
	// runtimeImagePreparationDigestAnnotation закрепляет идентичность Pod без хранения барьера отчёта.
	runtimeImagePreparationDigestAnnotation = "runtime.kodex.dev/image-preparation-input-digest"
	// runtimeImagePreparationFinishedEvidenceAge avoids reusing Kubernetes status from an old completed Pod after image garbage collection.
	// runtimeImagePreparationFinishedEvidenceAge ограничивает повторное использование статуса старого завершённого Pod после сборки образов.
	runtimeImagePreparationFinishedEvidenceAge = 45 * time.Second
	// runtimeImagePreparationReportEvidenceAge leaves the full receipt lifetime for the owner claim and the controller's live readback.
	// runtimeImagePreparationReportEvidenceAge оставляет весь срок квитанции на захват владельца и живую сверку контроллера.
	runtimeImagePreparationReportEvidenceAge = runtimeImagePreparationFinishedEvidenceAge - runtimecontract.RuntimeImagePreparationMaximumAge
)

// runtimeImagePreparationPodNamePattern confines background cleanup to this dedicated workload namespace.
// runtimeImagePreparationPodNamePattern ограничивает фоновую очистку отдельным пространством имён этих Pod.
var runtimeImagePreparationPodNamePattern = regexp.MustCompile("^runtime-image-preparation-[a-f0-9]{16}-[1-3]$")

// runtimeImagePreparationPod renders the dedicated credential-free probe using only the two admitted, pinned images.
// A requiredNode restriction is applied through the scheduler after trusted volume locality resolution.
// runtimeImagePreparationPod формирует отдельный Pod без учётных данных только из двух допущенных закреплённых образов.
// Ограничение requiredNode передаётся планировщику после доверенного разрешения размещения тома.
func (manager *Manager) runtimeImagePreparationPod(work runtimecontract.RuntimeImagePreparationWork, requiredNode string) (*corev1.Pod, error) {
	if work.Validate() != nil ||
		manager.validateImage(runtimecontract.RunnerInput{
			ImageReference: work.RoleImage.Reference, ImageManifestDigest: work.RoleImage.Digest,
			RoleRuntimeContractRevision: work.RoleRuntimeContractRevision, RoleRuntimeContractSHA256: work.RoleRuntimeContractSHA256,
		}) != nil ||
		work.RelayImage.Reference != manager.config.DefaultRoleImageReference ||
		(requiredNode != "" && !validDNSSubdomain(requiredNode)) {
		return nil, errors.New("runtime image preparation is outside admitted image policy")
	}
	deadline := runtimeImagePreparationDeadlineSeconds
	if work.ImagePreparationSeconds != 0 {
		deadline = work.ImagePreparationSeconds
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: manager.config.RuntimeNamespace,
			Name:      "runtime-image-preparation-" + shortHash(work.TaskRef) + "-" + strconv.FormatInt(int64(work.TaskAttempt), 10),
			Labels: map[string]string{
				managedLabel: "true", modeLabel: runtimeImagePreparationMode,
				"app.kubernetes.io/part-of": "kodex", "app.kubernetes.io/component": runtimeImagePreparationMode,
			},
			Annotations: map[string]string{
				runtimeImagePreparationDigestAnnotation: work.InputDigest,
				runtimeImagePreparationDeadline:         strconv.FormatInt(work.DeadlineUnix, 10),
			},
		},
		Spec: corev1.PodSpec{
			ServiceAccountName:           manager.config.RunnerServiceAccount,
			AutomountServiceAccountToken: boolPointer(false), EnableServiceLinks: boolPointer(false),
			RestartPolicy: corev1.RestartPolicyNever, TerminationGracePeriodSeconds: int64Pointer(3),
			ActiveDeadlineSeconds: int64Pointer(deadline),
			SecurityContext:       runtimeWorkloadPodSecurityContext(),
		},
	}
	for _, target := range []struct {
		name  string
		image runtimecontract.RuntimeImagePreparationImage
	}{{"prepare-role", work.RoleImage}, {"prepare-relay", work.RelayImage}} {
		if target.name == "prepare-relay" && work.RoleImage == work.RelayImage {
			continue
		}
		volumeName := target.name + "-scratch"
		pod.Spec.Volumes = append(pod.Spec.Volumes, corev1.Volume{
			Name: volumeName,
			VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{
				Medium: corev1.StorageMediumMemory, SizeLimit: quantityPointer(resource.MustParse("8Mi")),
			}},
		})
		pod.Spec.Containers = append(pod.Spec.Containers, corev1.Container{
			Name: target.name, Image: target.image.Reference, ImagePullPolicy: corev1.PullIfNotPresent,
			Args:      []string{"runtime-prepare-workspace"},
			Resources: smallResources(), SecurityContext: restrictedSecurityContext(10001),
			VolumeMounts: []corev1.VolumeMount{{Name: volumeName, MountPath: "/workspace"}},
		})
	}
	if requiredNode != "" {
		pod.Spec.Affinity = runtimePreparationNodeAffinity(requiredNode)
	}
	return pod, nil
}

// CheckRuntimeImagePreparationAdmission checks both branches of the installed policy with dry-run Pods before any preparation claims.
// CheckRuntimeImagePreparationAdmission проверяет разрешение и отказ установленной политики через сухой прогон Pod до захвата подготовки.
func (manager *Manager) CheckRuntimeImagePreparationAdmission(ctx context.Context) error {
	roleReference := manager.config.DefaultRoleImageReference
	_, digest, _ := strings.Cut(roleReference, "@")
	image := runtimecontract.RuntimeImagePreparationImage{Reference: roleReference, Digest: digest}
	work := runtimecontract.RuntimeImagePreparationWork{
		Profile: runtimecontract.RuntimeImagePreparationProfile, TaskRef: "rip_admission_readiness_1", TaskAttempt: 1, ExecutionAttempt: 1,
		Scope: runtimecontract.WorkspaceStorageScope{OrganizationRef: "org_readiness_probe", ProjectRef: "prj_readiness_probe",
			SessionRef: "ses_readiness_probe", AgentRef: "agt_readiness_probe"},
		RootRunRef: "run_readiness_probe", RunRef: "run_readiness_probe", NodeRef: "rno_readiness_probe", TurnRef: "trn_readiness_probe",
		CandidateDigest: manager.config.RoleRuntimeContractSHA256, DeadlineUnix: time.Now().Add(time.Minute).Unix(),
		RoleImage: image, RelayImage: image, RoleRuntimeContractRevision: manager.config.RoleRuntimeContractRevision,
		RoleRuntimeContractSHA256: manager.config.RoleRuntimeContractSHA256,
	}
	digestValue, err := work.Digest()
	if err != nil {
		return errors.New("build runtime image preparation admission check")
	}
	work.InputDigest = digestValue
	desired, err := manager.runtimeImagePreparationPod(work, "")
	if err != nil {
		return err
	}
	pods := manager.client.CoreV1().Pods(desired.Namespace)
	options := metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}}
	rejected, err := pods.Create(ctx, desired, options)
	if err != nil || !runtimePodMatches(rejected, desired) {
		return errors.New("runtime image preparation admission cannot create its exact Pod profile")
	}
	work.RoleImage.Digest = "sha256:" + strings.Repeat("a", 64)
	work.RoleImage.Reference = manager.config.PromotedRoleImageRepository + "@" + work.RoleImage.Digest
	work.InputDigest, err = work.Digest()
	if err != nil {
		return errors.New("build promoted runtime image preparation admission check")
	}
	desired, err = manager.runtimeImagePreparationPod(work, "")
	if err != nil {
		return err
	}
	rejected, err = pods.Create(ctx, desired, options)
	if err != nil || !runtimePodMatches(rejected, desired) {
		return errors.New("runtime image preparation admission rejects its promoted repository")
	}
	invalid := desired.DeepCopy()
	invalid.Labels["runtime.kodex.dev/mode"] = "turn"
	_, err = pods.Create(ctx, invalid, options)
	if err == nil || !strings.Contains(err.Error(), "runtime image preparation identity is invalid") {
		return errors.New("runtime image preparation admission is not enforced")
	}
	return nil
}

// runtimePreparationNodeAffinity keeps the normal scheduler in charge while selecting the exact observed node.
// runtimePreparationNodeAffinity оставляет решение штатному планировщику при выборе точной наблюдаемой ноды.
func runtimePreparationNodeAffinity(nodeName string) *corev1.Affinity {
	return &corev1.Affinity{NodeAffinity: &corev1.NodeAffinity{
		RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{
			{MatchFields: []corev1.NodeSelectorRequirement{{Key: "metadata.name", Operator: corev1.NodeSelectorOpIn, Values: []string{nodeName}}}},
		}},
	}}
}

// ReconcileRuntimeImagePreparation creates or rejoins the same credential-free probe and reports only bounded outcomes.
// ReconcileRuntimeImagePreparation создаёт либо повторно читает тот же Pod без учётных данных и сообщает ограниченный итог.
func (manager *Manager) ReconcileRuntimeImagePreparation(ctx context.Context, work runtimecontract.RuntimeImagePreparationWork, now time.Time) (*runtimecontract.RuntimeImagePreparationObservation, error) {
	if work.Validate() != nil {
		return nil, errors.New("runtime image preparation input is invalid")
	}
	requiredNode, err := manager.runtimeImagePreparationWorkspaceNode(ctx, work)
	if errors.Is(err, errWorkspacePreparedPVC) {
		return preparationFailure(work, now, runtimecontract.RuntimeImagePreparationWorkspaceUnavailable), nil
	}
	if err != nil {
		return nil, err
	}
	desired, err := manager.runtimeImagePreparationPod(work, requiredNode)
	if err != nil {
		return preparationFailure(work, now, runtimecontract.RuntimeImagePreparationImageRejected), nil
	}
	pods := manager.client.CoreV1().Pods(desired.Namespace)
	actual, err := pods.Get(ctx, desired.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) && now.Unix() < work.DeadlineUnix {
		if work.ActiveBudgetSeconds > 0 && requiredNode != "" {
			// Общий снимок может показывать свободное место на другой ноде.
			// Для local-path решение допустимо только по ноде самого тома.
			node, nodeErr := manager.runtimeImagePreparationNode(ctx, requiredNode)
			if nodeErr != nil {
				return nil, nodeErr
			}
			if node == nil && work.WorkspacePVCUID != "" {
				return preparationFailure(work, now, runtimecontract.RuntimeImagePreparationWorkspaceUnavailable), nil
			}
			if node == nil || !runtimePreparationNodeHealthy(*node) {
				return preparationFailure(work, now, runtimecontract.RuntimeImagePreparationSchedulingBlocked), nil
			}
			requests := resourcehelper.PodRequests(desired, resourcehelper.PodResourcesOptions{})
			available := schedulingRequests(node.Status.Allocatable)
			available.PodSlots = node.Status.Allocatable.Pods().Value()
			if !schedulingRequestsFit(available, schedulingRequests(requests)) {
				return preparationFailure(work, now, runtimecontract.RuntimeImagePreparationWorkspaceUnavailable), nil
			}
		}
		_, err := pods.Create(ctx, desired, metav1.CreateOptions{})
		if work.ActiveBudgetSeconds > 0 && temporaryPreparationQuota(err, desired.Name) {
			return preparationFailure(work, now, runtimecontract.RuntimeImagePreparationSchedulingBlocked), nil
		}
		if apierrors.IsForbidden(err) || apierrors.IsInvalid(err) {
			return preparationFailure(work, now, runtimecontract.RuntimeImagePreparationImageRejected), nil
		}
		if err != nil && !apierrors.IsAlreadyExists(err) {
			return nil, errors.New("create runtime image preparation Pod")
		}
		return nil, nil
	}
	if apierrors.IsNotFound(err) || now.Unix() >= work.DeadlineUnix {
		return preparationFailure(work, now, runtimecontract.RuntimeImagePreparationDeadlineExceeded), nil
	}
	if err != nil {
		return nil, errors.New("read runtime image preparation Pod")
	}
	if !runtimePodMatches(actual, desired) || !apiequality.Semantic.DeepEqual(actual.Spec.Affinity, desired.Spec.Affinity) {
		return preparationFailure(work, now, runtimecontract.RuntimeImagePreparationImageRejected), nil
	}
	if actual.DeletionTimestamp != nil {
		return preparationFailure(work, now, runtimecontract.RuntimeImagePreparationNodeChanged), nil
	}
	if work.ActiveBudgetSeconds > 0 && unscheduledPod(actual) {
		return preparationFailure(work, now, runtimecontract.RuntimeImagePreparationSchedulingBlocked), nil
	}
	observedAt := time.Now()
	if actual.Spec.NodeName != "" {
		node, err := manager.runtimeImagePreparationNode(ctx, actual.Spec.NodeName)
		if err != nil {
			return nil, err
		}
		if node == nil || !runtimePreparationNodeHealthy(*node) || node.CreationTimestamp.After(actual.CreationTimestamp.Time) {
			return preparationFailure(work, now, runtimecontract.RuntimeImagePreparationNodeChanged), nil
		}
		observedAt = time.Now()
		if receipt, ok := manager.observeRuntimeImagePreparation(work, requiredNode, actual, node, observedAt, runtimeImagePreparationReportEvidenceAge); ok {
			return &runtimecontract.RuntimeImagePreparationObservation{RuntimeImagePreparationReceipt: receipt}, nil
		}
	}
	switch actual.Status.Phase {
	case corev1.PodSucceeded:
		for _, container := range actual.Status.ContainerStatuses {
			if ended := container.State.Terminated; ended != nil && observedAt.Sub(ended.FinishedAt.Time) > runtimeImagePreparationReportEvidenceAge {
				return preparationFailure(work, now, runtimecontract.RuntimeImagePreparationNodeChanged), nil
			}
		}
		return preparationFailure(work, now, runtimecontract.RuntimeImagePreparationImageRejected), nil
	case corev1.PodFailed:
		if actual.Status.Reason == "Evicted" || actual.Status.Reason == "NodeLost" {
			return preparationFailure(work, now, runtimecontract.RuntimeImagePreparationNodeChanged), nil
		}
		return preparationFailure(work, now, runtimecontract.RuntimeImagePreparationImageRejected), nil
	}
	for _, container := range actual.Status.ContainerStatuses {
		waiting := container.State.Waiting
		if waiting == nil || (container.Name != "prepare-role" && container.Name != "prepare-relay") {
			continue
		}
		switch waiting.Reason {
		case "InvalidImageName", "ErrImageNeverPull":
			return preparationFailure(work, now, runtimecontract.RuntimeImagePreparationImageRejected), nil
		case "ErrImagePull", "ImagePullBackOff":
			if work.DeadlineUnix-now.Unix() <= 20 {
				return preparationFailure(work, now, runtimecontract.RuntimeImagePreparationRegistryUnavailable), nil
			}
		}
	}
	return nil, nil
}

// preparationFailure returns only a closed code and exact attempt identity, without kubelet text.
// preparationFailure возвращает только закрытый код и точную привязку попытки без текста kubelet.
func preparationFailure(work runtimecontract.RuntimeImagePreparationWork, now time.Time, code string) *runtimecontract.RuntimeImagePreparationObservation {
	return &runtimecontract.RuntimeImagePreparationObservation{
		RuntimeImagePreparationReceipt: runtimecontract.RuntimeImagePreparationReceipt{
			TaskRef: work.TaskRef, TaskAttempt: work.TaskAttempt, InputDigest: work.InputDigest, ObservedAtUnix: now.Unix(),
		},
		Failure: code,
	}
}

// runtimeImagePreparationWorkspaceNode verifies the session PVC and reads its qualified local-path placement, with no volume mounted by the probe.
// runtimeImagePreparationWorkspaceNode сверяет PVC сессии и читает его размещение в local-path. Pod подготовки этот том не монтирует.
func (manager *Manager) runtimeImagePreparationWorkspaceNode(ctx context.Context, work runtimecontract.RuntimeImagePreparationWork) (string, error) {
	name, err := runtimecontract.SessionPVCName(work.Scope.SessionRef)
	if err != nil {
		return "", errWorkspacePreparedPVC
	}
	pvc, err := manager.client.CoreV1().PersistentVolumeClaims(manager.config.RuntimeNamespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		if work.WorkspacePVCUID == "" {
			return "", nil
		}
		return "", errWorkspacePreparedPVC
	}
	if err != nil {
		return "", errors.New("read runtime image preparation workspace")
	}
	expectedLabels, expectedAnnotations, err := runtimecontract.SessionVolumeMetadata(work.Scope.OrganizationRef, work.Scope.ProjectRef, work.Scope.SessionRef)
	expected := metav1.ObjectMeta{Name: name, Namespace: manager.config.RuntimeNamespace, Labels: expectedLabels, Annotations: expectedAnnotations}
	if err != nil || pvc.Name != name || pvc.Namespace != expected.Namespace || pvc.DeletionTimestamp != nil ||
		!managedMetadataMatches(pvc.ObjectMeta, expected) ||
		(work.WorkspacePVCUID != "" && (string(pvc.UID) != work.WorkspacePVCUID || pvc.Status.Phase != corev1.ClaimBound || pvc.Spec.VolumeName == "")) {
		return "", errWorkspacePreparedPVC
	}
	if pvc.Spec.StorageClassName == nil || *pvc.Spec.StorageClassName != "local-path" {
		return "", nil
	}
	node := pvc.Annotations["volume.kubernetes.io/selected-node"]
	if node == "" && pvc.Status.Phase != corev1.ClaimBound {
		return "", nil
	}
	if !validDNSSubdomain(node) {
		return "", errWorkspacePreparedPVC
	}
	return node, nil
}

// runtimeImagePreparationNode uses the existing capacity observer's read-only list entitlement for one exact node.
// runtimeImagePreparationNode читает одну точную ноду действующим разрешением list наблюдателя ёмкости.
func (manager *Manager) runtimeImagePreparationNode(ctx context.Context, name string) (*corev1.Node, error) {
	result, err := manager.client.CoreV1().Nodes().List(ctx, metav1.ListOptions{
		FieldSelector: fields.OneTermEqualSelector("metadata.name", name).String(), Limit: 2,
	})
	if err != nil {
		return nil, errors.New("observe runtime image preparation node")
	}
	if len(result.Items) != 1 || result.Continue != "" || result.Items[0].Name != name {
		return nil, nil
	}
	return &result.Items[0], nil
}

// VerifyRuntimeImagePreparationHandoff verifies its exact claim binding and re-observes the live Pod and node before credentials may be requested.
// VerifyRuntimeImagePreparationHandoff сверяет точную аренду и повторно читает живые Pod и ноду до запроса учётных данных.
func (manager *Manager) VerifyRuntimeImagePreparationHandoff(
	ctx context.Context,
	work runtimecontract.RuntimeImagePreparationWork,
	receipt runtimecontract.RuntimeImagePreparationReceipt,
	input runtimecontract.RunnerInput,
	now time.Time,
) error {
	if !receipt.Matches(work) || work.Scope.OrganizationRef != input.OrganizationRef || work.Scope.ProjectRef != input.ProjectRef ||
		work.Scope.SessionRef != input.SessionRef || work.Scope.AgentRef != input.AgentRef || work.RunRef != input.RunRef ||
		work.NodeRef != input.NodeRef || work.TurnRef != input.TurnRef || work.ExecutionAttempt != input.Attempt ||
		work.RoleImage.Reference != input.ImageReference || work.RoleImage.Digest != input.ImageManifestDigest ||
		work.RoleRuntimeContractRevision != input.RoleRuntimeContractRevision || work.RoleRuntimeContractSHA256 != input.RoleRuntimeContractSHA256 ||
		now.Unix() < receipt.ObservedAtUnix || now.Sub(time.Unix(receipt.ObservedAtUnix, 0)) > runtimecontract.RuntimeImagePreparationMaximumAge {
		return errors.New("runtime image preparation handoff is invalid")
	}
	if input.WorkspaceStorage != nil {
		if input.WorkspaceStorage.VolumeReady == nil || work.WorkspacePVCUID != input.WorkspaceStorage.VolumeReady.Preparation.PVCUID {
			return errWorkspacePreparedPVC
		}
	} else if work.WorkspacePVCUID != "" {
		return errWorkspacePreparedPVC
	}
	requiredNode, err := manager.runtimeImagePreparationWorkspaceNode(ctx, work)
	if err != nil {
		return err
	}
	desired, err := manager.runtimeImagePreparationPod(work, requiredNode)
	if err != nil {
		return err
	}
	pod, err := manager.client.CoreV1().Pods(desired.Namespace).Get(ctx, desired.Name, metav1.GetOptions{})
	if err != nil || string(pod.UID) != receipt.PodUID {
		return errors.New("runtime image preparation Pod changed")
	}
	node, err := manager.runtimeImagePreparationNode(ctx, receipt.NodeName)
	if err != nil || node == nil || string(node.UID) != receipt.NodeUID {
		return errors.New("runtime image preparation node changed")
	}
	// Kubernetes reads can consume the remaining receipt lifetime. Check both clocks at the last observation.
	// Чтение Kubernetes может занять остаток срока квитанции. Сверяем оба срока при последнем наблюдении.
	verified := time.Now()
	if _, ok := manager.observeRuntimeImagePreparation(work, requiredNode, pod, node, verified, runtimeImagePreparationFinishedEvidenceAge); !ok ||
		ctx.Err() != nil || verified.Before(now) || verified.Sub(time.Unix(receipt.ObservedAtUnix, 0)) > runtimecontract.RuntimeImagePreparationMaximumAge {
		return errors.New("runtime image preparation proof changed")
	}
	return nil
}

// RetireRuntimeImagePreparation deletes only the exact credential-free Pod whose preparation the owner retired.
// RetireRuntimeImagePreparation удаляет только точный Pod без учётных данных, подготовку которого закрыл владелец.
func (manager *Manager) RetireRuntimeImagePreparation(ctx context.Context, work runtimecontract.RuntimeImagePreparationWork) error {
	desired, err := manager.runtimeImagePreparationPod(work, "")
	if err != nil {
		return err
	}
	pods := manager.client.CoreV1().Pods(desired.Namespace)
	actual, err := pods.Get(ctx, desired.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil || actual.UID == "" || !runtimePodMatches(actual, desired) {
		return errors.New("retired runtime image preparation identity is unavailable")
	}
	err = pods.Delete(ctx, actual.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &actual.UID}})
	if err != nil && !apierrors.IsNotFound(err) {
		return errors.New("delete retired runtime image preparation Pod")
	}
	return nil
}

// runtimePreparationNodeHealthy avoids projecting credentials during pressure or node replacement.
// runtimePreparationNodeHealthy исключает проекцию учётных данных при нехватке ресурсов либо замене ноды.
func runtimePreparationNodeHealthy(node corev1.Node) bool {
	if node.DeletionTimestamp != nil || !schedulingNodeEligible(node) {
		return false
	}
	for _, condition := range node.Status.Conditions {
		switch condition.Type {
		case corev1.NodeDiskPressure, corev1.NodeMemoryPressure, corev1.NodePIDPressure:
			if condition.Status != corev1.ConditionFalse {
				return false
			}
		}
	}
	return true
}

// CleanupRuntimeImagePreparations removes only expired objects in the dedicated preparation profile using UID preconditions.
// CleanupRuntimeImagePreparations удаляет только просроченные объекты профиля подготовки с условием по UID.
func (manager *Manager) CleanupRuntimeImagePreparations(ctx context.Context, now time.Time) error {
	pods := manager.client.CoreV1().Pods(manager.config.RuntimeNamespace)
	batch, err := pods.List(ctx, metav1.ListOptions{
		LabelSelector: labels.Set{managedLabel: "true", modeLabel: runtimeImagePreparationMode,
			"app.kubernetes.io/part-of": "kodex", "app.kubernetes.io/component": runtimeImagePreparationMode}.AsSelector().String(), Limit: 64,
	})
	if err != nil {
		return errors.New("list runtime image preparation Pods")
	}
	for _, pod := range batch.Items {
		deadline, err := strconv.ParseInt(pod.Annotations[runtimeImagePreparationDeadline], 10, 64)
		if err != nil || deadline > now.Unix() || pod.UID == "" || pod.DeletionTimestamp != nil ||
			!runtimeImagePreparationPodNamePattern.MatchString(pod.Name) {
			continue
		}
		if err := pods.Delete(ctx, pod.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &pod.UID}}); err != nil && !apierrors.IsNotFound(err) {
			return errors.New("delete expired runtime image preparation Pod")
		}
	}
	return nil
}

// observeRuntimeImagePreparation accepts only successful exact image invocations on the original ready node.
// The receipt records observations, it does not reserve the node or admit the subsequent execution.
// observeRuntimeImagePreparation принимает только успешный вызов точных образов на исходной готовой ноде.
// Квитанция сохраняет наблюдение, не резервирует ноду и не допускает последующий ход.
func (manager *Manager) observeRuntimeImagePreparation(
	work runtimecontract.RuntimeImagePreparationWork,
	requiredNode string,
	pod *corev1.Pod,
	node *corev1.Node,
	observedAt time.Time,
	finishedEvidenceAge time.Duration,
) (runtimecontract.RuntimeImagePreparationReceipt, bool) {
	var empty runtimecontract.RuntimeImagePreparationReceipt
	desired, err := manager.runtimeImagePreparationPod(work, requiredNode)
	if err != nil || pod == nil || node == nil ||
		pod.Namespace != desired.Namespace || pod.Name != desired.Name || pod.DeletionTimestamp != nil ||
		pod.CreationTimestamp.IsZero() || pod.Status.Phase != corev1.PodSucceeded ||
		node.CreationTimestamp.IsZero() ||
		node.CreationTimestamp.After(pod.CreationTimestamp.Time) || !runtimePreparationNodeHealthy(*node) ||
		pod.Spec.NodeName == "" || pod.Spec.NodeName != node.Name ||
		(requiredNode != "" && node.Name != requiredNode) ||
		!runtimePodMatches(pod, desired) || !apiequality.Semantic.DeepEqual(pod.Spec.Affinity, desired.Spec.Affinity) ||
		len(pod.Spec.NodeSelector) != 0 || len(pod.Spec.EphemeralContainers) != 0 || len(pod.Spec.ImagePullSecrets) != 0 ||
		!apiequality.Semantic.DeepEqual(pod.Spec.ActiveDeadlineSeconds, desired.Spec.ActiveDeadlineSeconds) ||
		len(pod.Status.ContainerStatuses) != len(desired.Spec.Containers) {
		return empty, false
	}
	for _, expected := range desired.Spec.Containers {
		_, digest, _ := strings.Cut(expected.Image, "@")
		found := false
		for _, status := range pod.Status.ContainerStatuses {
			if status.Name != expected.Name {
				continue
			}
			ended := status.State.Terminated
			if found || ended == nil || ended.ExitCode != 0 || status.RestartCount != 0 ||
				status.ContainerID == "" || ended.StartedAt.IsZero() || ended.FinishedAt.IsZero() ||
				ended.FinishedAt.Before(&ended.StartedAt) || ended.FinishedAt.After(observedAt) ||
				observedAt.Sub(ended.FinishedAt.Time) > finishedEvidenceAge ||
				(status.ImageID != digest && !strings.HasSuffix(status.ImageID, "@"+digest)) {
				return empty, false
			}
			found = true
		}
		if !found {
			return empty, false
		}
	}
	receipt := runtimecontract.RuntimeImagePreparationReceipt{
		TaskRef: work.TaskRef, TaskAttempt: work.TaskAttempt, InputDigest: work.InputDigest,
		PodUID: string(pod.UID), NodeName: node.Name, NodeUID: string(node.UID), ObservedAtUnix: observedAt.Unix(),
		RoleImage: work.RoleImage, RelayImage: work.RelayImage,
	}
	if !receipt.Matches(work) {
		return empty, false
	}
	return receipt, true
}
