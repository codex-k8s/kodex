package grpc

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	promptservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/prompt"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// ValidatePromptTemplate resolves the exact RPC principal and delegates pinned contextual
// validation, returning owner context and safe diagnostics with valid=false on any error
// diagnostic.
// ValidatePromptTemplate разрешает principal точного RPC и передаёт контекстную валидацию с pins,
// возвращая контекст владельца и безопасную диагностику с valid=false при любом сообщении ERROR.
func (server *Server) ValidatePromptTemplate(ctx context.Context, request *controlplanev1.ValidatePromptTemplateRequest) (*controlplanev1.ValidatePromptTemplateResponse, error) {
	p, err := principal(ctx, controlplanev1.PlatformQueryService_ValidatePromptTemplate_FullMethodName)
	if err != nil {
		return nil, err
	}
	result, err := server.service.ValidatePromptTemplateWithContext(ctx, p, request.GetTemplate(), request.GetTargetKind(), request.GetTargetRef(), castPromptPreviewContext(request.GetContext()), request.GetExpectedContextDigest())
	if err != nil {
		return nil, transportError(err)
	}
	response := &controlplanev1.ValidatePromptTemplateResponse{Valid: result.Complete, ContextPin: castPromptContextPin(result.ContextPin)}
	for _, diagnostic := range result.Diagnostics {
		response.Diagnostics = append(response.Diagnostics, castPromptDiagnostic(diagnostic))
		if diagnostic.Severity == "ERROR" {
			response.Valid = false
		}
	}
	return response, nil
}

// PreviewPromptTemplate resolves exact RPC authority and owner preview context, rejects incomplete
// materialization and maps diagnostics to typed errors before projecting permitted safe or full
// output.
// PreviewPromptTemplate разрешает полномочия точного RPC и контекст предпросмотра владельца,
// отклоняет неполную материализацию и переводит диагностику в типизированные ошибки до выдачи
// разрешённого безопасного либо полного вывода.
func (server *Server) PreviewPromptTemplate(ctx context.Context, request *controlplanev1.PreviewPromptTemplateRequest) (*controlplanev1.PreviewPromptTemplateResponse, error) {
	p, err := principal(ctx, controlplanev1.PlatformQueryService_PreviewPromptTemplate_FullMethodName)
	if err != nil {
		return nil, err
	}
	ctx = value.WithPresentationLocale(ctx, requestLocale(ctx, p.CallerWorkload))
	previewContext := castPromptPreviewContext(request.GetContext())
	var result promptservice.Materialization
	if request.GetEditorMode() {
		if request.GetTargetKind() != promptservice.TargetAgent || request.GetIncludeFullMaterialization() {
			return nil, transportError(errs.ErrInvalid)
		}
		result, err = server.service.PreviewAgentInstructionEditor(ctx, p, request.GetTemplate(), request.GetTargetRef(), previewContext, request.GetExpectedContextDigest())
	} else {
		result, err = server.service.PreviewPromptTemplateWithContext(ctx, p, request.GetTemplate(), request.GetTargetKind(),
			request.GetTargetRef(), request.GetIncludeFullMaterialization(), previewContext, request.GetExpectedContextDigest())
	}
	if err != nil {
		if errors.Is(err, errs.ErrInvalid) && len(result.Diagnostics) > 0 {
			return nil, promptTemplateError(result.Diagnostics)
		}
		return nil, transportError(err)
	}
	if !result.Complete {
		if promptDiagnosticsHaveError(result.Diagnostics) {
			return nil, promptTemplateError(result.Diagnostics)
		}
		return nil, transportError(errs.ErrUnavailable)
	}
	return castPromptMaterialization(result, request.GetIncludeFullMaterialization())
}

// initialInstructionError returns positions only to the author of the submitted first revision.
// initialInstructionError возвращает позиции только автору переданной первой редакции.
func initialInstructionError(err error) error {
	var invalid *promptservice.InstructionError
	if !errors.As(err, &invalid) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return transportError(err)
	}
	d := invalid.Diagnostic
	if len(d.VariableName) > 160 || strings.ContainsAny(d.VariableName, "\r\n\x00") {
		d.VariableName = ""
	}
	return promptTemplateError([]promptservice.Diagnostic{d})
}

