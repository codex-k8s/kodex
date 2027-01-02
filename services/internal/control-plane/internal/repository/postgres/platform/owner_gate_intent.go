package platform

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// queryOwnerGateIntent embeds exact gate/root/node/invocation/delivery lineage with owner scope,
// attachment source, pinned input and package metadata. Actor-scoped legacy membership visibility
// and authority-project restriction filter reads; command authority and preview disclosure are
// checked separately.
// queryOwnerGateIntent встраивает точные gate/root/node/invocation/delivery lineage с owner scope,
// attachment source, pinned input и package metadata. Actor-scoped legacy membership visibility и
// authority-project restriction фильтруют чтение; права команды и раскрытие preview проверяются
// отдельно.
//
//go:embed sql/owner_gate_intent.sql
var queryOwnerGateIntent string

// projectGateIntent projects only an already resolved gate, first verifying stored scope. Actor
// reads hide unavailable source attachments and scoped approval values without permission; events
// never expose scoped values. It verifies canonical input digest and exact package pins. Unavailable
// revisions remain redacted, with no approval action. Consequence count must match
// decisions. Errors can leave partial view changes; this projection neither resolves a gate nor
// grants authority.
// projectGateIntent дополняет лишь уже разрешённый gate, сначала сверяя stored scope. Actor reads
// скрывают недоступные source attachments и scoped approval values без права; events не раскрывают
// scoped values. Сверяет canonical input digest и exact package pins. Недоступные ревизии остаются
// скрытыми и без одобрения. Число consequences должно совпасть с decisions.
// Ошибка допускает частичные изменения view; проекция не решает gate и не выдаёт полномочия.
func (repository *Repository) projectGateIntent(ctx context.Context, runner queryRunner, current scope, gate *entity.OwnerGate, actorScoped bool, modes ...kubernetesGatePreviewMode) error {
	if gate == nil {
		return nil
	}
	sourceVisible, err := repository.projectOwnerGateScope(ctx, runner, current, gate, actorScoped)
	if err != nil {
		return err
	}
	var integration, delivery, completesRun, textReview bool
	var scopeJSON, input, reworkJSON, reviewJSON []byte
	var inputDigest, risk, approval, definitionVersion, definitionDigest string
	var approvalScopePaths []string
	intent := &entity.IntegrationIntent{}
	var actorID any
	if current.actorID != "" {
		actorID = current.actorID
	}
	err = runner.QueryRow(ctx, queryOwnerGateIntent, current.organizationID, gate.Ref, current.role, actorID, actorScoped, current.authorityProjectID).Scan(
		&gate.SourceAttachmentSetRef, &integration, &delivery, &completesRun,
		&intent.ConnectionRef, &intent.ConnectionName, &intent.DefinitionKey, &intent.CapabilityKey, &intent.Operation,
		&intent.EffectKey, &intent.ResourceKind, &scopeJSON, &intent.ResourceScopeDigest, &input, &inputDigest, &risk, &approval,
		&definitionVersion, &definitionDigest, &approvalScopePaths, &gate.ResolutionKind, &reworkJSON, &textReview, &reviewJSON,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return errs.ErrNotFound
	}
	if err != nil {
		return errs.ErrUnavailable
	}
	if err := projectWorkflowReworkPreview(ctx, runner, current, gate, reworkJSON); err != nil {
		return err
	}
	if gate.ReworkPlan != nil && actorScoped && current.actorID != "" && len(modes) == 1 &&
		(modes[0] == kubernetesGatePreviewSummary || modes[0] == kubernetesGatePreviewDetail) {
		if err := projectWorkflowReworkNames(ctx, runner, current, gate); err != nil {
			return err
		}
	}
	if textReview {
		if integration || delivery || gate.ReworkPlan != nil || gate.ScopeKind != "PROJECT" {
			return errs.ErrUnavailable
		}
		gate.SourceAttachmentSetRef = ""
		gate.TextReview = nil
		if actorScoped && sourceVisible && reviewJSON != nil {
			review, err := decodeChatTextReview(reviewJSON)
			if err != nil {
				return err
			}
			if len(modes) != 1 || modes[0] != kubernetesGatePreviewDetail {
				review.Markdown = ""
			}
			gate.TextReview = review
		} else {
			gate.NextActions = nil
		}
		gate.DecisionConsequences = nil
		for _, decision := range gate.AllowedDecisions {
			gate.DecisionConsequences = append(gate.DecisionConsequences, entity.OwnerGateDecisionConsequence{Decision: decision, SafeSummary: "i18n:CHAT_TEXT_REVIEW_SCOPE"})
		}
		return nil
	}
	if actorScoped && gate.SourceAttachmentSetRef != "" {
		tx, ok := runner.(pgx.Tx)
		if !ok {
			return errs.ErrUnavailable
		}
		permission, target := "project.view", entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "PROJECT", ResourceRef: gate.ProjectRef}
		if gate.ScopeKind == "ORGANIZATION" {
			permission, target = "organization.view", organizationTarget(gate.OrganizationRef)
		}
		if err := repository.requireAccess(ctx, tx, current, permission, target); err != nil {
			if !errors.Is(err, errs.ErrForbidden) && !errors.Is(err, errs.ErrNotFound) {
				return err
			}
			gate.SourceAttachmentSetRef = ""
		}
	}
	if handled, err := repository.projectKubernetesChildGate(ctx, runner, current, gate, actorScoped, modes...); handled || err != nil {
		return err
	}
	gate.IntegrationIntent = nil
	if integration {
		if json.Unmarshal(scopeJSON, &intent.ResourceScope) != nil {
			return errs.ErrUnavailable
		}
		definition, definitionErr := repository.integrationPackage(ctx, runner, current.organizationID,
			intent.ConnectionRef, intent.DefinitionKey, definitionVersion, definitionDigest)
		if definitionErr != nil && !errors.Is(definitionErr, errs.ErrForbidden) {
			return definitionErr
		}
		var previewErr error
		intent.EffectPreview, previewErr = integrationGatePreview(definition, intent.CapabilityKey, intent.Operation, input, inputDigest)
		if previewErr != nil {
			return previewErr
		}
		intent.EffectPreview["risk"], intent.EffectPreview["approvalPolicy"] = risk, approval
		if approval == string(integrationpackage.ApprovalHumanScoped) {
			// Для параметризованного согласования исходные аргументы не входят
			// в событие запуска и не раскрываются тем, кто видит Gate без права решения.
			showScopeValues := false
			if actorScoped {
				tx, ok := runner.(pgx.Tx)
				if !ok {
					return errs.ErrUnavailable
				}
				accessErr := repository.requireAccess(ctx, tx, current, "gate.resolve", entity.AccessScope{
					Kind: "RESOURCE_INSTANCE", ResourceKind: "OWNER_GATE", ResourceRef: gate.Ref,
				})
				if accessErr != nil && !errors.Is(accessErr, errs.ErrNotFound) && !errors.Is(accessErr, errs.ErrForbidden) {
					return accessErr
				}
				showScopeValues = accessErr == nil
			}
			if !showScopeValues {
				intent.EffectPreview["fields"] = []any{}
				intent.EffectPreview["contentComplete"] = false
				intent.EffectPreview["approvalAvailable"] = false
			}
			if definitionErr == nil {
				capability, ok := definition.Capability(intent.CapabilityKey)
				if !ok || capability.Operation != intent.Operation {
					return errs.ErrUnavailable
				}
				if definition.Metadata.Key == integrationpackage.SSHManagedDefinitionKey {
					canonicalScopeInput, scopeInputErr := storedSSHScopeInput(input, inputDigest)
					if scopeInputErr != nil {
						return scopeInputErr
					}
					defer clear(canonicalScopeInput)
					input = canonicalScopeInput
				}
				scopePreview, scopeErr := integrationScopedGatePreview(definition.Metadata.Key, capability, input, approvalScopePaths, showScopeValues)
				if scopeErr != nil {
					return scopeErr
				}
				intent.EffectPreview["approvalScope"] = scopePreview
				intent.EffectPreview["approvalAvailable"] = intent.EffectPreview["approvalAvailable"] == true && scopePreview["valuesComplete"] == true
			}
		}
		if (intent.Operation == "ssh.compose.deploy" || intent.Operation == "application.build") && definitionErr == nil {
			if err := repository.projectSSHComposeGatePreview(ctx, runner, current, gate.Ref, intent); err != nil {
				return err
			}
		}
		if intent.DefinitionKey == integrationpackage.SSHManagedDefinitionKey || intent.DefinitionKey == integrationpackage.SSHExecuteDefinitionKey {
			if err := projectSSHGateTarget(ctx, runner, current, gate, intent, actorScoped); err != nil {
				return err
			}
		}
		gate.IntegrationIntent = intent
	}
	if len(gate.DecisionConsequences) == 0 {
		if gate.State == "OPEN" {
			completesRun, err = openOwnerGateCompletesRun(ctx, runner, current, gate.Ref, integration, delivery, completesRun)
			if err != nil {
				return err
			}
		}
		gate.DecisionConsequences = gateConsequences(gate.AllowedDecisions, integration, delivery, completesRun)
	}
	if len(gate.DecisionConsequences) != len(gate.AllowedDecisions) {
		return errs.ErrUnavailable
	}
	return nil
}

