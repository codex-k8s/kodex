package runtimepolicywire

import (
	"strings"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// ImagePreparationToProto carries only exact preparation pins. The report fence is delivered separately.
// ImagePreparationToProto передаёт только точные привязки подготовки. Барьер отчёта выдаётся отдельно.
func ImagePreparationToProto(work runtimecontract.RuntimeImagePreparationWork) *cp.RuntimeImagePreparation {
	return &cp.RuntimeImagePreparation{
		ActiveBudgetSeconds: work.ActiveBudgetSeconds, ImagePreparationSeconds: work.ImagePreparationSeconds, Profile: work.Profile, TaskRef: work.TaskRef, TaskAttempt: work.TaskAttempt, ExecutionAttempt: work.ExecutionAttempt,
		OrganizationRef: work.Scope.OrganizationRef, ProjectRef: work.Scope.ProjectRef, SessionRef: work.Scope.SessionRef, AgentRef: work.Scope.AgentRef,
		RootRunRef: work.RootRunRef, RunRef: work.RunRef, NodeRef: work.NodeRef, TurnRef: work.TurnRef,
		CandidateDigest: work.CandidateDigest, DeadlineUnix: work.DeadlineUnix, WorkspacePvcUid: work.WorkspacePVCUID,
		RoleImage: imagePinToProto(work.RoleImage), RelayImage: imagePinToProto(work.RelayImage),
		RoleRuntimeContractRevision: work.RoleRuntimeContractRevision, RoleRuntimeContractSha256: work.RoleRuntimeContractSHA256,
		InputDigest: work.InputDigest,
	}
}

// ImagePreparationFromProto rejects unreadable or changed owner input before any Kubernetes request.
// ImagePreparationFromProto отклоняет нечитаемый или изменённый вход владельца до запроса к Kubernetes.
func ImagePreparationFromProto(message *cp.RuntimeImagePreparation) (runtimecontract.RuntimeImagePreparationWork, bool) {
	if message == nil || len(message.ProtoReflect().GetUnknown()) != 0 ||
		!validImagePinMessage(message.GetRoleImage()) || !validImagePinMessage(message.GetRelayImage()) {
		return runtimecontract.RuntimeImagePreparationWork{}, false
	}
	work := runtimecontract.RuntimeImagePreparationWork{
		ActiveBudgetSeconds: message.GetActiveBudgetSeconds(), ImagePreparationSeconds: message.GetImagePreparationSeconds(), Profile: message.GetProfile(), TaskRef: message.GetTaskRef(), TaskAttempt: message.GetTaskAttempt(), ExecutionAttempt: message.GetExecutionAttempt(),
		Scope: runtimecontract.WorkspaceStorageScope{OrganizationRef: message.GetOrganizationRef(), ProjectRef: message.GetProjectRef(),
			SessionRef: message.GetSessionRef(), AgentRef: message.GetAgentRef()},
		RootRunRef: message.GetRootRunRef(), RunRef: message.GetRunRef(), NodeRef: message.GetNodeRef(), TurnRef: message.GetTurnRef(),
		CandidateDigest: message.GetCandidateDigest(), DeadlineUnix: message.GetDeadlineUnix(), WorkspacePVCUID: message.GetWorkspacePvcUid(),
		RoleImage: imagePinFromProto(message.GetRoleImage()), RelayImage: imagePinFromProto(message.GetRelayImage()),
		RoleRuntimeContractRevision: message.GetRoleRuntimeContractRevision(), RoleRuntimeContractSHA256: message.GetRoleRuntimeContractSha256(),
		InputDigest: message.GetInputDigest(),
	}
	return work, work.Validate() == nil
}

// ImagePreparationObservationToProto serializes a positive bounded observation or an enumerated failure.
// ImagePreparationObservationToProto сериализует ограниченное положительное наблюдение либо причину отказа из перечисления.
func ImagePreparationObservationToProto(value runtimecontract.RuntimeImagePreparationObservation) *cp.RuntimeImagePreparationObservation {
	message := &cp.RuntimeImagePreparationObservation{
		TaskRef: value.TaskRef, TaskAttempt: value.TaskAttempt, InputDigest: value.InputDigest,
		PodUid: value.PodUID, NodeName: value.NodeName, NodeUid: value.NodeUID, ObservedAtUnix: value.ObservedAtUnix,
	}
	if value.Failure == "" {
		message.RoleImage, message.RelayImage = imagePinToProto(value.RoleImage), imagePinToProto(value.RelayImage)
	} else {
		message.Failure = cp.RuntimeImagePreparationFailure(cp.RuntimeImagePreparationFailure_value["RUNTIME_IMAGE_PREPARATION_FAILURE_"+value.Failure])
	}
	return message
}

// ImagePreparationObservationFromProto closes the observation union before owner-side attempt and authority checks.
// ImagePreparationObservationFromProto проверяет форму отчёта перед проверкой попытки и полномочий владельцем.
func ImagePreparationObservationFromProto(message *cp.RuntimeImagePreparationObservation) (runtimecontract.RuntimeImagePreparationObservation, bool) {
	if message == nil || len(message.ProtoReflect().GetUnknown()) != 0 ||
		!validImagePinMessage(message.GetRoleImage()) || !validImagePinMessage(message.GetRelayImage()) {
		return runtimecontract.RuntimeImagePreparationObservation{}, false
	}
	result := runtimecontract.RuntimeImagePreparationObservation{
		RuntimeImagePreparationReceipt: runtimecontract.RuntimeImagePreparationReceipt{
			TaskRef: message.GetTaskRef(), TaskAttempt: message.GetTaskAttempt(), InputDigest: message.GetInputDigest(),
			PodUID: message.GetPodUid(), NodeName: message.GetNodeName(), NodeUID: message.GetNodeUid(),
			ObservedAtUnix: message.GetObservedAtUnix(), RoleImage: imagePinFromProto(message.GetRoleImage()), RelayImage: imagePinFromProto(message.GetRelayImage()),
		},
	}
	if failure := message.GetFailure(); failure != cp.RuntimeImagePreparationFailure_RUNTIME_IMAGE_PREPARATION_FAILURE_UNSPECIFIED {
		result.Failure = strings.TrimPrefix(failure.String(), "RUNTIME_IMAGE_PREPARATION_FAILURE_")
		if message.RoleImage != nil || message.RelayImage != nil {
			return runtimecontract.RuntimeImagePreparationObservation{}, false
		}
	}
	return result, result.Valid()
}

// imagePinToProto copies the reference without making it eligible for a pull.
// imagePinToProto копирует ссылку без предоставления допуска к загрузке.
func imagePinToProto(pin runtimecontract.RuntimeImagePreparationImage) *cp.RuntimeImagePin {
	return &cp.RuntimeImagePin{Reference: pin.Reference, Digest: pin.Digest}
}

// imagePinFromProto preserves absent pins as empty values for the closed domain validator.
// imagePinFromProto передаёт отсутствующие привязки как пустые значения закрытому валидатору.
func imagePinFromProto(pin *cp.RuntimeImagePin) runtimecontract.RuntimeImagePreparationImage {
	return runtimecontract.RuntimeImagePreparationImage{Reference: pin.GetReference(), Digest: pin.GetDigest()}
}

// validImagePinMessage rejects unknown fields of a present image pin.
// validImagePinMessage отклоняет неизвестные поля переданной привязки образа.
func validImagePinMessage(pin *cp.RuntimeImagePin) bool {
	return pin == nil || len(pin.ProtoReflect().GetUnknown()) == 0
}