// promptDiagnosticsHaveError reports whether any materialization diagnostic has exact ERROR
// severity without interpreting messages or changing diagnostic order.
// promptDiagnosticsHaveError определяет наличие диагностики материализации с точной severity ERROR
// без интерпретации сообщений и изменения их порядка.
func promptDiagnosticsHaveError(diagnostics []promptservice.Diagnostic) bool {
	for _, diagnostic := range diagnostics {
		if diagnostic.Severity == "ERROR" {
			return true
		}
	}
	return false
}

// promptTemplateError wraps safe prompt diagnostics in typed InvalidArgument details, falling back
// to the generic status if detail attachment fails.
// promptTemplateError оборачивает безопасную диагностику prompt в типизированные детали
// InvalidArgument и возвращает общий статус при невозможности прикрепить детали.
func promptTemplateError(diagnostics []promptservice.Diagnostic) error {
	base := status.New(codes.InvalidArgument, "prompt template is invalid")
	detail := &controlplanev1.PromptTemplateErrorDetail{}
	for _, diagnostic := range diagnostics {
		detail.Diagnostics = append(detail.Diagnostics, castPromptDiagnostic(diagnostic))
	}
	withDetails, err := base.WithDetails(detail)
	if err != nil {
		return base.Err()
	}
	return withDetails.Err()
}

// castPromptMaterialization projects safe preview, pins, provenance and diagnostics, selecting
// full text/sections only when requested after owner permission checks and rejecting malformed
// mapped slots or diffs.
// castPromptMaterialization проецирует безопасный предпросмотр, pins, происхождение и диагностику,
// выбирая полный текст и секции только по запросу после проверки прав владельцем и отклоняя
// неверные слоты либо diff.
func castPromptMaterialization(result promptservice.Materialization, full bool) (*controlplanev1.PreviewPromptTemplateResponse, error) {
	var err error
	response := &controlplanev1.PreviewPromptTemplateResponse{SafePreview: promptservice.SafePreview(result.SafePrompt),
		Complete:    result.Complete,
		TemplateRef: result.TemplateRef, TemplateDigest: result.TemplateDigest,
		MaterializationDigest: result.Digest, EffectiveCapabilities: result.EffectiveCapabilities,
		EditorPreview: result.EditorPreview, ExampleVariables: result.ExampleVariables}
	if full {
		response.FullMaterializedPrompt = result.Prompt
	}
	response.ServiceTemplateRevision, response.ServiceTemplateDigest, response.VariableSnapshotDigest, response.Locale = result.ServiceTemplateRevision, result.ServiceTemplateDigest, result.VariableSnapshotDigest, result.Locale
	for _, slot := range result.Slots {
		typedSlot, slotOK := castPromptSlot(string(slot.Slot), false)
		typedSource, sourceOK := castPromptSource(slot.Source)
		if !slotOK || !sourceOK || slot.Position < 1 {
			return nil, transportError(errs.ErrUnavailable)
		}
		response.Slots = append(response.Slots, &controlplanev1.PromptSlotProvenance{
			Slot: typedSlot, Source: typedSource, Position: slot.Position})
	}
	sections := result.Sections
	if full {
		sections = result.FullSections
	}
	for _, section := range sections {
		mapped, err := castPromptSection(section, result.TemplateRef, result.TemplateDigest)
		if err != nil {
			return nil, transportError(errs.ErrUnavailable)
		}
		response.Sections = append(response.Sections, mapped)
	}
	response.ContextPin = castPromptContextPin(result.ContextPin)
	for _, dependency := range result.Dependencies {
		response.Dependencies = append(response.Dependencies, &controlplanev1.PromptTemplateDependency{
			TemplateDigest: dependency.TemplateDigest, Path: dependency.Path, Stability: dependency.Stability,
			Sensitivity: dependency.Sensitivity, TrustScope: dependency.TrustScope, SourceDigest: dependency.SourceDigest,
		})
	}
	if result.RuntimeDiff != nil {
		response.RuntimeDiff, err = castPromptRuntimeDiff(*result.RuntimeDiff)
		if err != nil {
			return nil, transportError(errs.ErrUnavailable)
		}
	}
	for _, diagnostic := range result.Diagnostics {
		response.Diagnostics = append(response.Diagnostics, castPromptDiagnostic(diagnostic))
	}
	return response, nil
}

