package runtimecontract

import (
	"encoding/json"
	"errors"
	"regexp"
	"time"
)

const (
	// RuntimeImagePreparationProfile identifies pre-lease preparation for a queued runtime candidate.
	// RuntimeImagePreparationProfile обозначает подготовку образов кандидата в очереди до выдачи аренды.
	RuntimeImagePreparationProfile = "RUNTIME_IMAGE_PREPARATION_V1"
	// MaximumRuntimeImagePreparationBytes limits an exact attempt or receipt before persistence.
	// MaximumRuntimeImagePreparationBytes ограничивает размер точной попытки или квитанции до записи.
	MaximumRuntimeImagePreparationBytes = 4096
	// RuntimeImagePreparationMaximumAge is the positive proof window used before credential projection.
	// RuntimeImagePreparationMaximumAge задаёт окно положительной квитанции до проекции учётных данных.
	RuntimeImagePreparationMaximumAge = 15 * time.Second
	// RuntimeImagePreparationMaximumAttempts bounds physical replacements of the same execution generation.
	// RuntimeImagePreparationMaximumAttempts ограничивает физические замены одного поколения выполнения.
	RuntimeImagePreparationMaximumAttempts int32 = 3
	// RuntimeImagePreparationRegistryUnavailable classifies a pull failure after its bounded wait.
	// RuntimeImagePreparationRegistryUnavailable обозначает сбой загрузки после ограниченного ожидания.
	RuntimeImagePreparationRegistryUnavailable = "REGISTRY_UNAVAILABLE"
	// RuntimeImagePreparationImageRejected records a denied preparation image or inconsistent materialization.
	// RuntimeImagePreparationImageRejected обозначает отказ в образе или несовпадение размещения.
	RuntimeImagePreparationImageRejected = "IMAGE_REJECTED"
	// RuntimeImagePreparationNodeChanged asks the owner to advance the preparation incarnation.
	// RuntimeImagePreparationNodeChanged просит владельца сменить поколение подготовки.
	RuntimeImagePreparationNodeChanged = "NODE_CHANGED"
	// RuntimeImagePreparationDeadlineExceeded records expiry of the preparation window.
	// RuntimeImagePreparationDeadlineExceeded обозначает истечение окна подготовки.
	RuntimeImagePreparationDeadlineExceeded = "DEADLINE_EXCEEDED"
	// RuntimeImagePreparationSchedulingBlocked denotes a temporary scheduler rejection before any container ran.
	// RuntimeImagePreparationSchedulingBlocked обозначает временный отказ до запуска контейнеров.
	RuntimeImagePreparationSchedulingBlocked = "SCHEDULING_BLOCKED"
	// RuntimeImagePreparationWorkspaceUnavailable records a missing exact volume placement.
	// RuntimeImagePreparationWorkspaceUnavailable обозначает отсутствие точного размещения тома.
	RuntimeImagePreparationWorkspaceUnavailable = "WORKSPACE_UNAVAILABLE"
)

var (
	// runtimeImagePreparationTaskRefPattern separates preparation tasks from execution leases and volume tasks.
	// runtimeImagePreparationTaskRefPattern отделяет задачи подготовки образов от аренд хода и задач томов.
	runtimeImagePreparationTaskRefPattern = regexp.MustCompile("^rip_[A-Za-z0-9_-]{8,89}$")
	// runtimeImagePreparationNodePattern accepts only bounded Kubernetes DNS subdomain node names.
	// runtimeImagePreparationNodePattern принимает только ограниченные DNS-имена нод Kubernetes.
	runtimeImagePreparationNodePattern = regexp.MustCompile("^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$")
	// errRuntimeImagePreparationInvalid keeps invalid inputs and proof failures out of registry and Kubernetes actions.
	// errRuntimeImagePreparationInvalid не допускает неверный вход или квитанцию к операциям Kubernetes и реестра.
	errRuntimeImagePreparationInvalid = errors.New("invalid runtime image preparation")
)

// RuntimeImagePreparationImage pins the exact registry reference and manifest digest observed by the workload.
// RuntimeImagePreparationImage закрепляет точную ссылку реестра и дайджест манифеста, который наблюдает workload.
type RuntimeImagePreparationImage struct {
	Reference string `json:"reference"`
	Digest    string `json:"digest"`
}

