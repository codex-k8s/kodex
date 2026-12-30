package httptransport

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/modelmeasurementwire"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// errRuntimeCatalogView identifies invalid runtime catalog projections without carrying raw
// upstream payloads or credential values.
// errRuntimeCatalogView обозначает неверные проекции runtime каталога без сырых upstream payload и
// значений credentials.
var errRuntimeCatalogView = errors.New("runtime catalog response is invalid")

// runtimeEffortPattern defines the bounded lowercase grammar shared by overlay enum values and
// configured reasoning effort; known-shaped text still needs catalog-specific membership checks.
// runtimeEffortPattern задаёт ограниченную грамматику нижнего регистра для overlay enum и
// выбранного reasoning effort; правильная форма ещё требует проверки по конкретному каталогу.
var runtimeEffortPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

// invalidRuntimeCatalogView wraps the runtime catalog sentinel with a caller-supplied fixed reason
// code. Callers must pass safe diagnostic categories rather than response data or upstream error
// text.
// invalidRuntimeCatalogView оборачивает sentinel runtime каталога фиксированным кодом причины от
// caller. Передаваться должны безопасные категории диагностики, а не данные ответа или текст
// upstream ошибки.
func invalidRuntimeCatalogView(reason string) error {
	return fmt.Errorf("%w: %s", errRuntimeCatalogView, reason)
}

// canonicalOverlayField preserves the owner canonical JSON field order and empty values for
// overlay schema hashing. This transport-only shape is not an editable runtime configuration.
// canonicalOverlayField сохраняет канонический порядок JSON полей владельца и пустые значения для
// хэширования overlay schema. Эта transport форма не является редактируемой runtime конфигурацией.
type canonicalOverlayField struct {
	Key           string   `json:"key"`
	ValueType     string   `json:"valueType"`
	AllowedValues []string `json:"allowedValues"`
	DefaultValue  string   `json:"defaultValue"`
	Description   string   `json:"description"`
	Completion    string   `json:"completion"`
	Hover         string   `json:"hover"`
	Minimum       int64    `json:"minimum,omitempty"`
	Maximum       int64    `json:"maximum,omitempty"`
}

// canonicalOverlaySchema forms the exact digest preimage with empty revision/digest, ordered field
// definitions and the maximum byte limit; serialization must remain compatible with the owner
// schema producer.
// canonicalOverlaySchema задаёт точный вход хэширования с пустыми revision/digest, упорядоченными
// полями и байтовым лимитом; сериализация должна совпадать с producer схемы владельца.
type canonicalOverlaySchema struct {
	Revision     string                  `json:"revision"`
	Digest       string                  `json:"digest"`
	Fields       []canonicalOverlayField `json:"fields"`
	MaximumBytes int32                   `json:"maximumBytes"`
}