// castPromptPreviewContext maps nil-safe protobuf preview fields and optional input data into
// domain context without treating supplied locators or version expectations as authority.
// castPromptPreviewContext переносит nil-безопасные protobuf-поля предпросмотра и необязательный
// ввод в контекст домена без признания переданных ссылок либо ожидаемых версий источником
// полномочий.
func castPromptPreviewContext(input *controlplanev1.PromptPreviewContext) query.PromptPreviewContext {
	result := query.PromptPreviewContext{AgentRef: input.GetAgentRef(), WorkflowRevisionRef: input.GetWorkflowRevisionRef(),
		WorkflowStageKey: input.GetWorkflowStageKey(), ExpectedAgentVersion: input.GetExpectedAgentVersion(), ExpectedWorkflowVersion: input.GetExpectedWorkflowVersion(), AttachmentSetRef: input.GetAttachmentSetRef(), Task: input.GetTask()}
	if input.GetInput() != nil {
		result.Input = input.GetInput().AsMap()
	}
	return result
}

// castPromptContextPin returns no protobuf pin for an absent digest and otherwise preserves the
// owner agent/workflow/runtime/environment/attachment and previous-revision dependency pins.
// castPromptContextPin не возвращает protobuf-pin при отсутствии дайджеста и иначе сохраняет pins
// зависимостей агента, workflow, runtime, окружения, вложений и предыдущей ревизии владельца.
func castPromptContextPin(pin entity.PromptContextPin) *controlplanev1.PromptContextPin {
	if pin.Digest == "" {
		return nil
	}
	return &controlplanev1.PromptContextPin{Digest: pin.Digest, AgentRef: pin.AgentRef, AgentVersion: pin.AgentVersion,
		WorkflowRef: pin.WorkflowRef, WorkflowVersion: pin.WorkflowVersion, WorkflowRevisionRef: pin.WorkflowRevisionRef, WorkflowStageKey: pin.WorkflowStageKey,
		RuntimeConfigurationRef: pin.RuntimeConfigurationRef, RuntimeConfigurationDigest: pin.RuntimeConfigurationDigest,
		EnvironmentBindingRef: pin.EnvironmentBindingRef, EnvironmentBindingVersion: pin.EnvironmentBindingVersion, EnvironmentVersionRef: pin.EnvironmentVersionRef,
		EnvironmentDigest: pin.EnvironmentDigest, AttachmentSetRef: pin.AttachmentSetRef, AttachmentManifestDigest: pin.AttachmentManifestDigest, PreviousRuntimeRevisionRef: pin.PreviousRuntimeRevisionRef}
}

// castPromptSlot maps a closed semantic slot name to protobuf, allowing unspecified only for an
// explicitly permitted empty user-section slot.
// castPromptSlot переводит закрытое имя семантического слота в protobuf, допуская unspecified
// только для явно разрешённого пустого слота пользовательской секции.
func castPromptSlot(value string, allowEmpty bool) (controlplanev1.PromptSemanticSlot, bool) {
	if value == "" && allowEmpty {
		return controlplanev1.PromptSemanticSlot_PROMPT_SEMANTIC_SLOT_UNSPECIFIED, true
	}
	number, ok := controlplanev1.PromptSemanticSlot_value["PROMPT_SEMANTIC_SLOT_"+value]
	return controlplanev1.PromptSemanticSlot(number), ok && number > 0
}

// castPromptSource maps a known nonzero platform or user-template section source to its protobuf
// enum, rejecting unknown and unspecified names.
// castPromptSource переводит известный ненулевой источник секции платформы либо пользовательского
// шаблона в protobuf enum с отказом неизвестным и неопределённым именам.
func castPromptSource(value string) (controlplanev1.PromptSectionSource, bool) {
	number, ok := controlplanev1.PromptSectionSource_value["PROMPT_SECTION_SOURCE_"+value]
	return controlplanev1.PromptSectionSource(number), ok && number > 0
}