// gatePreviewFieldBytes bounds the initial display of regular strings before safe UTF-8 truncation.
// gatePreviewFieldBytes ограничивает обычные строки перед безопасным усечением UTF-8.
const gatePreviewFieldBytes = 4 << 10

// gatePreviewImportantFieldBytes retains long significant content for explicit disclosure in the decision.
// gatePreviewImportantFieldBytes сохраняет длинное существенное содержимое для раскрытия в решении.
const gatePreviewImportantFieldBytes = 64 << 10

// gatePreviewContentBytes caps regular text independently of long significant content.
// gatePreviewContentBytes ограничивает обычный текст независимо от длинного существенного содержимого.
const gatePreviewContentBytes = 16 << 10

// integrationGatePreview verifies canonical input and constructs display metadata from the exact package.
// Missing or undisplayable significant values block approval independently of optional redactions.
// integrationGatePreview сверяет канонический ввод и строит отображение по точному пакету.
// Отсутствующие существенные значения или невозможность их показа блокируют одобрение независимо от необязательных скрытий.
func integrationGatePreview(definition integrationpackage.Package, capabilityKey, operation string, raw []byte, inputDigest string) (map[string]any, error) {
	if len(raw) > 1<<20 {
		return nil, errs.ErrUnavailable
	}
	var input map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&input) != nil || input == nil {
		return nil, errs.ErrUnavailable
	}
	canonical, err := json.Marshal(input)
	if err != nil || len(canonical) > 512<<10 {
		return nil, errs.ErrUnavailable
	}
	sum := sha256.Sum256(canonical)
	if hex.EncodeToString(sum[:]) != inputDigest {
		return nil, errs.ErrUnavailable
	}
	result := map[string]any{"inputDigest": inputDigest, "inputBytes": len(canonical), "contentComplete": false, "approvalAvailable": false, "fields": []any{}}
	capability, ok := definition.Capability(capabilityKey)
	if !ok || capability.Operation != operation {
		return result, nil
	}
	result["operationLabel"], result["summary"] = capability.Name, capability.Description
	presentation, err := capability.EffectPreviewInputs(definition.Metadata)
	if err != nil {
		return result, nil
	}
	fields := []any{}
	remaining, significant := gatePreviewContentBytes, gatePreviewImportantFieldBytes
	complete, approvable := true, true
	known := make(map[string]bool, len(presentation))
	for _, field := range presentation {
		known[field.Key] = true
		value, exists := input[field.Key]
		protected := integrationpackage.ProtectedEffectPreviewKey(field.Key)
		needed := !protected && (field.Required || field.Important)
		descriptor := map[string]any{"key": field.Key, "type": field.Type, "opaque": true, "format": field.Format, "important": field.Important, "required": needed}
		if field.Label != "" {
			descriptor["label"] = field.Label
		}
		if !exists {
			if field.Required && !protected {
				complete, approvable = false, false
				descriptor["missing"] = true
				fields = append(fields, descriptor)
			}
			continue
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, errs.ErrUnavailable
		}
		descriptor["bytes"] = len(encoded)
		if !protected {
			budget := &remaining
			limit := gatePreviewFieldBytes
			if needed {
				budget, limit = &significant, gatePreviewImportantFieldBytes
			}
			projectGatePreviewField(descriptor, field, value, encoded, budget, limit)
		}
		unavailable := descriptor["opaque"] == true || descriptor["truncated"] == true
		complete = complete && !unavailable
		approvable = approvable && (!needed || !unavailable)
		fields = append(fields, descriptor)
	}
	for field := range input {
		if !known[field] {
			complete, approvable = false, false
		}
	}
	if operation == repositoryBundleOperation {
		// Для содержимого пакета необходима отдельная точная проверка манифеста.
		complete = false
	}
	result["fields"], result["contentComplete"], result["approvalAvailable"] = fields, complete, approvable
	return result, nil
}