// validOverlaySchema verifies the closed native preference catalog and its owner JSON digest without inventing provider guarantees.
// validOverlaySchema проверяет закрытый каталог native preferences и JSON digest владельца без выдуманных гарантий провайдера.
func validOverlaySchema(schema *cp.ConfigOverlaySchema) bool {
	if schema == nil || schema.MaximumBytes != 65536 || len(schema.Fields) < 9 || len(schema.Fields) > 10 || !validManagedDigest(schema.Digest) || schema.Revision != "cos_"+schema.Digest {
		return false
	}
	canonical := canonicalOverlaySchema{MaximumBytes: schema.MaximumBytes, Fields: []canonicalOverlayField{}}
	seen := map[string]bool{}
	for _, field := range schema.Fields {
		if field == nil || seen[field.Key] || !slices.Contains([]string{"model_reasoning_effort", runtimecontract.ModelThinkingBudgetOverlayKey, "context.auto_compaction", "context.prune", "context.window_tokens", runtimecontract.LocalWindowsInputFeature, "cache.optimization", "cache.reuse_scope", "cache.no_reuse", "cache.no_store", "cache.required"}, field.Key) || len(field.AllowedValues) > 16 || !safeOverlayText(field.Description, 512) || !safeOverlayText(field.Completion, 256) || !safeOverlayText(field.Hover, 1024) {
			return false
		}
		seen[field.Key] = true
		budget := field.Key == runtimecontract.ModelThinkingBudgetOverlayKey
		localWindow := field.Key == runtimecontract.LocalWindowsInputFeature
		integer := field.Key == "context.window_tokens" || budget || localWindow
		if localWindow {
			if field.ValueType != "integer" || len(field.AllowedValues) != 0 || field.Minimum != runtimecontract.LocalOutputLimit+1 || field.Maximum != runtimecontract.MaximumModelContextWindowTokens || field.DefaultValue != strconv.Itoa(runtimecontract.LocalFallbackWindow) {
				return false
			}
		} else if budget {
			if field.ValueType != "integer" || len(field.AllowedValues) != 0 || field.Minimum != runtimecontract.MinimumMessagesThinkingBudgetTokens ||
				field.Maximum < field.Minimum || field.Maximum > runtimecontract.MaximumMessagesThinkingBudgetTokens ||
				field.DefaultValue != strconv.FormatInt(field.Maximum, 10) {
				return false
			}
		} else if integer {
			if field.ValueType != "integer" || len(field.AllowedValues) != 0 || field.Minimum < 1 || field.Maximum < 1 || field.Maximum > 2000000 || field.Minimum > field.Maximum+1 {
				return false
			}
			if field.DefaultValue != "" && field.DefaultValue != strconv.FormatInt(field.Maximum, 10) {
				return false
			}
		} else if field.Minimum != 0 || field.Maximum != 0 || field.ValueType != "string" && field.ValueType != "boolean" || (strings.HasPrefix(field.Key, "context.") || slices.Contains([]string{"cache.no_reuse", "cache.no_store", "cache.required"}, field.Key)) != (field.ValueType == "boolean") {
			return false
		}
		values := map[string]bool{}
		for _, value := range field.AllowedValues {
			if (field.Key == "model_reasoning_effort" && !runtimeEffortPattern.MatchString(value)) || values[value] {
				return false
			}
			values[value] = true
		}
		if !integer && field.DefaultValue != "" && !values[field.DefaultValue] {
			return false
		}
		var exact []string
		switch field.Key {
		case "context.auto_compaction", "context.prune", "cache.no_reuse", "cache.no_store", "cache.required":
			exact = []string{"true", "false"}
		case "cache.optimization":
			exact = []string{"PROVIDER_DEFAULT", "NO_HINTS", "OPTIMIZE"}
		case "cache.reuse_scope":
			exact = []string{"PROJECT", "INITIATOR", "SESSION"}
		}
		if exact != nil && (!slices.Equal(field.AllowedValues, exact) || field.DefaultValue != "") {
			return false
		}
		canonical.Fields = append(canonical.Fields, canonicalOverlayField{field.Key, field.ValueType, append([]string{}, field.AllowedValues...), field.DefaultValue, field.Description, field.Completion, field.Hover, field.Minimum, field.Maximum})
	}
	budget, localWindow := seen[runtimecontract.ModelThinkingBudgetOverlayKey], seen[runtimecontract.LocalWindowsInputFeature]
	if (budget && localWindow) || (len(seen) == 10) != (budget || localWindow) {
		return false
	}
	raw, err := json.Marshal(canonical)
	if err != nil {
		return false
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]) == schema.Digest
}

// safeOverlayText allows empty UTF-8 overlay metadata within a byte bound while rejecting NUL and
// line breaks; it performs no escaping or content normalization.
// safeOverlayText допускает пустые UTF-8 метаданные overlay в байтовом лимите, отклоняя NUL и
// переводы строк; escaping и нормализация содержимого не выполняются.
func safeOverlayText(text string, maximum int) bool {
	return len(text) <= maximum && utf8.ValidString(text) && !strings.ContainsAny(text, "\x00\r\n")
}