// ValidRuntimeImagePreparationTaskRef checks the closed namespace before an owner-side readback lookup.
// ValidRuntimeImagePreparationTaskRef проверяет закрытое пространство ссылок перед сверкой у владельца.
func ValidRuntimeImagePreparationTaskRef(ref string) bool {
	return runtimeImagePreparationTaskRefPattern.MatchString(ref)
}

// RuntimeImagePreparationWork freezes a queued execution candidate without a provider session, runtime input or credential.
// RuntimeImagePreparationWork фиксирует кандидата в очереди без сессии провайдера, входа выполнения и учётных данных.
type RuntimeImagePreparationWork struct {
	ActiveBudgetSeconds         int64                        `json:"active_budget_seconds,omitempty"`
	ImagePreparationSeconds     int64                        `json:"image_preparation_seconds,omitempty"`
	Profile                     string                       `json:"profile"`
	TaskRef                     string                       `json:"task_ref"`
	TaskAttempt                 int32                        `json:"task_attempt"`
	ExecutionAttempt            int32                        `json:"execution_attempt"`
	Scope                       WorkspaceStorageScope        `json:"scope"`
	RootRunRef                  string                       `json:"root_run_ref"`
	RunRef                      string                       `json:"run_ref"`
	NodeRef                     string                       `json:"node_ref"`
	TurnRef                     string                       `json:"turn_ref"`
	CandidateDigest             string                       `json:"candidate_digest"`
	DeadlineUnix                int64                        `json:"deadline_unix"`
	WorkspacePVCUID             string                       `json:"workspace_pvc_uid,omitempty"`
	RoleImage                   RuntimeImagePreparationImage `json:"role_image"`
	RelayImage                  RuntimeImagePreparationImage `json:"relay_image"`
	RoleRuntimeContractRevision uint64                       `json:"role_runtime_contract_revision"`
	RoleRuntimeContractSHA256   string                       `json:"role_runtime_contract_sha256"`
	InputDigest                 string                       `json:"input_digest"`
}

// Digest commits the immutable attempt and its candidate, target images and deadline.
// Digest закрепляет неизменяемую попытку, её кандидата, целевые образы и дедлайн.
func (work RuntimeImagePreparationWork) Digest() (string, error) {
	if work.Profile != RuntimeImagePreparationProfile ||
		work.ActiveBudgetSeconds < 0 || work.ActiveBudgetSeconds > MaximumRuntimeStageSeconds ||
		work.ImagePreparationSeconds != 0 && !ValidResourceTimeouts(&work.ImagePreparationSeconds, nil, nil) ||
		!ValidRuntimeImagePreparationTaskRef(work.TaskRef) ||
		work.TaskAttempt < 1 || work.TaskAttempt > RuntimeImagePreparationMaximumAttempts || work.ExecutionAttempt < 1 ||
		work.Scope.Validate() != nil ||
		!opaqueReferencePattern.MatchString(work.RootRunRef) || !opaqueReferencePattern.MatchString(work.RunRef) ||
		!opaqueReferencePattern.MatchString(work.NodeRef) || !opaqueReferencePattern.MatchString(work.TurnRef) ||
		!sha256Pattern.MatchString(work.CandidateDigest) || work.DeadlineUnix < 1 ||
		work.RoleRuntimeContractRevision == 0 || !sha256Pattern.MatchString(work.RoleRuntimeContractSHA256) ||
		(work.WorkspacePVCUID != "" && !workspaceUID(work.WorkspacePVCUID)) ||
		!validPinnedImage(work.RoleImage.Reference, work.RoleImage.Digest) ||
		!validPinnedImage(work.RelayImage.Reference, work.RelayImage.Digest) {
		return "", errRuntimeImagePreparationInvalid
	}
	work.InputDigest = ""
	raw, err := json.Marshal(work)
	if err != nil || len(raw) > MaximumRuntimeImagePreparationBytes {
		return "", errRuntimeImagePreparationInvalid
	}
	return sha256Sum(raw), nil
}