// castPromptSection enforces separate platform and user provenance shapes, assigning base lineage
// server-side and requiring exact known extra-template kind, lowercase digest and bounded
// reference.
// castPromptSection разделяет формы происхождения платформы и пользователя, назначает базовое
// происхождение сервером и требует известный вид дополнительного шаблона, lowercase-дайджест и
// ограниченную ссылку.
func castPromptSection(section promptservice.Section, baseRef, baseDigest string) (*controlplanev1.PromptPreviewSection, error) {
	slot, slotOK := castPromptSlot(string(section.Slot), section.Source == "USER_TEMPLATE")
	source, sourceOK := castPromptSource(section.Source)
	if !slotOK || !sourceOK || section.Source == "USER_TEMPLATE" && section.Slot != "" {
		return nil, errs.ErrUnavailable
	}
	result := &controlplanev1.PromptPreviewSection{Source: source, Slot: slot, Content: section.Content}
	if section.Source == "PLATFORM" {
		if section.UserKind != "" || section.TemplateRef != "" || section.TemplateDigest != "" {
			return nil, errs.ErrUnavailable
		}
		return result, nil
	}
	kind := section.UserKind
	if kind == "" {
		if section.TemplateRef != "" || section.TemplateDigest != "" {
			return nil, errs.ErrUnavailable
		}
		kind, result.TemplateRef, result.TemplateDigest = "BASE_TEMPLATE", baseRef, baseDigest
	} else {
		if kind != "WORKFLOW_CONTEXT" && kind != "AUTOMATION_TASK" {
			return nil, errs.ErrUnavailable
		}
		decoded, err := hex.DecodeString(section.TemplateDigest)
		if err != nil || len(decoded) != 32 || strings.ToLower(section.TemplateDigest) != section.TemplateDigest || section.TemplateRef == "" || len(section.TemplateRef) > 128 {
			return nil, errs.ErrUnavailable
		}
		result.TemplateRef, result.TemplateDigest = section.TemplateRef, section.TemplateDigest
	}
	result.UserKind = controlplanev1.PromptUserSectionKind(controlplanev1.PromptUserSectionKind_value["PROMPT_USER_SECTION_KIND_"+kind])
	return result, nil
}

// castPromptDiagnostic copies safe diagnostic code, severity, message, variable and source
// position into the protobuf response without exposing raw execution errors.
// castPromptDiagnostic копирует безопасные код, severity, сообщение, переменную и позицию
// диагностики в protobuf-ответ без раскрытия исходных ошибок исполнения.
func castPromptDiagnostic(value promptservice.Diagnostic) *controlplanev1.PromptTemplateDiagnostic {
	return &controlplanev1.PromptTemplateDiagnostic{Severity: value.Severity, Code: value.Code,
		Message: value.Message, Line: value.Line, Column: value.Column, VariableName: value.VariableName}
}

// castPromptRuntimeDiff validates the domain diff before projecting closed components and fixed
// use-current-context actions with exact previous/current descriptors.
// castPromptRuntimeDiff проверяет доменный diff перед проекцией закрытых компонентов и
// фиксированных действий use current context с точными предыдущими и текущими дескрипторами.
func castPromptRuntimeDiff(value promptservice.RuntimeDiff) (*controlplanev1.PromptRuntimeDiff, error) {
	if err := promptservice.ValidateRuntimeDiff(value); err != nil {
		return nil, err
	}
	result := &controlplanev1.PromptRuntimeDiff{PreviousRevisionRef: value.PreviousRevisionRef, CurrentRevisionRef: value.CurrentRevisionRef,
		SessionRef: value.SessionRef, TurnRef: value.TurnRef, Attempt: value.Attempt, Digest: value.Digest}
	for _, change := range value.Changes {
		component, ok := controlplanev1.PromptRuntimeComponent_value["PROMPT_RUNTIME_COMPONENT_"+change.Component]
		if !ok || component == 0 {
			return nil, errs.ErrUnavailable
		}
		item := &controlplanev1.PromptRuntimeChange{Component: controlplanev1.PromptRuntimeComponent(component), Action: controlplanev1.PromptRuntimeAction_PROMPT_RUNTIME_ACTION_USE_CURRENT_CONTEXT}
		for _, descriptor := range change.Previous {
			item.Previous = append(item.Previous, &controlplanev1.PromptRuntimeDescriptor{Ref: descriptor.Ref, Version: descriptor.Version, Digest: descriptor.Digest, Value: descriptor.Value})
		}
		for _, descriptor := range change.Current {
			item.Current = append(item.Current, &controlplanev1.PromptRuntimeDescriptor{Ref: descriptor.Ref, Version: descriptor.Version, Digest: descriptor.Digest, Value: descriptor.Value})
		}
		result.Changes = append(result.Changes, item)
	}
	return result, nil
}