// validOverlayDiagnostic accepts bounded source coordinates, allowlisted protected/overlay keys
// and exact known code/message pairs, keeping arbitrary TOML content out of public diagnostics.
// validOverlayDiagnostic допускает ограниченные координаты исходника, разрешённые
// protected/overlay keys и точные известные пары code/message, исключая произвольное TOML
// содержимое из публичной диагностики.
func validOverlayDiagnostic(diagnostic *cp.ConfigOverlayDiagnostic) bool {
	if diagnostic == nil || diagnostic.Line < 0 || diagnostic.Line > 65537 || diagnostic.Column < 0 || diagnostic.Column > 65537 {
		return false
	}
	if diagnostic.Key != "" && !slices.Contains([]string{"model_reasoning_effort", runtimecontract.ModelThinkingBudgetOverlayKey, "context.auto_compaction", "context.prune", "context.window_tokens", runtimecontract.LocalWindowsInputFeature, "cache.optimization", "cache.reuse_scope", "cache.no_reuse", "cache.no_store", "cache.required", "model", "model_provider", "model_providers", "api_key", "approval_policy", "sandbox_mode", "permissions", "mcp_servers", "shell_environment_policy", "cli_auth_credentials_store"}, diagnostic.Key) {
		return false
	}
	switch diagnostic.Code {
	case "CONFIG_OVERLAY_SYNTAX_INVALID":
		return diagnostic.Message == "Overlay size or encoding is invalid" || diagnostic.Message == "Overlay TOML syntax is invalid"
	case "CONFIG_OVERLAY_KEY_FORBIDDEN":
		return diagnostic.Message == "Overlay key is not allowed" || diagnostic.Message == "Overlay contains protected content"
	case "CONFIG_OVERLAY_VALUE_INVALID":
		return diagnostic.Message == "Overlay value is not allowed"
	case "CONFIG_OVERLAY_EFFORT_UNSUPPORTED":
		return diagnostic.Message == "Reasoning effort is not supported by the selected model"
	default:
		return false
	}
}