// Validate requires the committed digest before a consumer can inspect or publish an image preparation Pod.
// Validate требует совпадения дайджеста до чтения или публикации Pod подготовки образов.
func (work RuntimeImagePreparationWork) Validate() error {
	digest, err := work.Digest()
	if err != nil || work.InputDigest != digest {
		return errRuntimeImagePreparationInvalid
	}
	return nil
}

// RuntimeImagePreparationReceipt binds the exact Pod and node to a successful observation of all required image pins.
// RuntimeImagePreparationReceipt связывает точные Pod и ноду с успешным наблюдением всех нужных образов.
type RuntimeImagePreparationReceipt struct {
	TaskRef        string                       `json:"task_ref"`
	TaskAttempt    int32                        `json:"task_attempt"`
	InputDigest    string                       `json:"input_digest"`
	PodUID         string                       `json:"pod_uid"`
	NodeName       string                       `json:"node_name"`
	NodeUID        string                       `json:"node_uid"`
	ObservedAtUnix int64                        `json:"observed_at_unix"`
	RoleImage      RuntimeImagePreparationImage `json:"role_image"`
	RelayImage     RuntimeImagePreparationImage `json:"relay_image"`
}

// RuntimeImagePreparationObservation reports either a successful exact placement or a bounded attempt failure.
// RuntimeImagePreparationObservation сообщает либо точное успешное размещение, либо ограниченную причину неудачи попытки.
type RuntimeImagePreparationObservation struct {
	RuntimeImagePreparationReceipt
	Failure string `json:"failure,omitempty"`
}

// Valid verifies the report envelope before the owner reads the exact pending work and checks its freshness.
// Valid проверяет форму отчёта до чтения владельцем точной ожидающей задачи и проверки её свежести.
func (observation RuntimeImagePreparationObservation) Valid() bool {
	if !ValidRuntimeImagePreparationTaskRef(observation.TaskRef) ||
		observation.TaskAttempt < 1 || observation.TaskAttempt > RuntimeImagePreparationMaximumAttempts ||
		!sha256Pattern.MatchString(observation.InputDigest) || observation.ObservedAtUnix <= 0 {
		return false
	}
	switch observation.Failure {
	case "":
		return workspaceUID(observation.PodUID) && workspaceUID(observation.NodeUID) &&
			len(observation.NodeName) <= 253 && runtimeImagePreparationNodePattern.MatchString(observation.NodeName) &&
			validPinnedImage(observation.RoleImage.Reference, observation.RoleImage.Digest) &&
			validPinnedImage(observation.RelayImage.Reference, observation.RelayImage.Digest)
	case RuntimeImagePreparationSchedulingBlocked, RuntimeImagePreparationRegistryUnavailable, RuntimeImagePreparationImageRejected,
		RuntimeImagePreparationNodeChanged, RuntimeImagePreparationDeadlineExceeded, RuntimeImagePreparationWorkspaceUnavailable:
		return observation.PodUID == "" && observation.NodeUID == "" && observation.NodeName == "" &&
			observation.RoleImage == (RuntimeImagePreparationImage{}) && observation.RelayImage == (RuntimeImagePreparationImage{})
	default:
		return false
	}
}

// Matches checks exact request identity and the shape of the physical receipt.
// The owner must also verify current task authority, receipt freshness and node availability.
// Matches сверяет точную задачу и форму физической квитанции.
// Владелец отдельно подтверждает актуальность полномочий, свежесть квитанции и доступность ноды.
func (receipt RuntimeImagePreparationReceipt) Matches(work RuntimeImagePreparationWork) bool {
	return work.Validate() == nil && receipt.TaskRef == work.TaskRef &&
		receipt.TaskAttempt == work.TaskAttempt && receipt.InputDigest == work.InputDigest &&
		workspaceUID(receipt.PodUID) && workspaceUID(receipt.NodeUID) &&
		len(receipt.NodeName) <= 253 && runtimeImagePreparationNodePattern.MatchString(receipt.NodeName) &&
		receipt.ObservedAtUnix > 0 && receipt.ObservedAtUnix <= work.DeadlineUnix &&
		receipt.RoleImage == work.RoleImage && receipt.RelayImage == work.RelayImage
}