// projectGatePreviewField renders one bounded declared value without exposing protected nested values.
// projectGatePreviewField отображает объявленное ограниченное значение, скрывая защищённые вложенные данные.
func projectGatePreviewField(descriptor map[string]any, field integrationpackage.EffectPreviewInput, value any, encoded []byte, remaining *int, fieldLimit int) {
	switch typed := value.(type) {
	case string:
		if field.Type != "STRING" {
			return
		}
		if field.Format == "STRUCTURED" {
			decoder := json.NewDecoder(strings.NewReader(typed))
			decoder.UseNumber()
			var structured any
			if !json.Valid([]byte(typed)) || decoder.Decode(&structured) != nil || !safeGatePreviewData(structured, 0) {
				return
			}
			projectStructuredGatePreviewField(descriptor, []byte(typed), remaining, fieldLimit)
			return
		}
		text := typed
		limit := min(fieldLimit, *remaining)
		if len(text) > limit {
			text = text[:limit]
			for !utf8.ValidString(text) {
				text = text[:len(text)-1]
			}
		}
		*remaining -= len(text)
		descriptor["value"], descriptor["opaque"], descriptor["truncated"] = text, false, len(text) != len(typed)
		descriptor["bytes"] = len(typed)
	case json.Number:
		if field.Type == "INTEGER" {
			number, err := typed.Int64()
			if err != nil {
				return
			}
			if number < -(1<<53-1) || number > 1<<53-1 {
				descriptor["type"], descriptor["value"] = "STRING", typed.String()
				descriptor["truncated"] = false
			} else {
				descriptor["value"] = number
			}
			descriptor["opaque"] = false
			return
		}
		if field.Type == "NUMBER" {
			descriptor["type"], descriptor["value"], descriptor["opaque"], descriptor["truncated"] = "STRING", typed.String(), false, false
		}
	case bool:
		if field.Type == "BOOLEAN" {
			descriptor["value"], descriptor["opaque"] = typed, false
		}
	case map[string]any, []any:
		if field.Format == "STRUCTURED" && safeGatePreviewData(typed, 0) {
			projectStructuredGatePreviewField(descriptor, encoded, remaining, fieldLimit)
		}
	}
}