// validateRuntimeCatalogMessage checks registered runtime projection invariants before recursively
// visiting nested protobuf messages to depth 64. Map fields are deliberately skipped; the first
// failed validator rejects the message rather than filtering or repairing its contents.
// validateRuntimeCatalogMessage проверяет зарегистрированные инварианты runtime проекций перед
// рекурсивным обходом вложенных protobuf сообщений до глубины 64. Map поля намеренно пропускаются;
// первая ошибка отклоняет сообщение без фильтрации и исправления содержимого.
func validateRuntimeCatalogMessage(message protoreflect.Message, depth int) error {
	if depth > 64 {
		return invalidRuntimeCatalogView("maximum_depth")
	}
	if !validWorkflowPublicMessage(message.Interface()) {
		return invalidRuntimeCatalogView("workflow_result_contract")
	}
	switch item := message.Interface().(type) {
	case *cp.ModelMeasurement:
		if modelmeasurementwire.FromProto(item).Validate() != nil {
			return invalidRuntimeCatalogView("model_measurement")
		}
	case *cp.RunEvent:
		if item.StageTiming != nil && !validRunStageTiming(item) {
			return invalidRuntimeCatalogView("run_stage_timing")
		}
		if status := item.ModelRequestStatus; status != nil && (item.ModelMeasurement != nil || status.Started == nil || !runtimecontract.ValidModelRequestStatus(status.Phase, status.Outcome, status.Failure)) {
			return invalidRuntimeCatalogView("model_request_status")
		}
		if (item.ModelMeasurement != nil || item.ModelRequestStatus != nil) && (item.Execution == nil || item.Type != cp.RunEventType_RUN_EVENT_TYPE_TURN_PROGRESS || item.Message != nil || item.ToolCall != nil) {
			return invalidRuntimeCatalogView("model_measurement_execution")
		}
		if item.ModelCostEstimate != nil && (item.Execution == nil || item.Type != cp.RunEventType_RUN_EVENT_TYPE_TURN_COMPLETED || item.Message != nil || item.ToolCall != nil || item.ModelMeasurement != nil || !validModelCostEstimate(item.ModelCostEstimate)) {
			return invalidRuntimeCatalogView("model_cost_estimate_execution")
		}
	case *cp.Run:
		if !validRunIdentity(item) {
			return invalidRuntimeCatalogView("run_identity")
		}
	case *cp.Project:
		if !validProjectCard(item) {
			return invalidRuntimeCatalogView("project")
		}
	case *cp.Agent:
		if item == nil || item.CurrentRunRef != "" && !fileTargetRef(item.CurrentRunRef) {
			return invalidRuntimeCatalogView("agent")
		}
	case *cp.WorkflowCardSummary:
		if !validWorkflowCardSummary(item) {
			return invalidRuntimeCatalogView("workflow_card")
		}
	case *cp.ListArtifactsResponse:
		if !validCountedCatalogPage(item.GetTotal(), len(item.GetArtifacts()), item.GetPage()) {
			return invalidRuntimeCatalogView("artifact_page")
		}
		for _, artifact := range item.GetArtifacts() {
			if artifact == nil {
				return invalidRuntimeCatalogView("artifact")
			}
		}
	case *cp.ListRunsResponse:
		if !validCountedCatalogPage(item.GetTotal(), len(item.GetRuns()), item.GetPage()) {
			return invalidRuntimeCatalogView("run_page")
		}
		for _, run := range item.GetRuns() {
			if run == nil {
				return invalidRuntimeCatalogView("run")
			}
		}
	case *cp.AgentRuntimeConfigurationView:
		if !validOverlaySchema(item.OverlaySchema) {
			return invalidRuntimeCatalogView("overlay_schema")
		}
	case *cp.ProviderDefinition:
		if item.GetRegistrationSha256() != "" && (!item.GetAvailable() || !validManagedDigest(item.GetRegistrationSha256())) {
			return invalidRuntimeCatalogView("provider_registration_fingerprint")
		}
	case *cp.ProviderAccountCandidate:
		if item.SelectionMode != "" && item.SelectionMode != "MANUAL" && item.SelectionMode != "BOTH" {
			return invalidRuntimeCatalogView("provider_account_candidate")
		}
		unpinned := item.CatalogRevision == "" && item.CatalogDigest == "" && item.ProviderDefinitionKey == ""
		if !unpinned && (!validManagedDigest(item.CatalogDigest) || item.CatalogRevision != "mcat_"+item.CatalogDigest || !modelProviderKey.MatchString(item.ProviderDefinitionKey)) || item.DefaultReasoningEffort != "" && (!runtimeEffortPattern.MatchString(item.DefaultReasoningEffort) || unpinned) {
			return invalidRuntimeCatalogView("provider_account_candidate")
		}
	case *cp.ProviderAccountUsage:
		if !validProviderUsage(item) {
			return invalidRuntimeCatalogView("provider_account_usage")
		}
	case *cp.ProviderAccount:
		if item.Usage != nil && item.Usage.AccountVersion != item.Version || !validProviderAccountLifecycle(item) {
			return invalidRuntimeCatalogView("provider_account")
		}
	case *cp.Workflow:
		if !validWorkflowLaunchReadiness(item) || !validWorkflowCardSummary(item.GetCardSummary()) {
			return invalidRuntimeCatalogView("workflow")
		}
	case *cp.ConfigOverlayVersion:
		if len(item.Diagnostics) > 16 || (item.SchemaRevision != "" || item.SchemaDigest != "") && (!validManagedDigest(item.SchemaDigest) || item.SchemaRevision != "cos_"+item.SchemaDigest) {
			return invalidRuntimeCatalogView("config_overlay")
		}
		for _, diagnostic := range item.Diagnostics {
			if !validOverlayDiagnostic(diagnostic) {
				return invalidRuntimeCatalogView("config_overlay_diagnostic")
			}
		}
	}
	var invalid error
	message.Range(func(field protoreflect.FieldDescriptor, value protoreflect.Value) bool {
		if field.Message() == nil || field.IsMap() {
			return true
		}
		if field.IsList() {
			for index := 0; index < value.List().Len(); index++ {
				if err := validateRuntimeCatalogMessage(value.List().Get(index).Message(), depth+1); err != nil {
					invalid = err
					return false
				}
			}
		} else {
			invalid = validateRuntimeCatalogMessage(value.Message(), depth+1)
		}
		return invalid == nil
	})
	return invalid
}

