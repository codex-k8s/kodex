package httptransport

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
	"google.golang.org/protobuf/proto"
)

// GetRuntimeEnvironmentDraft reads the exact draft through the owner query and passes it to the
// shared identity/scope/version projection writer. It neither changes draft state nor obtains
// authority from its locator.
// GetRuntimeEnvironmentDraft читает точный черновик запросом владельца и передаёт общему writer
// проверки identity/scope/version. Состояние черновика не меняется, а locator не предоставляет
// полномочий.
func (server *Server) GetRuntimeEnvironmentDraft(w http.ResponseWriter, r *http.Request, ref generated.RuntimeEnvironmentDraftRef) {
	response, err := server.control.Query.GetRuntimeEnvironmentDraft(r.Context(), &controlplanev1.GetRuntimeEnvironmentDraftRequest{DraftRef: ref})
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	writeEnvironmentDraft(w, http.StatusOK, response.GetDraft(), ref, "")
}

// CreateSystemRuntimeEnvironmentDraft requires environment ref/version presence to agree,
// validates the bounded specification and creates an organization draft under create mutation
// context. Returned scope, environment ref and expected version must match before projection.
// CreateSystemRuntimeEnvironmentDraft требует согласованного наличия environment ref/version,
// проверяет ограниченную specification и создаёт организационный черновик с create mutation
// context. Перед проекцией обязаны совпасть возвращённые scope, environment ref и expected
// version.
func (server *Server) CreateSystemRuntimeEnvironmentDraft(w http.ResponseWriter, r *http.Request, p generated.CreateSystemRuntimeEnvironmentDraftParams) {
	body, ok := decodeJSON[generated.RuntimeEnvironmentDraftCreateInput](w, r)
	if !ok {
		return
	}
	expected, valid := environmentDraftVersionInput(body.EnvironmentRef, body.ExpectedEnvironmentVersion)
	if !valid {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	specification, ok := environmentDraftSpecificationInput(w, body.Specification)
	if !ok {
		return
	}
	mutation, ok := requireMutation(w, p.IdempotencyKey, "")
	if !ok {
		return
	}
	response, err := server.control.Command.CreateOrganizationRuntimeEnvironmentDraft(r.Context(), &controlplanev1.CreateOrganizationRuntimeEnvironmentDraftRequest{Mutation: mutation, EnvironmentRef: stringValue(body.EnvironmentRef), ExpectedEnvironmentVersion: expected, Specification: specification})
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	draft := response.GetDraft()
	if draft.GetScopeKind() != controlplanev1.RuntimeResourceScopeKind_RUNTIME_RESOURCE_SCOPE_KIND_ORGANIZATION || draft.GetEnvironmentRef() != stringValue(body.EnvironmentRef) || draft.GetExpectedEnvironmentVersion() != expected {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	writeEnvironmentDraft(w, http.StatusCreated, draft, "", "")
}

// CreateRuntimeEnvironmentDraft binds project routing, validates optional
// existing-environment/version pairing and specification, then creates the owner draft. The
// response must match the requested existing environment and project; payload locators do not
// assign tenant authority.
// CreateRuntimeEnvironmentDraft связывает проектную маршрутизацию, проверяет пару
// existing-environment/version и specification, затем создаёт черновик владельца. Ответ совпадает
// с запрошенными средой и проектом; locators не назначают tenant полномочий.
func (server *Server) CreateRuntimeEnvironmentDraft(w http.ResponseWriter, r *http.Request, projectRef generated.ProjectRef, p generated.CreateRuntimeEnvironmentDraftParams) {
	r, ok := withProjectReference(w, r, projectRef)
	if !ok {
		return
	}
	body, ok := decodeJSON[generated.RuntimeEnvironmentDraftCreateInput](w, r)
	if !ok {
		return
	}
	expected, valid := environmentDraftVersionInput(body.EnvironmentRef, body.ExpectedEnvironmentVersion)
	if !valid {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	specification, ok := environmentDraftSpecificationInput(w, body.Specification)
	if !ok {
		return
	}
	mutation, ok := requireMutation(w, p.IdempotencyKey, "")
	if !ok {
		return
	}
	response, err := server.control.Command.CreateRuntimeEnvironmentDraft(r.Context(), &controlplanev1.CreateRuntimeEnvironmentDraftRequest{
		Mutation: mutation, ProjectRef: projectRef, EnvironmentRef: stringValue(body.EnvironmentRef), ExpectedEnvironmentVersion: expected, Specification: specification,
	})
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	if response.GetDraft().GetEnvironmentRef() != stringValue(body.EnvironmentRef) || response.GetDraft().GetExpectedEnvironmentVersion() != expected {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	writeEnvironmentDraft(w, http.StatusCreated, response.GetDraft(), "", projectRef)
}

// SaveRuntimeEnvironmentDraft converts a bounded draft specification and forwards it with
// mutation/version headers to the specialized save command. The response writer checks the same
// draft ref and owner state; publication is not performed.
// SaveRuntimeEnvironmentDraft преобразует ограниченную specification черновика и передаёт её с
// mutation/version заголовками отдельной команде save. Writer проверяет тот же draft ref и
// состояние владельца; публикация не выполняется.
func (server *Server) SaveRuntimeEnvironmentDraft(w http.ResponseWriter, r *http.Request, ref generated.RuntimeEnvironmentDraftRef, p generated.SaveRuntimeEnvironmentDraftParams) {
	body, ok := decodeJSON[generated.RuntimeEnvironmentDraftSpecification](w, r)
	if !ok {
		return
	}
	specification, ok := environmentDraftSpecificationInput(w, body)
	if !ok {
		return
	}
	mutation, ok := requireMutation(w, p.IdempotencyKey, p.IfMatch)
	if !ok {
		return
	}
	response, err := server.control.Command.SaveRuntimeEnvironmentDraft(r.Context(), &controlplanev1.SaveRuntimeEnvironmentDraftRequest{Mutation: mutation, DraftRef: ref, Specification: specification})
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	writeEnvironmentDraft(w, http.StatusOK, response.GetDraft(), ref, "")
}

// ValidateRuntimeEnvironmentDraft delegates owner validation of an exact draft under
// mutation/version headers and writes the validated draft projection. This may change validation
// metadata at the owner but does not publish an environment.
// ValidateRuntimeEnvironmentDraft поручает владельцу валидацию точного черновика с
// mutation/version заголовками и выдаёт проверенную проекцию. Владелец может изменить validation
// metadata, но среда не публикуется.
func (server *Server) ValidateRuntimeEnvironmentDraft(w http.ResponseWriter, r *http.Request, ref generated.RuntimeEnvironmentDraftRef, p generated.ValidateRuntimeEnvironmentDraftParams) {
	mutation, ok := requireMutation(w, p.IdempotencyKey, p.IfMatch)
	if !ok {
		return
	}
	response, err := server.control.Command.ValidateRuntimeEnvironmentDraft(r.Context(), &controlplanev1.ValidateRuntimeEnvironmentDraftRequest{Mutation: mutation, DraftRef: ref})
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	writeEnvironmentDraft(w, http.StatusOK, response.GetDraft(), ref, "")
}

// PublishRuntimeEnvironmentDraft validates a bounded unique impact selection and delegates
// publication with exact draft/plan refs. It accepts only coherent APPLIED plan, advanced
// PUBLISHED draft, matching scope and published environment revision/digest before returning their
// shared envelope.
// PublishRuntimeEnvironmentDraft проверяет ограниченный уникальный impact selection и поручает
// публикацию с точными draft/plan refs. Принимаются только согласованные APPLIED plan, продвинутый
// PUBLISHED draft, совпадающие область и опубликованные environment revision/digest до общего
// envelope.
func (server *Server) PublishRuntimeEnvironmentDraft(w http.ResponseWriter, r *http.Request, ref generated.RuntimeEnvironmentDraftRef, p generated.PublishRuntimeEnvironmentDraftParams) {
	body, ok := decodeJSON[generated.RevisionImpactPublicationInput](w, r)
	if !ok {
		return
	}
	if !fileTargetRef(ref) || !fileTargetRef(body.PlanRef) || body.SelectedItemRefs == nil || len(body.SelectedItemRefs) > 1000 {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return
	}
	seen := map[string]bool{}
	for _, item := range body.SelectedItemRefs {
		if !fileTargetRef(item) || seen[item] {
			writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
			return
		}
		seen[item] = true
	}
	mutation, ok := requireMutation(w, p.IdempotencyKey, p.IfMatch)
	if !ok {
		return
	}
	response, err := server.control.Command.PublishRuntimeEnvironmentDraft(r.Context(), &controlplanev1.PublishRuntimeEnvironmentDraftRequest{Mutation: mutation, DraftRef: ref, PlanRef: body.PlanRef, SelectedItemRefs: body.SelectedItemRefs})
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	plan, valid := revisionImpactPlanView(response.GetPlan())
	environment := response.GetEnvironment()
	draft := response.GetDraft()
	if !validRuntimeResourceScope(runtimeResourceScopeKind(environment.GetScopeKind().String()), environment.GetOrganizationRef(), environment.GetProjectRef()) || environment.GetScopeKind() != draft.GetScopeKind() || environment.GetOrganizationRef() != draft.GetOrganizationRef() {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	if !valid || plan.Ref != body.PlanRef || plan.DraftRef != ref || plan.DraftVersion != mutation.GetExpectedVersion() || draft.GetVersion() != plan.DraftVersion+1 || plan.State != "APPLIED" || plan.Version != 2 ||
		int64(len(body.SelectedItemRefs)) > plan.Total || plan.SourceRef != nil && *plan.SourceRef != environment.GetRef() ||
		!fileTargetRef(environment.GetRef()) || !validManagedVersion(environment.GetVersion()) || environment.GetRef() != draft.GetPublishedEnvironmentRef() || draft.GetState() != "PUBLISHED" ||
		!validManagedVersion(environment.GetCurrentVersion().GetVersion()) || !validManagedVersion(environment.GetCurrentVersion().GetRevision()) ||
		stringValue(plan.PublishedRevisionRef) != environment.GetCurrentVersion().GetRef() || plan.TargetDigest != draft.GetValidationDigest() || plan.TargetDigest != environment.GetCurrentVersion().GetDigest() || environment.GetProjectRef() != draft.GetProjectRef() {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	value, err := messageMap(environment)
	if err != nil {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	writeEnvironmentDraftResult(w, http.StatusOK, draft, ref, "", map[string]any{"environment": value, "plan": plan})
}

// DiscardRuntimeEnvironmentDraft delegates discarding an exact draft under mutation/version
// headers and validates the returned draft through the common writer. It performs no local
// environment deletion or implicit retry.
// DiscardRuntimeEnvironmentDraft поручает отбросить точный черновик с mutation/version заголовками
// и проверяет результат общим writer. Локальное удаление среды и неявный повтор не выполняются.
func (server *Server) DiscardRuntimeEnvironmentDraft(w http.ResponseWriter, r *http.Request, ref generated.RuntimeEnvironmentDraftRef, p generated.DiscardRuntimeEnvironmentDraftParams) {
	mutation, ok := requireMutation(w, p.IdempotencyKey, p.IfMatch)
	if !ok {
		return
	}
	response, err := server.control.Command.DiscardRuntimeEnvironmentDraft(r.Context(), &controlplanev1.DiscardRuntimeEnvironmentDraftRequest{Mutation: mutation, DraftRef: ref})
	if err != nil {
		writeRPCProblem(w, err)
		return
	}
	writeEnvironmentDraft(w, http.StatusOK, response.GetDraft(), ref, "")
}

// environmentDraftVersionInput checks only optional reference/version presence, zero and safe
// JSON-integer bounds. It reads the version value first, keeps nil/nil as zero and requires
// a nonempty present reference with a positive present version. Text is not normalized or
// syntax-validated here, and the returned locator/version neither assigns nor proves authority.
// environmentDraftVersionInput проверяет только наличие пары reference/version, ноль и предел
// безопасного JSON-числа. Сначала читается версия; nil/nil остаётся нулём, а заданная пара требует
// непустой reference и положительной версии. Текст здесь не нормализуется и не проверяется по
// синтаксису; возвращённые locator/version не назначают и не доказывают полномочий.
func environmentDraftVersionInput(ref *string, version *int64) (int64, bool) {
	expected := int64(0)
	if version != nil {
		expected = *version
	}
	if (ref == nil) != (version == nil) || expected < 0 || expected > maximumSafeJSONInteger || ref != nil && (stringValue(ref) == "" || expected < 1) {
		return expected, false
	}
	return expected, true
}

// environmentDraftSpecificationInput bounds serialized input and values/tools/secret-binding
// counts, maps secret refs without reading their values and validates optional policy input. Owner
// domain validation remains responsible for the specification semantics.
// environmentDraftSpecificationInput ограничивает сериализованный вход и число values/tools/secret
// bindings, преобразует refs секретов без чтения значений и проверяет optional policy input.
// Предметная семантика specification остаётся у доменной проверки владельца.
func environmentDraftSpecificationInput(w http.ResponseWriter, input generated.RuntimeEnvironmentDraftSpecification) (*controlplanev1.RuntimeEnvironmentDraftSpecification, bool) {
	raw, err := json.Marshal(input)
	if err != nil || len(raw) > 256<<10 || len(input.Tools) > 128 || len(input.Values) > 128 || len(input.SecretBindings) > 128 {
		writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
		return nil, false
	}
	bindings, ok := runtimeSecretBindings(w, input.SecretBindings)
	if !ok {
		return nil, false
	}
	result := &controlplanev1.RuntimeEnvironmentDraftSpecification{Name: input.Name, Description: input.Description, ImageArtifactRef: input.ImageArtifactRef,
		Values: runtimeEnvironmentValues(input.Values), SecretBindings: bindings, Tools: runtimeEnvironmentTools(input.Tools)}
	if input.Policy != nil {
		policy, valid := runtimeEnvironmentPolicyInput(*input.Policy)
		if !valid {
			writeLocalProblem(w, http.StatusBadRequest, "INVALID_REQUEST", false)
			return nil, false
		}
		result.Policy = policy
	}
	return result, true
}

// writeEnvironmentDraft routes the owner draft to the shared validated result writer without an
// additional envelope, preserving caller-selected status and optional identity/project
// constraints.
// writeEnvironmentDraft направляет черновик владельца общему writer проверенного результата без
// дополнительного envelope, сохраняя выбранный caller статус и необязательные ограничения
// identity/project.
func writeEnvironmentDraft(w http.ResponseWriter, statusCode int, input *controlplanev1.RuntimeEnvironmentDraft, ref, project string) {
	writeEnvironmentDraftResult(w, statusCode, input, ref, project, nil)
}

// writeEnvironmentDraftResult validates draft scope/state/version/base pins, collection bounds and
// optional policy before building public arrays and optional fields. It emits the draft ETag and
// either a direct draft or supplied envelope; one invalid element prevents output.
// writeEnvironmentDraftResult проверяет draft scope/state/version/base pins, лимиты коллекций и
// optional policy до сборки публичных массивов и optional полей. Выдаётся draft ETag и прямой
// черновик либо переданный envelope; один неверный элемент предотвращает выдачу.
func writeEnvironmentDraftResult(w http.ResponseWriter, statusCode int, input *controlplanev1.RuntimeEnvironmentDraft, ref, project string, envelope map[string]any) {
	if input == nil || input.GetSpecification() == nil || input.GetRef() == "" || !validRuntimeResourceScope(runtimeResourceScopeKind(input.GetScopeKind().String()), input.GetOrganizationRef(), input.GetProjectRef()) ||
		ref != "" && input.GetRef() != ref || project != "" && input.GetProjectRef() != project ||
		input.GetVersion() < 1 || input.GetVersion() > maximumSafeJSONInteger || input.GetExpectedEnvironmentVersion() < 0 ||
		input.GetExpectedEnvironmentVersion() > maximumSafeJSONInteger || len(input.GetDiagnostics()) > 64 {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	switch input.GetState() {
	case "DRAFT", "VALID", "INVALID", "PUBLISHED", "DISCARDED":
	default:
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	if input.GetValidationDigest() != "" && !validManagedDigest(input.GetValidationDigest()) ||
		(input.GetState() == "VALID" || input.GetState() == "PUBLISHED") && !validManagedDigest(input.GetValidationDigest()) ||
		input.GetState() == "PUBLISHED" && input.GetPublishedEnvironmentRef() == "" ||
		(input.GetEnvironmentRef() == "") != (input.GetExpectedEnvironmentVersion() == 0) {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	spec := input.GetSpecification()
	if input.GetBaseRevision() < 0 || input.GetBaseRevision() > maximumSafeJSONInteger ||
		(input.GetBaseVersionRef() == "") != (input.GetBaseRevision() == 0) ||
		input.GetBaseVersionRef() != "" && (!opaqueHTTPReference.MatchString(input.GetBaseVersionRef()) || input.GetEnvironmentRef() == "") ||
		input.GetSavedAt() != nil && input.GetSavedAt().CheckValid() != nil {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	if len(spec.GetValues()) > 128 || len(spec.GetSecretBindings()) > 128 || len(spec.GetTools()) > 128 {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	result := generated.RuntimeEnvironmentDraft{
		ScopeKind: runtimeResourceScopeKind(input.GetScopeKind().String()), OrganizationRef: input.GetOrganizationRef(),
		Ref: input.GetRef(), Version: input.GetVersion(), ProjectRef: input.GetProjectRef(), ExpectedEnvironmentVersion: input.GetExpectedEnvironmentVersion(),
		State: generated.RuntimeEnvironmentDraftState(input.GetState()), Diagnostics: append([]string{}, input.GetDiagnostics()...),
		Specification: generated.RuntimeEnvironmentDraftSpecification{Name: spec.GetName(), Description: spec.GetDescription(), ImageArtifactRef: spec.GetImageArtifactRef(),
			Values: []generated.RuntimeEnvironmentValue{}, SecretBindings: []generated.RuntimeSecretBinding{}, Tools: []generated.RuntimeEnvironmentTool{}},
	}
	for _, value := range spec.GetValues() {
		if value == nil {
			writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
			return
		}
		result.Specification.Values = append(result.Specification.Values, generated.RuntimeEnvironmentValue{Name: value.GetName(), Value: value.GetValue()})
	}
	for _, binding := range spec.GetSecretBindings() {
		if binding == nil || binding.GetRevision() < 0 || binding.GetRevision() > maximumSafeJSONInteger {
			writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
			return
		}
		revision := binding.GetRevision()
		result.Specification.SecretBindings = append(result.Specification.SecretBindings, generated.RuntimeSecretBinding{Name: binding.GetName(), SecretRef: binding.GetSecretRef(), Revision: &revision})
	}
	for _, tool := range spec.GetTools() {
		if tool == nil {
			writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
			return
		}
		result.Specification.Tools = append(result.Specification.Tools, generated.RuntimeEnvironmentTool{Name: tool.GetName(), Command: tool.GetCommand(), Description: tool.GetDescription(), UsageHint: tool.GetUsageHint()})
	}
	policy, ok := environmentDraftPolicyView(spec.GetPolicy())
	if !ok {
		writeLocalProblem(w, http.StatusBadGateway, "INVALID_UPSTREAM_RESPONSE", false)
		return
	}
	result.Specification.Policy = policy
	if value := input.GetEnvironmentRef(); value != "" {
		result.EnvironmentRef = &value
	}
	if value := input.GetBaseVersionRef(); value != "" {
		result.BaseVersionRef = &value
		revision := input.GetBaseRevision()
		result.BaseRevision = &revision
	}
	if value := input.GetSavedAt(); value != nil {
		savedAt := value.AsTime()
		result.SavedAt = &savedAt
	}
	if value := input.GetValidationDigest(); value != "" {
		result.ValidationDigest = &value
	}
	if value := input.GetPublishedEnvironmentRef(); value != "" {
		result.PublishedEnvironmentRef = &value
	}
	w.Header().Set("ETag", "\""+strconv.FormatInt(input.GetVersion(), 10)+"\"")
	if envelope != nil {
		envelope["draft"] = result
		writeJSON(w, statusCode, envelope)
		return
	}
	writeJSON(w, statusCode, result)
}

// environmentDraftPolicyView maps absent or owner-zero default policy to nil, otherwise checks
// resource ranges, ephemeral volume kinds and three allowlisted network entries before public
// conversion. Web policy fields are projected without replacing the owner domain validation or
// creating workload access.
// environmentDraftPolicyView преобразует отсутствующую либо нулевую default policy владельца в
// nil, иначе проверяет диапазоны ресурсов, виды ephemeral volumes и три записи из разрешённого
// набора сети перед конвертацией. Web policy проецируется без подмены доменной проверки владельца
// и без выдачи доступа workload.
func environmentDraftPolicyView(input *controlplanev1.RuntimeEnvironmentPolicyInput) (*generated.RuntimeEnvironmentPolicyInput, bool) {
	if input == nil {
		return nil, true
	}
	resources := input.GetResources()
	if resources == nil {
		return nil, false
	}
	if overrides := input.GetResourceOverrides(); overrides != nil && (!proto.Equal(overrides.GetWorkspacePackages(), resources.GetWorkspacePackages()) || !proto.Equal(overrides.GetWorkspacePermissions(), resources.GetWorkspacePermissions())) {
		return nil, false
	}
	// Отсутствующая policy в сохранённом черновике пока возвращается владельцем как нулевая структура.
	if !input.GetManagedWorkspace() && proto.Equal(resources, &controlplanev1.RuntimeResourcePolicy{}) && len(input.GetVolumes()) == 0 && len(input.GetNetworkDestinations()) == 0 &&
		(input.GetKubernetesAccess() == controlplanev1.RuntimeKubernetesAccessKind_RUNTIME_KUBERNETES_ACCESS_KIND_NONE || input.GetKubernetesAccess() == controlplanev1.RuntimeKubernetesAccessKind_RUNTIME_KUBERNETES_ACCESS_KIND_UNSPECIFIED) {
		return nil, true
	}
	if resources.GetCpuRequestMilli() < 100 || resources.GetCpuRequestMilli() > 8000 || resources.GetCpuLimitMilli() < 100 || resources.GetCpuLimitMilli() > 16000 ||
		resources.GetMemoryRequestMib() < 128 || resources.GetMemoryRequestMib() > 32768 || resources.GetMemoryLimitMib() < 128 || resources.GetMemoryLimitMib() > 65536 ||
		resources.GetEphemeralStorageRequestMib() < 256 || resources.GetEphemeralStorageRequestMib() > 20480 || resources.GetEphemeralStorageLimitMib() < 256 || resources.GetEphemeralStorageLimitMib() > 102400 ||
		len(input.GetVolumes()) > 16 || len(input.GetNetworkDestinations()) != 3 {
		return nil, false
	}
	managedWorkspace := input.GetManagedWorkspace()
	result := &generated.RuntimeEnvironmentPolicyInput{ManagedWorkspace: &managedWorkspace, Resources: generated.RuntimeResourcePolicyInput{
		ImagePreparationSeconds: resources.ImagePreparationSeconds, PodStartupSeconds: resources.PodStartupSeconds, TurnSeconds: resources.TurnSeconds,
		ImagePullSeconds:       resources.ImagePullSeconds,
		WorkspaceInitSeconds:   resources.WorkspaceInitSeconds,
		ModelRequestSeconds:    resources.ModelRequestSeconds,
		ModelFirstDeltaSeconds: resources.ModelFirstDeltaSeconds,
		ModelIdleSeconds:       resources.ModelIdleSeconds,
		ToolSeconds:            resources.ToolSeconds,
		CommandSeconds:         resources.CommandSeconds,
		StopSeconds:            resources.StopSeconds,
		CheckpointSeconds:      resources.CheckpointSeconds,
		ResultTransferSeconds:  resources.ResultTransferSeconds,
		TerminalReportSeconds:  resources.TerminalReportSeconds,
		CpuRequestMilli:        &resources.CpuRequestMilli, CpuLimitMilli: &resources.CpuLimitMilli, MemoryRequestMib: &resources.MemoryRequestMib, MemoryLimitMib: &resources.MemoryLimitMib,
		EphemeralStorageRequestMib: &resources.EphemeralStorageRequestMib, EphemeralStorageLimitMib: &resources.EphemeralStorageLimitMib,
	}, Volumes: []generated.RuntimeVolumeInput{}, NetworkDestinations: []generated.RuntimeNetworkDestination{},
		WebAccess: generated.RuntimeWebAccess{Mode: generated.RuntimeWebAccessMode("NONE"), Rules: []generated.RuntimeWebAccessRule{}}}
	if overrides := input.GetResourceOverrides(); overrides != nil {
		result.Resources = generated.RuntimeResourcePolicyInput{
			ImagePreparationSeconds: overrides.ImagePreparationSeconds, PodStartupSeconds: overrides.PodStartupSeconds, TurnSeconds: overrides.TurnSeconds,
			ImagePullSeconds:       overrides.ImagePullSeconds,
			WorkspaceInitSeconds:   overrides.WorkspaceInitSeconds,
			ModelRequestSeconds:    overrides.ModelRequestSeconds,
			ModelFirstDeltaSeconds: overrides.ModelFirstDeltaSeconds,
			ModelIdleSeconds:       overrides.ModelIdleSeconds,
			ToolSeconds:            overrides.ToolSeconds,
			CommandSeconds:         overrides.CommandSeconds,
			StopSeconds:            overrides.StopSeconds,
			CheckpointSeconds:      overrides.CheckpointSeconds,
			ResultTransferSeconds:  overrides.ResultTransferSeconds,
			TerminalReportSeconds:  overrides.TerminalReportSeconds,
			CpuRequestMilli:        overrides.CpuRequestMilli, CpuLimitMilli: overrides.CpuLimitMilli,
			MemoryRequestMib: overrides.MemoryRequestMib, MemoryLimitMib: overrides.MemoryLimitMib,
			EphemeralStorageRequestMib: overrides.EphemeralStorageRequestMib, EphemeralStorageLimitMib: overrides.EphemeralStorageLimitMib,
		}
	}
	if p := resources.GetWorkspacePackages(); p != nil {
		policy := runtimecontract.RuntimeWorkspacePackages{Mode: p.Mode, PythonIndexURL: p.PythonIndexUrl, NodeRegistryURL: p.NodeRegistryUrl, ArtifactDomains: append([]string(nil), p.ArtifactDomains...)}
		if !managedWorkspace || !policy.Valid() {
			return nil, false
		}
		result.Resources.WorkspacePackages = &generated.RuntimeWorkspacePackages{Mode: generated.RuntimeWorkspacePackagesMode(p.Mode)}
		if policy.PythonIndexURL != "" {
			result.Resources.WorkspacePackages.PythonIndexUrl = &policy.PythonIndexURL
		}
		if policy.NodeRegistryURL != "" {
			result.Resources.WorkspacePackages.NodeRegistryUrl = &policy.NodeRegistryURL
		}
		if len(policy.ArtifactDomains) > 0 {
			result.Resources.WorkspacePackages.ArtifactDomains = &policy.ArtifactDomains
		}
	}
	if p := resources.GetWorkspacePermissions(); p != nil {
		if !managedWorkspace || p.Read == nil || p.Create == nil || p.Update == nil || p.Remove == nil || p.PublishFiles == nil || p.PublishFolders == nil {
			return nil, false
		}
		result.Resources.WorkspacePermissions = &generated.RuntimeWorkspacePermissions{Read: p.GetRead(), Create: p.GetCreate(), Update: p.GetUpdate(), Remove: p.GetRemove(), PublishFiles: p.GetPublishFiles(), PublishFolders: p.GetPublishFolders()}
	}
	if commands := resources.GetWorkspaceCommands(); commands != nil {
		policy := runtimecontract.RuntimeWorkspaceCommands{Mode: commands.GetMode(), DeniedCommands: append([]string(nil), commands.GetDeniedCommands()...)}
		if !managedWorkspace || !policy.Valid() {
			return nil, false
		}
		result.Resources.WorkspaceCommands = &generated.RuntimeWorkspaceCommands{Mode: generated.RuntimeWorkspaceCommandsMode(policy.Mode)}
		if len(policy.DeniedCommands) != 0 {
			result.Resources.WorkspaceCommands.DeniedCommands = &policy.DeniedCommands
		}
	}
	if limits := resources.GetWorkspaceLimits(); limits != nil {
		result.Resources.WorkspaceLimits = &generated.RuntimeWorkspaceLimits{MaxBytes: limits.MaxBytes, MaxFiles: limits.MaxFiles}
		if limits.ResultExtensions != "" {
			result.Resources.WorkspaceLimits.ResultExtensions = &limits.ResultExtensions
		}
		if limits.ResultTotalBytes != 0 {
			result.Resources.WorkspaceLimits.ResultTotalBytes = &limits.ResultTotalBytes
		}
		if limits.ResultFileBytes != 0 {
			result.Resources.WorkspaceLimits.ResultFileBytes = &limits.ResultFileBytes
		}
		if limits.ResultCount != 0 {
			result.Resources.WorkspaceLimits.ResultCount = &limits.ResultCount
		}
	}
	switch input.GetKubernetesAccess() {
	case controlplanev1.RuntimeKubernetesAccessKind_RUNTIME_KUBERNETES_ACCESS_KIND_NONE:
		result.KubernetesAccess = generated.RuntimeKubernetesAccessKind(strings.TrimPrefix(input.GetKubernetesAccess().String(), "RUNTIME_KUBERNETES_ACCESS_KIND_"))
	default:
		return nil, false
	}
	for _, volume := range input.GetVolumes() {
		if volume == nil || (volume.GetKind() != controlplanev1.RuntimeVolumeKind_RUNTIME_VOLUME_KIND_EPHEMERAL_DISK && volume.GetKind() != controlplanev1.RuntimeVolumeKind_RUNTIME_VOLUME_KIND_EPHEMERAL_MEMORY) {
			return nil, false
		}
		result.Volumes = append(result.Volumes, generated.RuntimeVolumeInput{Name: volume.GetName(), Kind: generated.RuntimeVolumeKind(strings.TrimPrefix(volume.GetKind().String(), "RUNTIME_VOLUME_KIND_")), SizeMib: volume.GetSizeMib()})
	}
	for _, destination := range input.GetNetworkDestinations() {
		switch destination {
		case controlplanev1.RuntimeNetworkDestination_RUNTIME_NETWORK_DESTINATION_DNS, controlplanev1.RuntimeNetworkDestination_RUNTIME_NETWORK_DESTINATION_RUNTIME_CALLBACK,
			controlplanev1.RuntimeNetworkDestination_RUNTIME_NETWORK_DESTINATION_PROVIDER_PROXY:
			result.NetworkDestinations = append(result.NetworkDestinations, generated.RuntimeNetworkDestination(strings.TrimPrefix(destination.String(), "RUNTIME_NETWORK_DESTINATION_")))
		default:
			return nil, false
		}
	}
	if webAccess := input.GetWebAccess(); webAccess != nil {
		mode := strings.TrimPrefix(webAccess.GetMode().String(), "RUNTIME_WEB_ACCESS_MODE_")
		if mode == "UNSPECIFIED" {
			mode = "NONE"
		}
		if len(webAccess.GetExcludedDomains()) > 0 {
			denied := append([]string(nil), webAccess.GetExcludedDomains()...)
			result.WebAccess.ExcludedDomains = &denied
		}
		result.WebAccess.Mode = generated.RuntimeWebAccessMode(mode)
		if !result.WebAccess.Mode.Valid() {
			return nil, false
		}
		for _, rule := range webAccess.GetRules() {
			methods := make([]generated.RuntimeWebAccessRuleHttpMethods, 0, len(rule.GetHttpMethods()))
			for _, method := range rule.GetHttpMethods() {
				methods = append(methods, generated.RuntimeWebAccessRuleHttpMethods(method))
			}
			result.WebAccess.Rules = append(result.WebAccess.Rules, generated.RuntimeWebAccessRule{
				DomainPattern: rule.GetDomainPattern(), Protocol: generated.RuntimeWebAccessRuleProtocol(rule.GetProtocol()), Port: generated.RuntimeWebAccessRulePort(rule.GetPort()), HttpMethods: methods,
			})
		}
	}
	return result, true
}