// projectStructuredGatePreviewField keeps serialized numbers exact and formats safe structures within the display budget.
// projectStructuredGatePreviewField сохраняет точные числа и форматирует безопасные структуры в пределах бюджета отображения.
func projectStructuredGatePreviewField(descriptor map[string]any, encoded []byte, remaining *int, fieldLimit int) {
	var formatted bytes.Buffer
	if json.Indent(&formatted, encoded, "", "  ") != nil || formatted.Len() > min(fieldLimit, *remaining) {
		return
	}
	descriptor["type"], descriptor["value"], descriptor["opaque"], descriptor["truncated"] = "STRING", formatted.String(), false, false
	*remaining -= formatted.Len()
}

// safeGatePreviewData bounds structured content and rejects protected keys at any supported depth.
// safeGatePreviewData ограничивает структуру и отклоняет защищённые ключи на любой допустимой глубине.
func safeGatePreviewData(value any, depth int) bool {
	if depth > 8 {
		return false
	}
	switch typed := value.(type) {
	case map[string]any:
		if len(typed) > 64 {
			return false
		}
		for key, child := range typed {
			if integrationpackage.ProtectedEffectPreviewKey(key) || !safeGatePreviewData(child, depth+1) {
				return false
			}
		}
	case []any:
		if len(typed) > 128 {
			return false
		}
		for _, child := range typed {
			if !safeGatePreviewData(child, depth+1) {
				return false
			}
		}
	}
	return true
}

// gateConsequences maps known decisions to display-only external-effect/run-terminal flags and
// safe summaries using separate integration/delivery/completes-run context. Unknown decisions are
// skipped for caller cardinality rejection. It does not execute a transition or infer approval
// authority from the flags.
// gateConsequences сопоставляет известные decisions с отображаемыми external-effect/run-terminal
// flags и safe summaries по отдельным integration/delivery/completes-run признакам. Неизвестные
// decisions пропускаются для cardinality rejection caller. Не выполняет переход и не выводит права
// approval из flags.
func gateConsequences(decisions []string, integration, delivery, completesRun bool) []entity.OwnerGateDecisionConsequence {
	result := make([]entity.OwnerGateDecisionConsequence, 0, len(decisions))
	for _, decision := range decisions {
		consequence := entity.OwnerGateDecisionConsequence{Decision: decision}
		switch decision {
		case "APPROVE":
			consequence.ExecutesExternalEffect = integration || delivery
			consequence.TerminalForRun = completesRun && !delivery
			consequence.SafeSummary = "i18n:GATE_CONSEQUENCE_CONTINUE"
			if integration || delivery {
				consequence.SafeSummary = "i18n:GATE_CONSEQUENCE_EXTERNAL_EFFECT"
			}
		case "REJECT":
			consequence.TerminalForRun = !integration && !delivery
			consequence.SafeSummary = "i18n:GATE_CONSEQUENCE_REJECT_RUN"
			if integration || delivery {
				consequence.SafeSummary = "i18n:GATE_CONSEQUENCE_REJECT_EFFECT"
			}
		case "CANCEL":
			consequence.TerminalForRun = !integration && !delivery
			consequence.SafeSummary = "i18n:GATE_CONSEQUENCE_CANCEL_RUN"
			if integration || delivery {
				consequence.SafeSummary = "i18n:GATE_CONSEQUENCE_CANCEL_EFFECT"
			}
		case "REQUEST_CHANGES":
			consequence.SafeSummary = "i18n:GATE_CONSEQUENCE_REQUEST_CHANGES"
		default:
			continue
		}
		result = append(result, consequence)
	}
	return result
}