var (
	// modelCostMeasurementRef identifies the exact terminal usage receipt without exposing owner internals.
	// modelCostMeasurementRef обозначает точную квитанцию итогового учёта без раскрытия внутренних данных владельца.
	modelCostMeasurementRef = regexp.MustCompile(`^usage_[A-Za-z0-9_-]{8,80}$`)
	// modelCostAmount bounds an exact decimal subtotal without IEEE-754 rounding.
	// modelCostAmount ограничивает точную десятичную сумму без округления IEEE-754.
	modelCostAmount = regexp.MustCompile(`^(0|[1-9][0-9]{0,20})(\.[0-9]{1,21})?$`)
	// modelCostCurrency admits only an explicit three-letter currency code.
	// modelCostCurrency допускает только явный трёхбуквенный код валюты.
	modelCostCurrency = regexp.MustCompile(`^[A-Z]{3}$`)
)

// validModelCostEstimate keeps an unknown amount distinct from an explicitly zero estimate.
// validModelCostEstimate отличает неизвестную сумму от явной нулевой оценки.
func validModelCostEstimate(estimate *cp.ModelCostEstimate) bool {
	if !modelCostMeasurementRef.MatchString(estimate.MeasurementRef) {
		return false
	}
	switch estimate.State {
	case "UNKNOWN":
		return estimate.Amount == "" && estimate.Currency == ""
	case "ESTIMATED":
		return modelCostAmount.MatchString(estimate.Amount) && modelCostCurrency.MatchString(estimate.Currency)
	default:
		return false
	}
}

// validRunStageTiming restricts both history and realtime to one clock on its exact execution delta.
// A frozen duration is only meaningful on a queued preparation, never on a running or completed turn.
// validRunStageTiming допускает для истории и потока только один срок точной дельты выполнения.
// Замороженный остаток возможен лишь у подготовки в очереди, исключая активный или завершённый ход.
func validRunStageTiming(event *cp.RunEvent) bool {
	timing, execution, node := event.StageTiming, event.Execution, event.Node
	if execution == nil || node == nil || execution.NodeRef == "" || execution.NodeRef != event.NodeRef || node.Ref != event.NodeRef ||
		node.Type != cp.RunNodeType_RUN_NODE_TYPE_AGENT_EXECUTION || node.State != event.NodeState ||
		execution.RunRef != node.RunRef || execution.TurnRef != node.TurnRef || execution.Attempt != node.Attempt ||
		event.Message != nil || event.ToolCall != nil || event.ModelMeasurement != nil || event.ModelRequestStatus != nil || event.ModelCostEstimate != nil ||
		event.IntegrationInvocationRef != nil || (timing.DeadlineAt == nil) == (timing.PausedSeconds == nil) {
		return false
	}
	if timing.DeadlineAt != nil && (timing.DeadlineAt.CheckValid() != nil || timing.DeadlineAt.AsTime().IsZero()) {
		return false
	}
	switch timing.Stage {
	case "IMAGE_PREPARATION":
		return event.Type == cp.RunEventType_RUN_EVENT_TYPE_NODE_STATE_CHANGED && node.State == cp.RunNodeState_RUN_NODE_STATE_QUEUED &&
			(timing.PausedSeconds == nil || *timing.PausedSeconds > 0 && *timing.PausedSeconds <= runtimecontract.MaximumRuntimeStageSeconds)
	case "POD_STARTUP", "TURN":
		return event.Type == cp.RunEventType_RUN_EVENT_TYPE_TURN_PROGRESS && node.State == cp.RunNodeState_RUN_NODE_STATE_RUNNING && timing.DeadlineAt != nil
	default:
		return false
	}
}
