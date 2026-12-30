package callback

import (
	"errors"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// maximumAssistantDiscoveredSchemas caps explicitly expanded operation schemas per
// catalog request at four; the complete type index remains separately available.
// maximumAssistantDiscoveredSchemas ограничивает раскрытие схем в одном catalog
// request четырьмя; полный индекс типов возвращается отдельно.
const maximumAssistantDiscoveredSchemas = 4

// maximumAssistantCatalogAgents caps one locally sorted delegation-target page
// at twenty entries; it is not an execution concurrency or owner eligibility limit.
// maximumAssistantCatalogAgents ограничивает страницу отсортированных delegation
// targets двадцатью; это не лимит запусков и не правило owner eligibility.
const maximumAssistantCatalogAgents = 20

// configurationCatalogBaseDescription supplies compact discovery guidance,
// distinguishing a fresh catalog from the turn-pinned execution snapshot.
// configurationCatalogBaseDescription задаёт краткую подсказку discovery,
// отделяя свежий каталог от execution snapshot, закреплённого за ходом.
const configurationCatalogBaseDescription = "Discover refs/schemas; omit operation_types for index. No mixed selectors; MODELS needs account_ref. Fresh catalog; execution_snapshot turn-pinned."

// configurationCatalogContextGuidance explains which exact resource reads may
// use eligible refs and when a new native-route context is required; it grants no access.
// configurationCatalogContextGuidance поясняет точные eligible resource reads
// и необходимость нового native-route context, не выдавая доступ.
const configurationCatalogContextGuidance = "Full instructions and change plans require the current server-owned context. Safe AGENT_RUNTIME_CONFIGURATION and WORKFLOW_METADATA reads use exact eligible refs resolved by find_platform_resources; never guess refs or broaden authority. Historical plans do not replace current published workflow metadata. If a full context-bound read is absent from inputSchema, ask the owner to open its matching native resource route and submit a new turn."

// configurationCatalogPageGuidance instructs byte-offset traversal of pinned
// configuration text through EOF, with a digest on continuation and bounded pages.
// configurationCatalogPageGuidance задаёт обход configuration text по byte offset
// до EOF, с закреплением digest при продолжении и ограничением страницы.
const configurationCatalogPageGuidance = "Use assistant_configuration_catalog with its required kind, assistant_ref, entity_kind and entity_ref. Read configuration_page.text from configuration_offset_bytes=0 via next_offset_bytes to eof=true; pin configuration_sha256 on continuation, maximum_bytes 4..16384."

// configurationCatalogDescription advertises only locally available read kinds,
// adds paginated full-read guidance and distinguishes safe runtime/workflow metadata
// from instructions, draft state and running immutable revisions. It performs no owner read.
// configurationCatalogDescription перечисляет локально доступные read kinds,
// добавляет правила постраничного чтения и отделяет безопасные runtime/workflow
// metadata от instructions, draft и running revisions; owner read здесь не выполняется.
func configurationCatalogDescription(input runtimecontract.RunnerInput) string {
	description := configurationCatalogBaseDescription
	reads := []string{}
	if assistantWorkflowConfigurationAvailable(input) {
		reads = append(reads, "WORKFLOW_CONFIGURATION")
	}
	if assistantAgentConfigurationAvailable(input) {
		reads = append(reads, "AGENT_CONFIGURATION")
	}
	if assistantAgentRuntimeConfigurationAvailable(input) {
		reads = append(reads, "AGENT_RUNTIME_CONFIGURATION")
	}
	if assistantWorkflowMetadataAvailable(input) {
		reads = append(reads, "WORKFLOW_METADATA")
	}
	if len(reads) > 0 {
		description += " Available resource reads: " + strings.Join(reads, ", ") + ". " + configurationCatalogPageGuidance
	}
	if assistantAgentRuntimeConfigurationAvailable(input) {
		description += " AGENT_RUNTIME_CONFIGURATION reads a resolved eligible project agent without opening its card: current model, CPU/memory policy, bound ENV/image, configured tool names and verified image inventory; no environment values, secrets or instructions."
	}
	if assistantWorkflowMetadataAvailable(input) {
		description += " WORKFLOW_METADATA reads a resolved eligible workflow published revision, ordered stages, dependencies and human gates without opening its card; no draft, instructions, grants or input defaults. It describes configuration, not a running workflow immutable revision."
	}
	return description + " " + configurationCatalogContextGuidance
}

// configurationCatalogTool constructs closed discovery input and a bounded output
// description from the runner snapshot. Schema advertisement is not validation of
// current owner authority or execution of the advertised resource reads.
// configurationCatalogTool строит закрытый discovery input и ограниченное описание
// output из runner snapshot. Публикация схемы не проверяет текущую owner authority
// и не исполняет перечисленные resource reads.
func configurationCatalogTool(input runtimecontract.RunnerInput) map[string]any {
	return map[string]any{
		"name":        "get_configuration_catalog",
		"description": configurationCatalogDescription(input),
		"inputSchema": objectSchema(nil, map[string]any{
			"operation_types": map[string]any{"type": "array", "maxItems": maximumAssistantDiscoveredSchemas,
				"uniqueItems": true, "items": map[string]any{"type": "string", "enum": assistantOperationTypes(input)}},
			"agent_query":                     stringSchema(0, 80),
			"agent_offset":                    map[string]any{"type": "integer", "minimum": 0, "maximum": 128},
			"definition_query":                stringSchema(0, 80),
			"definition_offset":               map[string]any{"type": "integer", "minimum": 0, "maximum": 10000},
			"assistant_configuration_catalog": assistantConfigurationCatalogInputSchema(input),
		}),
		"outputSchema": objectSchema([]string{"current_project_ref", "agents"}, map[string]any{
			"current_project_ref": map[string]any{"type": "string"}, "agents": map[string]any{"type": "array", "maxItems": maximumAssistantCatalogAgents, "items": map[string]any{"type": "object"}},
			"agent_total":                     map[string]any{"type": "integer", "minimum": 0},
			"agent_next_offset":               map[string]any{"type": "integer", "minimum": 0},
			"context":                         map[string]any{"type": "object"},
			"current_runtime":                 assistantCurrentRuntimeSchema(),
			"operation_types":                 map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"operation_schemas":               map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
			"integration_definitions":         map[string]any{"type": "array", "maxItems": 10, "items": map[string]any{"type": "object"}},
			"definition_next_offset":          map[string]any{"type": "integer", "minimum": 0},
			"assistant_configuration_catalog": map[string]any{"type": "object", "maxProperties": 10},
		}),
	}
}

// assistantMetadataTool describes a bounded conversation-title proposal and its
// owner revision receipt; accepting or preserving a user-edited title belongs to CP.
// assistantMetadataTool описывает ограниченное предложение названия диалога
// и owner revision receipt; принятие и защита пользовательского названия принадлежат CP.
func assistantMetadataTool() map[string]any {
	return map[string]any{
		"name": "propose_assistant_metadata", "description": "Propose a concise conversation title. The control-plane owns the accepted title and never overwrites a user-edited title.",
		"inputSchema": objectSchema([]string{"title"}, map[string]any{"title": stringSchema(1, 160)}),
		"outputSchema": objectSchema([]string{"ok", "conversation_ref", "title_revision"}, map[string]any{
			"ok": map[string]any{"type": "boolean"}, "conversation_ref": opaqueRefSchema(), "title_revision": map[string]any{"type": "integer", "minimum": 1},
		}),
	}
}

// runMetadataTool describes bounded title/activity proposals and safe-content
// guidance; constructing this schema neither updates a run nor sanitizes payloads.
// runMetadataTool описывает ограниченные предложения title/activity и правила
// безопасного содержимого; создание схемы не меняет запуск и не очищает payload.
func runMetadataTool() map[string]any {
	return map[string]any{
		"name": "propose_run_metadata", "description": "Propose a concise server-owned Run title and bounded current activity summary. Do not include secrets, raw tool output, or user payloads.",
		"inputSchema": objectSchema([]string{"title", "activity_summary"}, map[string]any{
			"title": stringSchema(0, 240), "activity_summary": stringSchema(0, 500),
		}),
		"outputSchema": objectSchema([]string{"ok", "run_ref"}, map[string]any{"ok": map[string]any{"type": "boolean"}, "run_ref": opaqueRefSchema()}),
	}
}

// configurationCatalog rejects non-assistants, unknown keys and invalid selections,
// then returns snapshot-derived types and at most four selected schemas in registry
// order. It sorts a copied target slice by name/ref, applies case-folded filtering
// and pages twenty entries, retaining full descriptions only for the current agent.
// Context and runtime metadata are projections, not fresh owner authority checks.
// configurationCatalog отвергает не-помощников, лишние keys и неверный selection,
// затем выдаёт snapshot types и до четырёх выбранных схем в порядке реестра.
// Копия targets сортируется по name/ref, фильтруется без учёта регистра и делится
// по двадцать; полные описания доступны лишь текущему agent. Context/runtime
// metadata — проекции, а не свежая проверка owner authority.
func configurationCatalog(input runtimecontract.RunnerInput, arguments map[string]any) (any, error) {
	if !input.IsAssistant() {
		return nil, errors.New("configuration catalog is not available")
	}
	if !onlyKeys(arguments, "operation_types", "agent_query", "agent_offset", "definition_query", "definition_offset", "assistant_configuration_catalog") {
		return nil, invalidAssistantCatalogInput(assistantCatalogShapeInvalid)
	}
	agentQuery := ""
	if raw, supplied := arguments["agent_query"]; supplied {
		query, ok := raw.(string)
		if !ok || utf8.RuneCountInString(query) > 80 {
			return nil, invalidAssistantCatalogInput(assistantCatalogSelectorInvalid)
		}
		agentQuery = strings.ToLower(strings.TrimSpace(query))
	}
	agentOffset := 0
	if raw, supplied := arguments["agent_offset"]; supplied {
		switch value := raw.(type) {
		case int:
			agentOffset = value
		case float64:
			if value < 0 || value > 128 || value != float64(int(value)) {
				return nil, invalidAssistantCatalogInput(assistantCatalogSelectorInvalid)
			}
			agentOffset = int(value)
		default:
			return nil, invalidAssistantCatalogInput(assistantCatalogSelectorInvalid)
		}
		if agentOffset < 0 || agentOffset > 128 {
			return nil, invalidAssistantCatalogInput(assistantCatalogSelectorInvalid)
		}
	}
	allSchemas := assistantPlanOperationSchemas(input)
	operationTypes := assistantOperationTypesFromSchemas(allSchemas)
	schemas := make([]map[string]any, 0, maximumAssistantDiscoveredSchemas)
	if raw, selected := arguments["operation_types"]; selected {
		requested, err := assistantCatalogOperationSelection(raw, operationTypes)
		if err != nil {
			return nil, err
		}
		for _, schema := range allSchemas {
			if slices.Contains(requested, assistantSchemaType(schema)) {
				schemas = append(schemas, schema)
			}
		}
	}
	targets := append([]runtimecontract.RunnerDelegationTarget(nil), input.DelegationTargets...)
	sort.Slice(targets, func(left, right int) bool {
		if targets[left].Name == targets[right].Name {
			return targets[left].Ref < targets[right].Ref
		}
		return targets[left].Name < targets[right].Name
	})
	matching := make([]runtimecontract.RunnerDelegationTarget, 0, len(targets))
	for _, target := range targets {
		if agentQuery != "" && !strings.Contains(strings.ToLower(target.Name+" "+target.Purpose+" "+target.RoleDescription), agentQuery) {
			continue
		}
		matching = append(matching, target)
	}
	end := agentOffset + maximumAssistantCatalogAgents
	if end > len(matching) {
		end = len(matching)
	}
	agents := make([]map[string]string, 0, maximumAssistantCatalogAgents)
	if agentOffset < len(matching) {
		for _, target := range matching[agentOffset:end] {
			purpose, roleDescription := truncateRunes(target.Purpose, 240), truncateRunes(target.RoleDescription, 240)
			if input.AssistantContext != nil && input.AssistantContext.EntityKind == "AGENT" && input.AssistantContext.EntityRef == target.Ref {
				purpose, roleDescription = target.Purpose, target.RoleDescription
			}
			agents = append(agents, map[string]string{
				"ref": target.Ref, "name": target.Name, "purpose": purpose,
				"role_description": roleDescription,
			})
		}
	}
	context := map[string]any{"route": "", "entity_kind": "", "entity_ref": "", "entity_name": "", "allowed_operations": []string{}}
	if input.AssistantContext != nil {
		context = map[string]any{"route": input.AssistantContext.Route, "entity_kind": input.AssistantContext.EntityKind,
			"entity_ref": input.AssistantContext.EntityRef, "entity_name": input.AssistantContext.EntityName,
			"entity_version": input.AssistantContext.EntityVersion, "allowed_operations": input.AssistantContext.AllowedOperations}
		if input.AssistantContext.EntityKind == "AGENT" {
			context["entity_name"] = assistantCatalogResourceName(input, input.AssistantContext.EntityRef, input.AssistantContext.EntityName)
		}
	}
	result := map[string]any{
		"current_project_ref": input.ProjectRef,
		"agents":              agents,
		"agent_total":         len(matching),
		"context":             context,
		"operation_types":     operationTypes,
		"operation_schemas":   schemas,
		"current_runtime":     assistantCurrentRuntime(input),
	}
	if end < len(matching) {
		result["agent_next_offset"] = end
	}
	return result, nil
}

// assistantPlanTool advertises a compact closed plan envelope with up to thirty-two
// operations; specialized schemas are discovered separately. It proposes a reviewed
// draft only and neither applies operations nor assigns permissions or owner versions.
// assistantPlanTool публикует компактный закрытый plan envelope до тридцати двух
// операций; специализированные схемы читаются отдельно. Это предложение draft
// для согласования, не применение операций и не назначение прав или owner versions.
func assistantPlanTool(input runtimecontract.RunnerInput) map[string]any {
	return map[string]any{
		"name":        "propose_configuration_plan",
		"description": "Propose an editable draft for explicit user approval. Read exact schemas from get_configuration_catalog first. Control-plane validates each specialized operation; this tool never applies a plan or grants authority.",
		"inputSchema": objectSchema([]string{"summary", "operations"}, map[string]any{
			"summary": stringSchema(1, 2000),
			"operations": map[string]any{"type": "array", "minItems": 1, "maxItems": 32,
				"items": objectSchema([]string{"type", "title", "summary", "parameters"}, map[string]any{
					"type": enumSchema(assistantOperationTypes(input)...), "title": stringSchema(1, 200),
					"summary":         stringSchema(1, 500),
					"parameters":      map[string]any{"type": "object", "maxProperties": 100},
					"action":          enumSchema("CREATE", "UPDATE", "ARCHIVE", "EXECUTE"),
					"target":          map[string]any{"type": "object", "maxProperties": 4},
					"before":          map[string]any{"type": "object", "maxProperties": 100},
					"after":           map[string]any{"type": "object", "maxProperties": 100},
					"expectedVersion": map[string]any{"type": "integer", "minimum": 1},
					"selected":        map[string]any{"type": "boolean"},
				})},
		}),
		"outputSchema": objectSchema([]string{"ok", "plan_ref", "plan_version", "plan_revision", "conversation_ref"}, map[string]any{
			"ok": map[string]any{"type": "boolean"}, "plan_ref": opaqueRefSchema(), "plan_version": map[string]any{"type": "integer", "minimum": 1},
			"plan_revision": map[string]any{"type": "integer", "minimum": 1}, "conversation_ref": opaqueRefSchema(),
		}),
	}
}

// assistantOperationTypes derives the advertised operation index from the same
// context/self-filtered schemas used by plan discovery, without a second registry.
// assistantOperationTypes получает индекс операций из тех же context/self-filtered
// схем discovery плана, не поддерживая второй реестр.
func assistantOperationTypes(input runtimecontract.RunnerInput) []string {
	return assistantOperationTypesFromSchemas(assistantPlanOperationSchemas(input))
}

// assistantOperationTypesFromSchemas preserves schema order and duplicates while
// extracting trusted builder-produced type constants; it does not validate arbitrary maps.
// assistantOperationTypesFromSchemas сохраняет порядок и повторы схем, извлекая
// type constants доверенного builder; произвольные maps здесь не проверяются.
func assistantOperationTypesFromSchemas(schemas []map[string]any) []string {
	result := make([]string, 0, len(schemas))
	for _, schema := range schemas {
		result = append(result, assistantSchemaType(schema))
	}
	return result
}

// assistantSchemaType directly asserts the internal properties/type/const shape.
// Only builder-produced schemas are valid input; malformed maps can panic.
// assistantSchemaType прямо утверждает внутреннюю форму properties/type/const.
// Допустимы схемы builder; неверная map может вызвать panic.
func assistantSchemaType(schema map[string]any) string {
	return schema["properties"].(map[string]any)["type"].(map[string]any)["const"].(string)
}

// environmentPublicValuesSchema describes a complete list of at most 128 non-secret
// name/value pairs, with bounded names and values. Reserved prefixes are guidance here;
// their rejection belongs to the separate normalizer/owner validation path.
// environmentPublicValuesSchema описывает полный список до 128 несекретных пар
// name/value с ограничениями длины. Запрет префиксов здесь лишь guidance;
// его проверяет отдельный normalizer/owner validation path.
func environmentPublicValuesSchema() map[string]any {
	return map[string]any{"type": "array", "maxItems": 128,
		"description": "Non-secret environment values only. Names must not start with KODEX_, CODEX_, OPENAI_, OTEL_, AWS_, AZURE_, GOOGLE_, or KUBERNETES_. Credentials and tokens must use a protected Secret form and secretBindings.",
		"items": objectSchema([]string{"name", "value"}, map[string]any{
			"name":  map[string]any{"type": "string", "pattern": "^[A-Z_][A-Z0-9_]{0,126}$"},
			"value": stringSchema(0, 8192),
		}),
	}
}

// environmentPublicValueUpdatesSchema describes sparse non-secret upserts using
// the same bounded pair shape as full replacement; authoritative merging happens in CP.
// environmentPublicValueUpdatesSchema описывает разреженные несекретные upserts
// той же ограниченной формы пары, что полная замена; authoritative merge выполняет CP.
func environmentPublicValueUpdatesSchema() map[string]any {
	return map[string]any{"type": "array", "maxItems": 128,
		"description": "Sparse upserts for non-secret environment values. Names must not start with KODEX_, CODEX_, OPENAI_, OTEL_, AWS_, AZURE_, GOOGLE_, or KUBERNETES_. Use this when the current complete value list is not exposed; the server merges entries into its authoritative snapshot.",
		"items": objectSchema([]string{"name", "value"}, map[string]any{
			"name":  map[string]any{"type": "string", "pattern": "^[A-Z_][A-Z0-9_]{0,126}$"},
			"value": stringSchema(0, 8192),
		}),
	}
}

// environmentPublicValueRemovalsSchema describes up to 128 unique variable names
// for removal; constructing the schema neither deletes values nor checks reserved prefixes.
// environmentPublicValueRemovalsSchema описывает до 128 уникальных имён переменных
// для удаления; создание схемы не удаляет значения и не проверяет reserved prefixes.
func environmentPublicValueRemovalsSchema() map[string]any {
	return map[string]any{"type": "array", "maxItems": 128, "uniqueItems": true,
		"description": "Names of non-secret environment values to remove from the server-owned current list.",
		"items":       map[string]any{"type": "string", "pattern": "^[A-Z_][A-Z0-9_]{0,126}$"},
	}
}

// environmentSecretBindingsSchema describes bounded references to existing Secrets,
// optional nonnegative revisions and variable names, never plaintext secret values.
// Reference syntax alone does not prove project ownership or secret availability.
// environmentSecretBindingsSchema описывает ограниченные ссылки на существующие Secrets,
// необязательные неотрицательные revisions и имена переменных, без plaintext values.
// Форма ссылки не доказывает владение проектом или доступность секрета.
func environmentSecretBindingsSchema() map[string]any {
	return map[string]any{"type": "array", "maxItems": 128,
		"description": "References to already created project Secrets; never include plaintext values.",
		"items": objectSchema([]string{"name", "secretRef"}, map[string]any{
			"name":      map[string]any{"type": "string", "pattern": "^[A-Z_][A-Z0-9_]{0,126}$"},
			"secretRef": map[string]any{"type": "string", "pattern": "^sec_[A-Za-z0-9_-]{4,92}$"},
			"revision":  map[string]any{"type": "integer", "minimum": 0},
		}),
	}
}

// environmentToolsSchema describes the complete selected command inventory with
// bounded metadata and bare executable names. Owner review and promoted-image
// membership are required downstream, not established by these field patterns.
// environmentToolsSchema описывает полный выбранный command inventory с ограниченными
// metadata и именами без пути. Owner review и membership в promoted image
// проверяются далее, а не доказываются patterns этих полей.
func environmentToolsSchema() map[string]any {
	return map[string]any{"type": "array", "maxItems": 128,
		"description": "Complete selected tool list from the exact promoted image. The owner reviews each command before publishing the environment draft.",
		"items": objectSchema([]string{"name", "command", "description"}, map[string]any{
			"name":        stringSchema(1, 160),
			"command":     map[string]any{"type": "string", "maxLength": 160, "pattern": "^[A-Za-z0-9][A-Za-z0-9._+-]*$"},
			"description": stringSchema(1, 500), "usageHint": stringSchema(0, 500),
		}),
	}
}

// environmentPolicySchema describes closed resource/workspace limits, ephemeral
// volumes and HTTPS:443 method/domain rules, with exactly the three service network
// destinations and Kubernetes access NONE. This is proposal shape, not an installed
// NetworkPolicy, DNS resolution, live network enforcement or approval receipt.
// environmentPolicySchema описывает закрытые resource/workspace limits, ephemeral
// volumes и HTTPS:443 domain/method rules, ровно три служебных network destinations
// и Kubernetes access NONE. Это форма предложения, не установленная NetworkPolicy,
// DNS resolution, фактическое сетевое ограничение или approval receipt.
func environmentPolicySchema() map[string]any {
	resources := objectSchema([]string{"cpuRequestMilli", "cpuLimitMilli", "memoryRequestMib", "memoryLimitMib", "ephemeralStorageRequestMib", "ephemeralStorageLimitMib"}, map[string]any{
		"cpuRequestMilli":            map[string]any{"type": "integer", "minimum": 100, "maximum": 8000},
		"cpuLimitMilli":              map[string]any{"type": "integer", "minimum": 100, "maximum": 16000},
		"memoryRequestMib":           map[string]any{"type": "integer", "minimum": 128, "maximum": 32768},
		"memoryLimitMib":             map[string]any{"type": "integer", "minimum": 128, "maximum": 65536},
		"ephemeralStorageRequestMib": map[string]any{"type": "integer", "minimum": 256, "maximum": 20480},
		"ephemeralStorageLimitMib":   map[string]any{"type": "integer", "minimum": 256, "maximum": 102400},
		"imagePreparationSeconds":    map[string]any{"type": "integer", "minimum": 30, "maximum": runtimecontract.MaximumRuntimeStageSeconds},
		"podStartupSeconds":          map[string]any{"type": "integer", "minimum": 10, "maximum": 300},
		"turnSeconds":                map[string]any{"type": "integer", "minimum": 60, "maximum": runtimecontract.MaximumRuntimeStageSeconds},
		"imagePullSeconds":           map[string]any{"type": "integer", "minimum": 5, "maximum": 300},
		"workspaceInitSeconds":       map[string]any{"type": "integer", "minimum": 5, "maximum": 300},
		"modelRequestSeconds":        map[string]any{"type": "integer", "minimum": 5, "maximum": runtimecontract.MaximumRuntimeStageSeconds},
		"modelFirstDeltaSeconds":     map[string]any{"type": "integer", "minimum": 1, "maximum": runtimecontract.MaximumRuntimeStageSeconds},
		"modelIdleSeconds":           map[string]any{"type": "integer", "minimum": 1, "maximum": runtimecontract.MaximumRuntimeStageSeconds},
		"toolSeconds":                map[string]any{"type": "integer", "minimum": 2, "maximum": 60},
		"commandSeconds":             map[string]any{"type": "integer", "minimum": 1, "maximum": 45},
		"stopSeconds":                map[string]any{"type": "integer", "minimum": 1, "maximum": 10},
		"checkpointSeconds":          map[string]any{"type": "integer", "minimum": 3, "maximum": 20},
		"resultTransferSeconds":      map[string]any{"type": "integer", "minimum": 5, "maximum": 120},
		"terminalReportSeconds":      map[string]any{"type": "integer", "minimum": 10, "maximum": 120},
		"workspacePackages": objectSchema([]string{"mode"}, map[string]any{
			"mode":           enumSchema(runtimecontract.WorkspacePackagesNone, runtimecontract.WorkspacePackagesMirrors, runtimecontract.WorkspacePackagesPublic),
			"pythonIndexUrl": stringSchema(10, 512), "nodeRegistryUrl": stringSchema(10, 512), "artifactDomains": map[string]any{"type": "array", "maxItems": 32, "items": stringSchema(3, 253)},
		}),
		"workspacePermissions": objectSchema([]string{"read", "create", "update", "remove", "publishFiles", "publishFolders"}, map[string]any{
			"read": map[string]any{"type": "boolean"}, "create": map[string]any{"type": "boolean"}, "update": map[string]any{"type": "boolean"}, "remove": map[string]any{"type": "boolean"}, "publishFiles": map[string]any{"type": "boolean"}, "publishFolders": map[string]any{"type": "boolean"},
		}),
		"workspaceLimits": objectSchema([]string{"maxBytes", "maxFiles"}, map[string]any{
			"maxBytes": map[string]any{"type": "integer", "minimum": 1, "maximum": runtimecontract.RuntimeWorkspaceWritableBytes},
			"maxFiles": map[string]any{"type": "integer", "minimum": 1, "maximum": runtimecontract.RuntimeWorkspaceMaximumFiles},
		}),
	})
	webAccessRule := objectSchema([]string{"domainPattern", "protocol", "port", "httpMethods"}, map[string]any{
		"domainPattern": map[string]any{
			"type": "string", "minLength": 3, "maxLength": 253,
			"pattern": `^(?:\*\*\.|\*\.)?[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`,
		},
		"protocol": enumSchema("HTTPS"),
		"port":     map[string]any{"type": "integer", "const": 443},
		"httpMethods": map[string]any{"type": "array", "minItems": 1, "maxItems": 7, "uniqueItems": true,
			"items": enumSchema("GET", "HEAD", "OPTIONS", "POST", "PUT", "PATCH", "DELETE")},
	})
	webAccess := objectSchema([]string{"mode", "rules"}, map[string]any{
		"mode":            enumSchema("NONE", "ALLOWLIST_READ_ONLY", "ALLOWLIST_FULL", "FULL_PUBLIC", "PUBLIC_READ_ONLY"),
		"excludedDomains": map[string]any{"type": "array", "maxItems": 64, "uniqueItems": true, "items": map[string]any{"type": "string", "maxLength": 253}},
		"rules":           map[string]any{"type": "array", "maxItems": 64, "items": webAccessRule},
	})
	return objectSchema([]string{"resources", "volumes", "networkDestinations", "webAccess", "kubernetesAccess"}, map[string]any{
		"managedWorkspace": map[string]any{"type": "boolean"},
		"resources":        resources,
		"volumes": map[string]any{"type": "array", "maxItems": 16, "items": objectSchema([]string{"name", "kind", "sizeMib"}, map[string]any{
			"name": stringSchema(1, 32), "kind": enumSchema("EPHEMERAL_DISK", "EPHEMERAL_MEMORY"),
			"sizeMib": map[string]any{"type": "integer", "minimum": 16, "maximum": 10240},
		})},
		"networkDestinations": map[string]any{"type": "array", "minItems": 3, "maxItems": 3, "uniqueItems": true,
			"items": enumSchema("DNS", "PROVIDER_PROXY", "RUNTIME_CALLBACK")},
		"webAccess":        webAccess,
		"kubernetesAccess": enumSchema("NONE"),
	})
}

// environmentSecretSuggestionsSchema describes at most eight safe metadata entries
// for owner-only Secret forms; it carries neither credential values nor proof of creation.
// environmentSecretSuggestionsSchema описывает до восьми безопасных metadata entries
// для owner-only форм Secrets, без credential values и доказательства создания.
func environmentSecretSuggestionsSchema() map[string]any {
	return map[string]any{"type": "array", "maxItems": 8,
		"description": "Safe metadata for owner-only Secret forms. Never include credential values or pretend that the Secret already exists.",
		"items": objectSchema([]string{"name", "valueType", "sourceHelp"}, map[string]any{
			"name": stringSchema(1, 120), "description": stringSchema(0, 1000),
			"valueType": enumSchema("STRING", "JSON", "BINARY"), "sourceHelp": stringSchema(1, 1000),
		}),
	}
}

// environmentRevisionInputSchema builds sparse environment edits around the supplied
// locator schema and optionally requires a system-assistant locator. Its anyOf requires
// at least one editable field by presence, not a nonempty value or current ownership.
// The passed locator maps remain referenced by the constructed schema.
// environmentRevisionInputSchema строит разреженные изменения среды с переданной
// схемой locator, при необходимости требуя system-assistant locator. AnyOf требует
// наличие хотя бы одного изменяемого поля, не непустое значение и не текущее владение.
// Переданные locator maps остаются общими со схемой.
func environmentRevisionInputSchema(environmentRef map[string]any, systemAssistantRef map[string]any) map[string]any {
	required := []string{"environmentRef"}
	properties := map[string]any{
		"environmentRef": environmentRef, "name": stringSchema(1, 120),
		"description": stringSchema(0, 1000), "imageArtifactRef": stringSchema(0, 96),
		"publicValues": environmentPublicValuesSchema(), "publicValueUpdates": environmentPublicValueUpdatesSchema(),
		"publicValueRemovals": environmentPublicValueRemovalsSchema(), "secretBindings": environmentSecretBindingsSchema(),
		"tools": environmentToolsSchema(), "policy": environmentPolicySchema(),
	}
	if systemAssistantRef != nil {
		required = append(required, "systemAssistantRef")
		properties["systemAssistantRef"] = systemAssistantRef
	}
	schema := objectSchema(required, properties)
	schema["anyOf"] = []map[string]any{
		{"required": []string{"name"}}, {"required": []string{"description"}},
		{"required": []string{"imageArtifactRef"}}, {"required": []string{"publicValues"}},
		{"required": []string{"publicValueUpdates"}}, {"required": []string{"publicValueRemovals"}},
		{"required": []string{"secretBindings"}}, {"required": []string{"tools"}}, {"required": []string{"policy"}},
	}
	return schema
}

// assistantPlanOperationSchemas assembles specialized proposal shapes from project,
// delegation, assistant scope and native context. Self-configuration exceptions survive
// ordinary screen filtering; exact project-assistant variants are merged afterwards.
// Ref enums constrain discovery only: CP resolves eligibility, versions, grants and
// HumanGate. No operation is applied, image admitted or secret material read here.
// assistantPlanOperationSchemas собирает специализированные proposal shapes из project,
// delegation, assistant scope и native context. Исключения self-configuration сохраняются
// при фильтрации экрана; затем объединяются адресные project-assistant варианты.
// Ref enums ограничивают discovery: CP проверяет eligibility, versions, grants
// и HumanGate. Операции, допуск образа и чтение secret material здесь не исполняются.
func assistantPlanOperationSchemas(input runtimecontract.RunnerInput) []map[string]any {
	projectRef := opaqueRefSchema()
	agentRef := opaqueRefSchema()
	if input.ProjectRef != "" {
		projectRef = enumSchema(input.ProjectRef)
	}
	if len(input.DelegationTargets) != 0 {
		refs := make([]string, 0, len(input.DelegationTargets))
		for _, target := range input.DelegationTargets {
			refs = append(refs, target.Ref)
		}
		agentRef = enumSchema(refs...)
	}
	capabilityAgentRef := agentRef
	if input.AssistantScope == runtimecontract.AssistantScopeProject && input.AgentRef != "" {
		capabilityAgentRef = projectSelfTargetSchema(input, "CHANGE_CAPABILITY", "AGENT", input.AgentRef)
	}
	result := []map[string]any{
		assistantOperationSchema("CREATE_PROJECT", objectSchema([]string{"name", "purpose", "language"}, map[string]any{
			"name": stringSchema(1, 120), "purpose": stringSchema(1, 1000), "language": enumSchema("ru", "en"),
		})),
		assistantOperationSchema("CREATE_PROJECT_FILE", objectSchema([]string{"projectRef", "fileName", "mediaType", "content"}, map[string]any{
			"projectRef": projectRef, "fileName": stringSchema(1, 255),
			"mediaType":       enumSchema("text/plain", "text/markdown", "text/csv", "application/json", "image/png", "image/jpeg", "image/webp", "application/pdf"),
			"contentEncoding": enumSchema("UTF8", "BASE64"),
			"content":         stringSchema(0, ((1<<20)+2)/3*4),
		})),
		assistantOperationSchema("UPDATE_PROJECT", projectUpdateInputSchema(projectRef)),
		assistantOperationSchema("CREATE_AGENT", objectSchema([]string{"projectRef", "name", "purpose", "roleDescription", "instructions"}, map[string]any{
			"projectRef": projectRef, "roleDefinitionRef": opaqueRefSchema(), "name": stringSchema(1, 120),
			"purpose": stringSchema(1, 1000), "roleDescription": stringSchema(1, 1000), "avatarUrl": stringSchema(0, 500),
			"runtimeRef": opaqueRefSchema(), "instructions": assistantAgentInstructionsSchema(),
			"capabilities": map[string]any{"type": "array", "maxItems": 3, "uniqueItems": true, "items": assistantAgentCapabilitySchema()},
		})),
		assistantOperationSchema("CREATE_RUNTIME_ENVIRONMENT_DRAFT", objectSchema([]string{"projectRef", "name"}, map[string]any{
			"projectRef": projectRef, "name": stringSchema(1, 120), "description": stringSchema(0, 1000),
			"imageArtifactRef":  opaqueRefSchema(),
			"publicValues":      environmentPublicValuesSchema(),
			"secretBindings":    environmentSecretBindingsSchema(),
			"secretSuggestions": environmentSecretSuggestionsSchema(),
			"tools":             environmentToolsSchema(),
			"policy":            environmentPolicySchema(),
		})),
		assistantOperationSchema("CREATE_ROLE_IMAGE_RECIPE", objectSchema([]string{"projectRef", "agentRef", "name"}, map[string]any{
			"projectRef": projectRef, "agentRef": opaqueRefSchema(), "name": stringSchema(1, 160),
			"environmentKey": assistantRoleEnvironmentKeySchema(), "dockerfile": stringSchema(1, 65536),
		})),
		assistantOperationSchema("UPDATE_ROLE_IMAGE_RECIPE", objectSchema([]string{"recipeRef"}, map[string]any{
			"recipeRef": opaqueRefSchema(), "name": stringSchema(1, 160),
			"environmentKey": assistantRoleEnvironmentKeySchema(), "dockerfile": stringSchema(1, 65536),
		})),
		assistantOperationSchema("ARCHIVE_AGENT", objectSchema(nil, map[string]any{})),
		assistantOperationSchema("CREATE_WORKFLOW", workflowInputSchema(projectRef, agentRef)),
		assistantOperationSchema("ARCHIVE_WORKFLOW", objectSchema(nil, map[string]any{})),
		assistantOperationSchema("CHANGE_CAPABILITY", objectSchema([]string{"agentRef", "capabilityKey", "enabled"}, map[string]any{
			"agentRef": capabilityAgentRef, "capabilityKey": assistantAgentCapabilitySchema(), "enabled": map[string]any{"type": "boolean"},
		})),
		assistantOperationSchema("CHANGE_INTEGRATION_GRANT", integrationGrantInputSchema(input.AssistantContext)),
		assistantOperationSchema("CREATE_INTEGRATION_CONNECTION", objectSchema([]string{"definitionKey", "name", "publicConfiguration"}, map[string]any{
			"definitionKey": capabilityKeySchema(), "name": stringSchema(1, 160),
			"publicConfiguration": map[string]any{"type": "object", "maxProperties": 100, "additionalProperties": true},
		})),
		assistantOperationSchema("PUBLISH_INTEGRATION_DEFINITION", objectSchema([]string{"configurationRef", "revisionRef"}, map[string]any{
			"configurationRef": opaqueRefSchema(), "revisionRef": opaqueRefSchema(),
		})),
		assistantOperationSchema("TEST_INTEGRATION_CONNECTION", objectSchema([]string{"connectionRef"}, map[string]any{
			"connectionRef": opaqueRefSchema(),
		})),
		assistantOperationSchema("CREATE_SCHEDULE", scheduleInputSchema(projectRef, agentRef)),
		assistantOperationSchema("LAUNCH_RUN", runInputSchema(projectRef, agentRef)),
	}
	if input.IsSystemAssistant() {
		result = append(result, assistantOperationSchema("CHANGE_SYSTEM_ASSISTANT_INTEGRATION_GRANT", objectSchema(
			[]string{"connectionRef", "capabilityKey", "enabled", "approvalPolicy"}, map[string]any{
				"connectionRef": opaqueRefSchema(), "capabilityKey": capabilityKeySchema(), "enabled": map[string]any{"type": "boolean"},
				"approvalPolicy":     enumSchema("NONE", "HUMAN_EACH_EFFECT", "HUMAN_SCOPED"),
				"approvalScopePaths": map[string]any{"type": "array", "maxItems": 16, "uniqueItems": true, "items": stringSchema(1, 200)},
			})))
		result = append(result, assistantOperationSchema("CREATE_PROJECT_ASSISTANT", objectSchema(
			[]string{"projectRef", "name", "purpose", "instructions"}, map[string]any{
				"projectRef": projectRef, "name": stringSchema(1, 120), "purpose": stringSchema(1, 1000),
				"instructions": assistantAgentInstructionsSchema(),
			})))
	}
	if input.AssistantScope == runtimecontract.AssistantScopeProject && input.AgentRef != "" {
		result = append(result, assistantOperationSchema("CHANGE_PROJECT_ASSISTANT_INTEGRATION_GRANT", objectSchema(
			[]string{"projectAssistantRef", "connectionRef", "capabilityKey", "enabled", "approvalPolicy"}, map[string]any{
				"projectAssistantRef": enumSchema(input.AgentRef), "connectionRef": opaqueRefSchema(),
				"capabilityKey": capabilityKeySchema(), "enabled": map[string]any{"type": "boolean"},
				"approvalPolicy":     enumSchema("NONE", "HUMAN_EACH_EFFECT", "HUMAN_SCOPED"),
				"approvalScopePaths": map[string]any{"type": "array", "maxItems": 16, "uniqueItems": true, "items": stringSchema(1, 200)},
			})))
		result = append(result, assistantOperationSchema("PREPARE_PROJECT_ASSISTANT_INTEGRATION_CONNECTION", objectSchema(
			[]string{"projectAssistantRef", "definitionKey", "name", "publicConfiguration"}, map[string]any{
				"projectAssistantRef": enumSchema(input.AgentRef), "definitionKey": capabilityKeySchema(), "name": stringSchema(1, 160),
				"publicConfiguration": map[string]any{"type": "object", "maxProperties": 100, "additionalProperties": map[string]any{"type": "string", "maxLength": 4096}},
			})))
	}
	if assistantFileRevisionContextAllowed(input) {
		result = append(result, assistantOperationSchema("CREATE_PROJECT_FILE_REVISION", objectSchema([]string{"artifactRef", "mediaType", "content"}, map[string]any{
			"artifactRef": opaqueRefSchema(), "mediaType": enumSchema("text/plain", "text/markdown", "text/csv", "application/json"),
			"contentEncoding": enumSchema("UTF8"), "content": stringSchema(0, 1<<20),
		})))
	}
	selfInstructionsOperation := input.IsSystemAssistant() && input.AgentRef != ""
	selfConfigurationOperation := input.IsAssistant() && input.AgentRef != ""
	if input.AssistantScope == runtimecontract.AssistantScopeProject && input.ProjectRef != "" {
		employee := assistantRuntimeConfigurationSchema(opaqueRefSchema())
		employee["description"] = "Prepare a reviewed runtime configuration for an ordinary employee in this exact project, after CREATE_AGENT has returned its real ref. Never target any assistant or another project. Read AGENT_RUNTIME_CONFIGURATION plus fresh profile/account/model catalogs. Supply model, reasoningEffort and the complete desired provider policy; the server assigns ownership, versions and pins. Owner confirmation atomically publishes model and overlay. This never launches a run or changes grants, instructions, image or environment."
		result = append(result, assistantOperationSchema("PREPARE_AGENT_RUNTIME_CONFIGURATION", employee))
	}
	if selfConfigurationOperation {
		configurationAgentRef := opaqueRefSchema()
		if input.AssistantScope == runtimecontract.AssistantScopeProject {
			configurationAgentRef = enumSchema(input.AgentRef)
		}
		result = append(result, assistantOperationSchema("PREPARE_ASSISTANT_RUNTIME_CONFIGURATION", assistantRuntimeConfigurationSchema(configurationAgentRef)))
	}
	if selfInstructionsOperation {
		updateImageSchema := objectSchema([]string{"systemAssistantRef", "recipeRef"}, map[string]any{
			"systemAssistantRef": enumSchema(input.AgentRef), "recipeRef": opaqueRefSchema(),
			"name": stringSchema(1, 160), "environmentKey": assistantRoleEnvironmentKeySchema(), "dockerfile": stringSchema(1, 65536),
		})
		updateImageSchema["anyOf"] = []map[string]any{{"required": []string{"name"}}, {"required": []string{"environmentKey"}}, {"required": []string{"dockerfile"}}}
		result = append(result,
			assistantOperationSchema("CREATE_SYSTEM_ASSISTANT_ROLE_IMAGE_RECIPE", objectSchema(
				[]string{"systemAssistantRef", "name", "environmentKey"}, map[string]any{
					"systemAssistantRef": enumSchema(input.AgentRef), "name": stringSchema(1, 160),
					"environmentKey": assistantRoleEnvironmentKeySchema(), "dockerfile": stringSchema(1, 65536),
				})),
			assistantOperationSchema("UPDATE_SYSTEM_ASSISTANT_ROLE_IMAGE_RECIPE", updateImageSchema))
	}
	if selfInstructionsOperation {
		result = append(result, assistantOperationSchema("UPDATE_SYSTEM_ASSISTANT_INSTRUCTIONS", objectSchema(
			[]string{"systemAssistantRef", "instructions"}, map[string]any{
				"systemAssistantRef": enumSchema(input.AgentRef),
				"instructions":       stringSchema(0, 20000),
			})))
	}
	selfEnvironmentOperation := input.IsSystemAssistant() && input.AgentRef != "" && input.RuntimeEnvironmentRef != ""
	if selfEnvironmentOperation {
		parameters := environmentRevisionInputSchema(enumSchema(input.RuntimeEnvironmentRef), enumSchema(input.AgentRef))
		if screen := input.AssistantContext; screen != nil && screen.EntityKind == "ENVIRONMENT" && screen.EntityRef != "" &&
			slices.Contains(screen.AllowedOperations, "PREPARE_RUNTIME_ENVIRONMENT_REVISION") {
			parameters["required"] = []string{"environmentRef"}
			parameters["properties"].(map[string]any)["environmentRef"] = enumSchema(input.RuntimeEnvironmentRef, screen.EntityRef)
			// Присутствие self locator отделяет собственную среду от точной экранной.
			parameters["allOf"] = []map[string]any{{"oneOf": []map[string]any{
				{"required": []string{"systemAssistantRef"}, "properties": map[string]any{"environmentRef": enumSchema(input.RuntimeEnvironmentRef)}},
				{"not": map[string]any{"required": []string{"systemAssistantRef"}}, "properties": map[string]any{"environmentRef": enumSchema(screen.EntityRef)}},
			}}}
		}
		result = append(result, assistantOperationSchema("PREPARE_RUNTIME_ENVIRONMENT_REVISION",
			parameters))
	}
	projectSelfOperation := input.AssistantScope == runtimecontract.AssistantScopeProject && input.AgentRef != ""
	if projectSelfOperation && input.ProjectRef != "" {
		result = append(result, assistantOperationSchema(createProjectAssistantMemoryNote, objectSchema(
			[]string{"agentRef", "noteTitle", "note", "retentionUntil"}, map[string]any{
				"agentRef": enumSchema(input.AgentRef), "noteTitle": stringSchema(1, 160), "note": stringSchema(1, 8000),
				"retentionUntil": map[string]any{"type": "string", "format": "date-time"},
			})))
	}
	if projectSelfOperation {
		result = append(result,
			assistantOperationSchema("UPDATE_AGENT", agentUpdateInputSchema(projectSelfTargetSchema(input, "UPDATE_AGENT", "AGENT", input.AgentRef))),
			assistantOperationSchema("CREATE_INSTRUCTION_DRAFT", objectSchema([]string{"agentRef", "instructions"}, map[string]any{
				"agentRef": projectSelfTargetSchema(input, "CREATE_INSTRUCTION_DRAFT", "AGENT", input.AgentRef), "instructions": assistantAgentInstructionsSchema(),
			})),
			assistantOperationSchema("BIND_AGENT_RUNTIME_ENVIRONMENT", objectSchema([]string{"agentRef", "environmentRef"}, map[string]any{
				"agentRef": projectSelfTargetSchema(input, "BIND_AGENT_RUNTIME_ENVIRONMENT", "AGENT", input.AgentRef), "environmentRef": opaqueRefSchema(),
			})))
	}
	projectSelfEnvironmentOperation := input.AssistantScope == runtimecontract.AssistantScopeProject && input.RuntimeEnvironmentRef != ""
	if projectSelfEnvironmentOperation {
		result = append(result, assistantOperationSchema("PREPARE_RUNTIME_ENVIRONMENT_REVISION",
			environmentRevisionInputSchema(projectSelfTargetSchema(input, "PREPARE_RUNTIME_ENVIRONMENT_REVISION", "ENVIRONMENT", input.RuntimeEnvironmentRef), nil)))
	}
	if input.AssistantContext == nil {
		return withProjectAssistantOperations(input, result)
	}
	if input.AssistantContext.EntityKind == "AGENT" && input.AssistantContext.EntityRef != "" && !projectSelfOperation {
		result = append(result, assistantOperationSchema("UPDATE_AGENT", agentUpdateInputSchema(enumSchema(input.AssistantContext.EntityRef))))
		result = append(result, assistantOperationSchema("CREATE_INSTRUCTION_DRAFT", objectSchema(
			[]string{"agentRef", "instructions"}, map[string]any{
				"agentRef": enumSchema(input.AssistantContext.EntityRef), "instructions": assistantAgentInstructionsSchema(),
			})))
		result = append(result, assistantOperationSchema("BIND_AGENT_RUNTIME_ENVIRONMENT", objectSchema(
			[]string{"agentRef", "environmentRef"}, map[string]any{
				"agentRef": enumSchema(input.AssistantContext.EntityRef), "environmentRef": opaqueRefSchema(),
			})))
	}
	if input.AssistantContext.EntityKind == "WORKFLOW" && input.AssistantContext.EntityRef != "" {
		result = append(result, assistantOperationSchema("UPDATE_WORKFLOW", workflowUpdateInputSchema(input.AssistantContext.EntityRef)))
	}
	if input.AssistantContext.EntityKind == "ENVIRONMENT" && input.AssistantContext.EntityRef != "" && !projectSelfEnvironmentOperation && !selfEnvironmentOperation {
		result = append(result, assistantOperationSchema("PREPARE_RUNTIME_ENVIRONMENT_REVISION",
			environmentRevisionInputSchema(enumSchema(input.AssistantContext.EntityRef), nil)))
	}
	if input.AssistantContext.EntityKind == "INTEGRATION_CONNECTION" && input.AssistantContext.EntityRef != "" {
		result = append(result, assistantOperationSchema("UPDATE_INTEGRATION_CONNECTION", connectionUpdateInputSchema(input.AssistantContext.EntityRef)))
	}
	if input.AssistantContext.EntityKind == "SCHEDULE" && input.AssistantContext.EntityRef != "" {
		result = append(result, assistantOperationSchema("UPDATE_SCHEDULE", scheduleUpdateInputSchema(input.AssistantContext.EntityRef)))
	}
	if len(input.AssistantContext.AllowedOperations) == 0 && !projectSelfOperation && !projectSelfEnvironmentOperation && !selfInstructionsOperation && !selfConfigurationOperation {
		return nil
	}
	allowed := make(map[string]struct{}, len(input.AssistantContext.AllowedOperations))
	for _, operation := range input.AssistantContext.AllowedOperations {
		allowed[operation] = struct{}{}
	}
	filtered := make([]map[string]any, 0, len(result))
	for _, operation := range result {
		kind := operation["properties"].(map[string]any)["type"].(map[string]any)["const"].(string)
		if _, ok := allowed[kind]; ok ||
			projectSelfOperation && kind == "CHANGE_PROJECT_ASSISTANT_INTEGRATION_GRANT" ||
			projectSelfOperation && kind == createProjectAssistantMemoryNote ||
			selfInstructionsOperation && kind == "CHANGE_SYSTEM_ASSISTANT_INTEGRATION_GRANT" ||
			selfEnvironmentOperation && kind == "PREPARE_RUNTIME_ENVIRONMENT_REVISION" ||
			selfInstructionsOperation && kind == "UPDATE_SYSTEM_ASSISTANT_INSTRUCTIONS" ||
			selfInstructionsOperation && (kind == "CREATE_SYSTEM_ASSISTANT_ROLE_IMAGE_RECIPE" || kind == "UPDATE_SYSTEM_ASSISTANT_ROLE_IMAGE_RECIPE") ||
			selfConfigurationOperation && kind == "PREPARE_ASSISTANT_RUNTIME_CONFIGURATION" ||
			input.AssistantScope == runtimecontract.AssistantScopeProject && input.ProjectRef != "" && kind == "PREPARE_AGENT_RUNTIME_CONFIGURATION" ||
			projectSelfOperation && (kind == "UPDATE_AGENT" || kind == "CREATE_INSTRUCTION_DRAFT" || kind == "BIND_AGENT_RUNTIME_ENVIRONMENT" || kind == "CHANGE_CAPABILITY") ||
			projectSelfEnvironmentOperation && kind == "PREPARE_RUNTIME_ENVIRONMENT_REVISION" {
			filtered = append(filtered, operation)
		}
	}
	return withProjectAssistantOperations(input, filtered)
}

// withProjectAssistantOperations adds three exact project-assistant parameter variants
// for configured assistants, mutating matching schema maps into oneOf or appending new
// schemas. Ordinary screen and addressed assistant forms remain distinct; locators do
// not confer authority, which CP resolves from the current profile and pins.
// withProjectAssistantOperations добавляет три адресных project-assistant варианта
// для настроенных помощников: меняет map найденной схемы на oneOf либо дописывает
// новую схему. Экранная и адресная формы различны; locators не дают authority,
// которую CP определяет по текущему профилю и pins.
func withProjectAssistantOperations(input runtimecontract.RunnerInput, schemas []map[string]any) []map[string]any {
	if !input.IsAssistant() || input.AgentRef == "" {
		return schemas
	}
	for _, kind := range []string{"CREATE_INSTRUCTION_DRAFT", "BIND_AGENT_RUNTIME_ENVIRONMENT", "PREPARE_RUNTIME_ENVIRONMENT_REVISION"} {
		parameters := projectAssistantOperationParameters(input, kind)
		merged := false
		for _, schema := range schemas {
			properties := schema["properties"].(map[string]any)
			if properties["type"].(map[string]any)["const"] == kind {
				properties["parameters"] = map[string]any{"oneOf": []map[string]any{properties["parameters"].(map[string]any), parameters}}
				merged = true
				break
			}
		}
		if !merged {
			schemas = append(schemas, assistantOperationSchema(kind, parameters))
		}
	}
	return schemas
}

// projectAssistantOperationParameters describes only instruction drafts, environment
// binding and environment revision for an assistant locator. PROJECT pins itself; SYSTEM
// uses a syntactic ref. Revision permits omission of environmentRef for owner resolution;
// unsupported kinds return nil, and all ownership/version decisions remain in CP.
// projectAssistantOperationParameters описывает лишь instruction draft, привязку среды
// и revision по assistant locator. PROJECT закрепляет себя; SYSTEM использует форму ref.
// Revision допускает отсутствие environmentRef для owner resolution; неизвестный kind
// даёт nil, а владение и версии определяет CP.
func projectAssistantOperationParameters(input runtimecontract.RunnerInput, kind string) map[string]any {
	ref := opaqueRefSchema()
	if input.AssistantScope == runtimecontract.AssistantScopeProject {
		ref = enumSchema(input.AgentRef)
	}
	var schema map[string]any
	switch kind {
	case "CREATE_INSTRUCTION_DRAFT":
		schema = objectSchema([]string{"projectAssistantRef", "instructions"}, map[string]any{
			"projectAssistantRef": ref, "instructions": assistantAgentInstructionsSchema(),
		})
	case "BIND_AGENT_RUNTIME_ENVIRONMENT":
		schema = objectSchema([]string{"projectAssistantRef", "environmentRef"}, map[string]any{
			"projectAssistantRef": ref, "environmentRef": opaqueRefSchema(),
		})
	case "PREPARE_RUNTIME_ENVIRONMENT_REVISION":
		schema = environmentRevisionInputSchema(opaqueRefSchema(), nil)
		schema["properties"].(map[string]any)["projectAssistantRef"] = ref
		schema["required"] = []string{"projectAssistantRef"}
	default:
		return nil
	}
	schema["description"] = "Use the actual project assistant agent ref from ASSISTANTS, not a profile ref or ordinary employee. PROJECT can configure only itself; SYSTEM can configure an eligible project helper from any screen. Do not mix agentRef, systemAssistantRef, projectRef or owner fields. CP assigns versions and authority. For revision, environmentRef is optional; CP resolves the currently bound published environment and verifies any supplied locator."
	return schema
}

// assistantRuntimeConfigurationSchema describes reviewed model/profile/account policy
// while retaining the supplied agent-ref schema. Field bounds do
// not establish catalog eligibility, account access, weight semantics or shell egress;
// CP validates those semantics and assigns current versions and pins.
// assistantRuntimeConfigurationSchema описывает согласуемые model/profile/account policy
// с сохранением переданной схемы agent ref. Ограничения полей
// не доказывают catalog eligibility, account access, смысл weights или shell egress;
// CP проверяет семантику и назначает текущие versions/pins.
func assistantRuntimeConfigurationSchema(agentRef map[string]any) map[string]any {
	schema := objectSchema([]string{"agentRef", "runtimeProfileRef", "model", "reasoningEffort", "providerPolicyMode", "providerAccounts"}, map[string]any{
		"agentRef": agentRef, "runtimeProfileRef": assistantRuntimeProfileKeySchema(), "model": stringSchema(1, 128),
		"reasoningEffort": map[string]any{"type": "string", "minLength": 0, "maxLength": 64, "pattern": `^(?:[a-z][a-z0-9_-]{0,63})?$`}, "providerPolicyMode": enumSchema("FIXED", "LEAST_USED", "WEIGHTED"),
		"providerAccounts": map[string]any{"type": "array", "minItems": 1, "maxItems": 128,
			"items": objectSchema([]string{"accountRef", "weight"}, map[string]any{
				"accountRef": opaqueRefSchema(), "weight": map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
			})},
	})
	schema["description"] = "Prepare a reviewed assistant model configuration, not a TOML patch. Use exact refs from the server catalog. SYSTEM may configure itself or a project assistant; PROJECT may configure only itself. Empty reasoningEffort selects the eligible catalog default. Native context/cache preferences are preserved; managed search requires its own tool grant. FIXED requires one account; weights must be 1 unless policy is WEIGHTED. Control-plane verifies current catalog eligibility and assigns all versions and pins. Never include credentials or owner fields."
	return schema
}

// assistantCurrentRuntimeSchema advertises only an object capped at five properties;
// it intentionally does not enumerate or close the current runtime projection fields.
// assistantCurrentRuntimeSchema публикует лишь object с максимум пятью properties;
// поля current runtime projection намеренно не перечисляются и не закрываются.
func assistantCurrentRuntimeSchema() map[string]any {
	return map[string]any{"type": "object", "maxProperties": 5}
}

// assistantRuntimeProfileKeySchema constrains profile-key text to eight through 128
// ASCII identifier characters; it does not resolve a profile or grant access to it.
// assistantRuntimeProfileKeySchema ограничивает profile-key text восемью–128 ASCII
// identifier characters, не разрешая профиль и не выдавая доступ к нему.
func assistantRuntimeProfileKeySchema() map[string]any {
	return map[string]any{"type": "string", "pattern": "^[A-Za-z0-9_-]{8,128}$", "maxLength": 128}
}

// assistantRoleEnvironmentKeySchema reuses the catalog environment-key grammar and
// 100-character bound; catalog membership is a separate owner decision.
// assistantRoleEnvironmentKeySchema переиспользует grammar ключа среды каталога
// и предел 100 characters; membership в каталоге решает owner отдельно.
func assistantRoleEnvironmentKeySchema() map[string]any {
	return map[string]any{"type": "string", "pattern": assistantCatalogEnvironmentKeyPattern.String(), "maxLength": 100}
}

// assistantCurrentRuntime projects five turn-input runtime identifiers/settings
// without credentials or fresh catalog reads; values may be empty and are not revalidated.
// assistantCurrentRuntime проецирует пять runtime identifiers/settings из turn input
// без credentials и свежего чтения каталога; значения могут быть пустыми и не перепроверяются.
func assistantCurrentRuntime(input runtimecontract.RunnerInput) map[string]any {
	return map[string]any{"agent_ref": input.AgentRef, "runtime_profile_ref": input.RuntimeProfileRef,
		"provider_account_ref": input.ProviderAccountRef, "model": input.Model, "reasoning_effort": input.EffectiveReasoningEffort}
}

// projectSelfTargetSchema always includes ownRef and adds one distinct native-context
// ref only when kind and allowed operation match. It preserves the original ordering
// and performs no ref syntax, owner eligibility or permission verification.
// projectSelfTargetSchema всегда включает ownRef и добавляет один отличный ref native
// context лишь при совпадении kind и allowed operation. Порядок сохраняется; syntax ref,
// owner eligibility и permissions здесь не проверяются.
func projectSelfTargetSchema(input runtimecontract.RunnerInput, operation, kind, ownRef string) map[string]any {
	refs := []string{ownRef}
	if context := input.AssistantContext; context != nil && context.EntityKind == kind && context.EntityRef != "" && context.EntityRef != ownRef {
		for _, allowed := range context.AllowedOperations {
			if allowed == operation {
				refs = append(refs, context.EntityRef)
				break
			}
		}
	}
	return enumSchema(refs...)
}

// assistantAgentCapabilitySchema advertises exactly the three supported platform
// capability keys for configuration; an enum entry is not an enabled capability grant.
// assistantAgentCapabilitySchema публикует ровно три поддерживаемых platform capability
// keys для настройки; наличие в enum не означает enabled grant.
func assistantAgentCapabilitySchema() map[string]any {
	return enumSchema("platform.artifact.manage", "platform.run.delegate", "platform.run.launch")
}

// assistantAgentInstructionsSchema describes bounded Go-template instructions and
// stable/dynamic variable guidance, but neither parses templates nor resolves integrations.
// assistantAgentInstructionsSchema описывает ограниченные Go-template instructions
// и stable/dynamic variables, не разбирая шаблоны и не разрешая integrations.
func assistantAgentInstructionsSchema() map[string]any {
	schema := stringSchema(20, 65536)
	schema["description"] = "Go template instructions. Stable scalar variables: {{ .organization.name }}, {{ .project.name }}, {{ .agent.name }}. Dynamic integrations: {{ range .integrations.items }} with .name, .description and .capability; include {{ else }} for the empty list and {{ end }}. Do not use i18n keys or index expressions."
	return schema
}

// agentUpdateInputSchema permits sparse name/purpose/role edits for a supplied agent
// locator and requires at least one editable key; it excludes instructions and runtime fields.
// agentUpdateInputSchema допускает разреженные name/purpose/role edits для переданного
// agent locator, требуя хотя бы один изменяемый key; instructions/runtime fields исключены.
func agentUpdateInputSchema(agentRef map[string]any) map[string]any {
	schema := objectSchema([]string{"agentRef"}, map[string]any{
		"agentRef": agentRef, "name": stringSchema(1, 160), "purpose": stringSchema(1, 2000),
		"roleDescription": stringSchema(1, 2000),
	})
	schema["anyOf"] = []map[string]any{
		{"required": []string{"name"}}, {"required": []string{"purpose"}}, {"required": []string{"roleDescription"}},
	}
	return schema
}

// connectionUpdateInputSchema pins one connection locator and permits name/public
// configuration changes only. The nested public object remains open; credential and
// definition changes are not advertised by this operation.
// connectionUpdateInputSchema закрепляет один connection locator и допускает лишь name/public
// configuration changes. Вложенный public object остаётся открытым; credential
// и definition changes эта операция не публикует.
func connectionUpdateInputSchema(connectionRef string) map[string]any {
	schema := objectSchema([]string{"connectionRef"}, map[string]any{
		"connectionRef": enumSchema(connectionRef), "name": stringSchema(1, 160),
		"publicConfiguration": map[string]any{"type": "object", "maxProperties": 100, "additionalProperties": true},
	})
	schema["anyOf"] = []map[string]any{{"required": []string{"name"}}, {"required": []string{"publicConfiguration"}}}
	return schema
}

// workflowUpdateInputSchema derives fresh field/step shapes from workflow creation,
// adds stable key locators and sparse update fields, and instructs complete ordered-step
// readback with preserved dependencies. It does not itself compare or normalize a DAG,
// retain input defaults or prove the published/current revision; CP owns those effects.
// workflowUpdateInputSchema берёт новые field/step shapes из создания workflow, добавляет
// stable key locators и sparse update fields, требует полного ordered-step readback
// с сохранением dependencies. Сравнение/нормализация DAG, сохранение input defaults
// и доказательство published/current revision здесь не выполняются: это эффекты CP.
func workflowUpdateInputSchema(workflowRef string) map[string]any {
	graph := workflowInputSchema(opaqueRefSchema(), opaqueRefSchema())["properties"].(map[string]any)
	fields := graph["inputFields"].(map[string]any)
	field := fields["items"].(map[string]any)
	field["properties"].(map[string]any)["key"] = map[string]any{"type": "string", "pattern": "^[a-z][a-z0-9_-]{0,79}$",
		"description": "Preserve the existing field key from the workflow readback; omit only for a new field."}
	steps := graph["steps"].(map[string]any)
	steps["description"] = "For UPDATE_WORKFLOW, copy the complete ordered steps array from the full WORKFLOW_CONFIGURATION readback and preserve every existing key, parallel and numeric parallelGroup value. Omit key for new steps; unknown explicit keys and dependsOn are rejected. If count, order, keys and parallelism remain unchanged, every original draft.Steps[].DependsOn is retained exactly. Structural edits retain ALL original edges of retained steps and add inferred frontier dependencies; removing or moving a prerequisite after its dependent is rejected. Contiguous parallel=true steps with the same numeric parallelGroup share the preceding frontier; the following nonparallel step waits for ALL peers. To add a fourth reviewer, insert a keyless parallel peer in the existing group before aggregation. The server-owned After.steps exposes assigned keys and After.draft exposes the complete normalized DAG before Apply. The owner must verify every original edge and all peer dependencies in After.draft.Steps[].DependsOn before Apply. propose_assistant_plan returns plan locators, not this snapshot. After Apply, read full WORKFLOW_CONFIGURATION again and verify the normalized graph before publishing. Omitted workflow fields retain their values; ResultSchema is retained and existing input defaults are preserved by input key. Capability-only edits must preserve the complete ordered steps and change only requiredCapabilityKeys."
	steps["description"] = "For SERVER_DAG_V1, preserve explicit stable step keys, dependsOn and resultRequirements. The owner validates up to 12 steps, 2 concurrent executions, 8 predecessors and 4 results per step; the server advances only after verified required results. Preserve optional approvalTimeoutSeconds; remove it when humanGate becomes false. The remaining graph-inference instructions apply only to MANAGER_DRIVEN or an omitted legacy mode. " + steps["description"].(string)
	step := steps["items"].(map[string]any)
	step["properties"].(map[string]any)["key"] = map[string]any{"type": "string", "minLength": 1, "maxLength": 96,
		"description": "Preserve the existing step key from the workflow readback; omit only for a new step."}
	schema := objectSchema([]string{"workflowRef"}, map[string]any{
		"executionMode":         enumSchema("MANAGER_DRIVEN", "SERVER_DAG_V1"),
		"reworkPolicy":          enumSchema("", "OWNER_APPROVED_UPSTREAM_V1"),
		"resultEvidenceProfile": enumSchema("", "GITHUB_REVIEW_QA_V1", "GITHUB_PDLC_V1"),
		"workflowRef":           enumSchema(workflowRef), "name": stringSchema(1, 160),
		"purpose": stringSchema(0, 2000), "coordinatorAgentRef": opaqueRefSchema(),
		"instructions":       stringSchema(0, 65536),
		"completionCriteria": stringSchema(0, 2000),
		"maxConcurrency":     map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
		"timeoutSeconds":     map[string]any{"type": "integer", "minimum": 1, "maximum": 604800},
		"inputFields":        fields, "steps": steps,
	})
	branches := make([]map[string]any, 0, 12)
	for _, field := range []string{"executionMode", "resultEvidenceProfile", "reworkPolicy", "name", "purpose", "coordinatorAgentRef", "instructions", "completionCriteria", "maxConcurrency", "timeoutSeconds", "inputFields", "steps"} {
		branches = append(branches, map[string]any{"required": []string{field}})
	}
	schema["anyOf"] = branches
	schema["allOf"] = workflowServerBounds()
	schema["description"] = workflowServerTextBudgetGuidance
	return schema
}

// scheduleUpdateInputSchema pins the current schedule ref and requires at least one
// of twelve editable keys. It describes bounds and enums without validating cron/timezone
// semantics, resolving a target or updating the durable schedule.
// scheduleUpdateInputSchema закрепляет текущий schedule ref и требует хотя бы один
// из двенадцати editable keys. Bounds/enums не проверяют cron/timezone semantics,
// не разрешают target и не меняют durable schedule.
func scheduleUpdateInputSchema(scheduleRef string) map[string]any {
	schema := objectSchema([]string{"scheduleRef"}, map[string]any{
		"scheduleRef": enumSchema(scheduleRef), "name": stringSchema(1, 160),
		"targetType": enumSchema("AGENT", "WORKFLOW"), "targetRef": opaqueRefSchema(),
		"preset":         enumSchema("HOURLY", "DAILY", "WEEKDAYS", "WEEKLY", "CUSTOM"),
		"cronExpression": stringSchema(0, 120), "timeOfDay": stringSchema(0, 5),
		"dayOfWeek": enumSchema("MONDAY", "TUESDAY", "WEDNESDAY", "THURSDAY", "FRIDAY", "SATURDAY", "SUNDAY"),
		"timezone":  stringSchema(1, 80), "input": map[string]any{"type": "object", "maxProperties": 100, "additionalProperties": true},
		"automationText": stringSchema(1, 32768), "sessionPolicy": enumSchema("NEW_EACH_RUN", "CONTINUE_ONE"),
		"notificationPolicy": enumSchema("CONTROL_CENTER_ONLY", "CONTROL_CENTER_AND_OPTIONAL_CHANNELS"),
	})
	branches := make([]map[string]any, 0, 12)
	for _, field := range []string{"name", "targetType", "targetRef", "preset", "cronExpression", "timeOfDay", "dayOfWeek", "timezone", "input", "automationText", "sessionPolicy", "notificationPolicy"} {
		branches = append(branches, map[string]any{"required": []string{field}})
	}
	schema["anyOf"] = branches
	return schema
}

// projectUpdateInputSchema permits sparse name, purpose or ru/en language edits
// for the supplied project-ref schema; version hydration and ownership stay server-owned.
// projectUpdateInputSchema допускает sparse name,purpose или ru/en language edits
// с переданной project-ref схемой; version hydration и владение остаются server-owned.
func projectUpdateInputSchema(projectRef map[string]any) map[string]any {
	schema := objectSchema([]string{"projectRef"}, map[string]any{
		"projectRef": projectRef,
		"name":       stringSchema(1, 120),
		"purpose":    stringSchema(1, 1000),
		"language":   enumSchema("ru", "en"),
	})
	schema["anyOf"] = []map[string]any{
		{"required": []string{"name"}},
		{"required": []string{"purpose"}},
		{"required": []string{"language"}},
	}
	return schema
}

// integrationGrantInputSchema pins an AGENT/WORKFLOW screen recipient when present,
// otherwise requires exactly one of those recipient keys. It describes approval policy
// and scope paths but creates no grant, approval or current connection authority.
// integrationGrantInputSchema закрепляет AGENT/WORKFLOW recipient экрана при наличии,
// иначе требует ровно один из этих recipient keys. Описание approval policy/scope paths
// не создаёт grant, approval и текущую connection authority.
func integrationGrantInputSchema(context *runtimecontract.RunnerAssistantContext) map[string]any {
	properties := map[string]any{
		"connectionRef": opaqueRefSchema(), "capabilityKey": capabilityKeySchema(), "agentRef": opaqueRefSchema(), "workflowRef": opaqueRefSchema(),
		"enabled":            map[string]any{"type": "boolean"},
		"approvalPolicy":     enumSchema("NONE", "HUMAN_EACH_EFFECT", "HUMAN_SCOPED"),
		"approvalScopePaths": map[string]any{"type": "array", "maxItems": 16, "uniqueItems": true, "items": stringSchema(1, 200)},
	}
	if context != nil && context.EntityRef != "" {
		switch context.EntityKind {
		case "AGENT":
			properties["agentRef"] = enumSchema(context.EntityRef)
			delete(properties, "workflowRef")
			return objectSchema([]string{"connectionRef", "capabilityKey", "agentRef", "enabled", "approvalPolicy"}, properties)
		case "WORKFLOW":
			properties["workflowRef"] = enumSchema(context.EntityRef)
			delete(properties, "agentRef")
			return objectSchema([]string{"connectionRef", "capabilityKey", "workflowRef", "enabled", "approvalPolicy"}, properties)
		}
	}
	schema := objectSchema([]string{"connectionRef", "capabilityKey", "enabled", "approvalPolicy"}, properties)
	schema["oneOf"] = []map[string]any{
		{"required": []string{"agentRef"}, "not": map[string]any{"required": []string{"workflowRef"}}},
		{"required": []string{"workflowRef"}, "not": map[string]any{"required": []string{"agentRef"}}},
	}
	return schema
}

// assistantOperationSchema derives action/version requirements from the closed local
// registry, retaining special archive/execute cases. It describes create before/after,
// versioned targets and selected=true, but server-hydrated kinds require only the compact
// four fields. Parameter maps are reused; advertised optional owner fields are not authority.
// assistantOperationSchema получает action/version requirements из закрытого локального
// реестра, сохраняя archive/execute cases. Описывает create before/after, versioned
// targets и selected=true, но server-hydrated kinds требуют лишь четыре compact fields.
// Parameter maps переиспользуются; опубликованные optional owner fields не дают authority.
func assistantOperationSchema(kind string, parameters map[string]any) map[string]any {
	// Discovery и нормализатор используют один закрытый реестр действий.
	action := assistantServerAction(kind)
	requiresVersion := action == "UPDATE"
	if kind == "ARCHIVE_AGENT" || kind == "ARCHIVE_WORKFLOW" {
		action, requiresVersion = "ARCHIVE", true
	} else if kind == "LAUNCH_RUN" || kind == "TEST_INTEGRATION_CONNECTION" {
		action = "EXECUTE"
		requiresVersion = kind == "TEST_INTEGRATION_CONNECTION"
	}
	targetRequired := []string{"kind", "name"}
	targetProperties := map[string]any{
		"kind": stringSchema(1, 80), "name": stringSchema(1, 300),
	}
	required := []string{"type", "action", "title", "summary", "target", "parameters", "selected"}
	if requiresVersion {
		targetRequired = append(targetRequired, "ref", "version")
		targetProperties["ref"] = opaqueRefSchema()
		targetProperties["version"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 9007199254740991}
		required = append(required, "expectedVersion")
	}
	before := map[string]any{"type": "object", "maxProperties": 100, "additionalProperties": true}
	after := map[string]any{"type": "object", "maxProperties": 100, "additionalProperties": true}
	if action == "CREATE" {
		before = objectSchema(nil, map[string]any{})
		after = parameters
	}
	serverHydrated := assistantServerHydratedOperation(kind)
	if !serverHydrated {
		required = append(required, "before", "after")
	}
	if serverHydrated {
		required = []string{"type", "title", "summary", "parameters"}
	}
	properties := map[string]any{
		"type": map[string]any{"const": kind}, "action": map[string]any{"const": action}, "title": stringSchema(1, 200),
		"summary": stringSchema(1, 500), "target": objectSchema(targetRequired, targetProperties),
		"parameters": parameters, "before": before, "after": after, "selected": map[string]any{"const": true},
	}
	if requiresVersion {
		properties["expectedVersion"] = map[string]any{"type": "integer", "minimum": 1, "maximum": 9007199254740991}
	}
	return objectSchema(required, properties)
}

// workflowServerTextBudgetGuidance discloses the owner-enforced cross-field byte constraint that JSON Schema maxLength cannot express; it never supplies execution authority.
// workflowServerTextBudgetGuidance раскрывает проверяемое владельцем межполевое ограничение байтов, невыразимое через JSON Schema maxLength, и не выдаёт полномочия исполнения.
const workflowServerTextBudgetGuidance = "For SERVER_DAG_V1, the total text budget is 8192 UTF-8 bytes (not Unicode characters), summed over decoded strings: name + purpose + instructions + completionCriteria + sum(steps[].name + steps[].purpose + steps[].expectedResult). Step purpose maps to draft.Steps[].Instructions. CREATE has no root instructions field, so it is empty; UPDATE counts the full resulting draft, including retained fields. JSON escaping/framing, keys, input metadata and result predicates are not counted. Individual field limits still apply. MANAGER_DRIVEN retains its existing limits. Overflow returns WORKFLOW_TEXT_BUDGET; shorten text without removing required predicates or authority checks."

// workflowInputSchema describes bounded creation fields, ordered steps, parallel-group
// forms, human-gate choices and a complete capability ceiling. It does not infer dependency
// edges, grant stage capabilities or launch work; supplied project/agent schemas are reused.
// workflowInputSchema описывает ограниченные create fields, ordered steps, parallel-group
// формы, human-gate choices и полный capability ceiling. Dependency edges не выводятся,
// stage capabilities не выдаются и работа не запускается; project/agent schemas общие.
func workflowInputSchema(projectRef, agentRef map[string]any) map[string]any {
	inputField := objectSchema([]string{"label", "valueType", "required", "options"}, map[string]any{
		"label": stringSchema(1, 160), "description": stringSchema(0, 500),
		"valueType": enumSchema("TEXT", "LONG_TEXT", "NUMBER", "BOOLEAN", "DATE", "SELECT"),
		"required":  map[string]any{"type": "boolean"},
		"options":   map[string]any{"type": "array", "maxItems": 50, "uniqueItems": true, "items": stringSchema(1, 160)},
	})
	step := objectSchema([]string{"name", "purpose", "agentRef", "parallel", "parallelGroup", "timeoutSeconds", "expectedResult", "humanGate", "gateDecisions", "requiredCapabilityKeys"}, map[string]any{
		"key": workflowStepKeySchema(), "dependsOn": map[string]any{"type": "array", "maxItems": 8, "uniqueItems": true, "items": workflowStepKeySchema()},
		"resultRequirements": workflowResultRequirementsSchema(),
		"name":               stringSchema(1, 160), "purpose": stringSchema(1, 1000), "agentRef": agentRef,
		"parallel": map[string]any{"type": "boolean"}, "parallelGroup": map[string]any{"oneOf": []map[string]any{
			{"type": "integer", "minimum": 0, "maximum": 50}, stringSchema(1, 80),
		}},
		"timeoutSeconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 86400}, "expectedResult": stringSchema(0, 1000),
		"humanGate": map[string]any{"type": "boolean"}, "gateDecisions": stringArraySchema(0, 4, []string{"APPROVE", "REJECT", "REQUEST_CHANGES", "CANCEL"}),
		"approvalTimeoutSeconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 604800},
		"requiredCapabilityKeys": map[string]any{"type": "array", "maxItems": 50, "uniqueItems": true, "items": capabilityKeySchema(), "description": "Complete stage capability ceiling, not additional requirements. Include needed platform keys and exact existing enabled integration keys of this step's agent. Empty denies all capabilities; this list never grants permissions."},
	})
	step["allOf"] = []map[string]any{{"if": map[string]any{"required": []string{"approvalTimeoutSeconds"}}, "then": map[string]any{"properties": map[string]any{"humanGate": map[string]any{"const": true}}}}}
	schema := objectSchema([]string{"projectRef", "name", "purpose", "coordinatorAgentRef", "steps"}, map[string]any{
		"executionMode":         enumSchema("MANAGER_DRIVEN", "SERVER_DAG_V1"),
		"reworkPolicy":          enumSchema("OWNER_APPROVED_UPSTREAM_V1"),
		"resultEvidenceProfile": enumSchema("GITHUB_REVIEW_QA_V1", "GITHUB_PDLC_V1"),
		"projectRef":            projectRef, "name": stringSchema(1, 160), "purpose": stringSchema(1, 1000), "coordinatorAgentRef": agentRef,
		"inputFields":    map[string]any{"type": "array", "maxItems": 100, "items": inputField},
		"steps":          map[string]any{"type": "array", "minItems": 1, "maxItems": 200, "items": step},
		"maxConcurrency": map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
		"timeoutSeconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 604800}, "completionCriteria": stringSchema(0, 2000),
	})
	schema["allOf"] = workflowCreationBounds()
	schema["description"] = "Optional GITHUB_PDLC_V1 selects SERVER-only wire4: REPOSITORY_FILE pins repository/branch/fileName and targetRef as an existing PR number, PR_COMMENT pins that same existing PR, and PULL_REQUEST requires targetRef plus a same-step REPOSITORY_FILE. Authors must create real native writes/comments and declared write/head/content receipts; this configuration contains no receipts or grants. ARTIFACT still saves genuine local files separately. Do not create a replacement PR or grant tools through resultRequirements. Merge/deploy retain independent Human Gates. Optional resultEvidenceProfile=GITHUB_REVIEW_QA_V1 is SERVER-only, selects strict publication wire3 and requires native COMMENT receipts for REVIEW and same-step application/json ARTIFACT evidenceKey for QA. Each REVIEW/QA subjectStepKey must be a direct predecessor with exactly one published PULL_REQUEST requirement; REVIEW/QA-only subjects and multiple PR predicates are rejected. QA report/log pins prove bytes and producing lineage, not automatic execution attestation; create one aggregate Issue only for real CHANGES_REQUIRED with captured findings. Omission preserves previous policy. " + workflowServerTextBudgetGuidance + " Omitted executionMode or MANAGER_DRIVEN retains legacy manager coordination; do not supply key, dependsOn or resultRequirements during legacy creation. SERVER_DAG_V1 requires every step to provide a stable key, explicit dependsOn and one to four typed resultRequirements. It permits at most 12 steps, 2 concurrent executions and 8 predecessors per step. Completion of a model turn alone does not satisfy a required artifact, pull request, review or release receipt. All predicates are checked by the owner before advancing. Optional reworkPolicy OWNER_APPROVED_UPSTREAM_V1 enables owner-approved return to exact published authors with fresh dependent rechecks; ARTIFACT_REVIEW requires subjectStepKey and subjectResultKey naming a published ARTIFACT. Narrative never routes rework."
	return schema
}

// scheduleInputSchema describes a schedule with an explicit task, session/notification
// policy and distinct agent/workflow target branches. Cron/timezone validity and scheduling
// remain owner concerns; the supplied target schema constrains only the agent branch.
// scheduleInputSchema описывает schedule с явной задачей, session/notification policy
// и отдельными agent/workflow target branches. Cron/timezone validity и запуск расписания
// решает owner; переданная target schema ограничивает только agent branch.
func scheduleInputSchema(projectRef, targetRef map[string]any) map[string]any {
	schema := objectSchema([]string{"projectRef", "name", "targetType", "targetRef", "preset", "timeOfDay", "timezone", "input", "automationText", "sessionPolicy", "notificationPolicy"}, map[string]any{
		"projectRef": projectRef, "name": stringSchema(1, 160), "targetType": enumSchema("AGENT", "WORKFLOW"), "targetRef": opaqueRefSchema(),
		"preset": enumSchema("HOURLY", "DAILY", "WEEKDAYS", "WEEKLY", "CUSTOM"), "cronExpression": stringSchema(0, 120), "timeOfDay": stringSchema(0, 5),
		"dayOfWeek": enumSchema("MONDAY", "TUESDAY", "WEDNESDAY", "THURSDAY", "FRIDAY", "SATURDAY", "SUNDAY"), "timezone": stringSchema(1, 80),
		"input":              map[string]any{"type": "object", "maxProperties": 100, "additionalProperties": true},
		"automationText":     stringSchema(1, 32768),
		"sessionPolicy":      enumSchema("NEW_EACH_RUN", "CONTINUE_ONE"),
		"notificationPolicy": enumSchema("CONTROL_CENTER_ONLY", "CONTROL_CENTER_AND_OPTIONAL_CHANNELS"),
	})
	schema["oneOf"] = assistantExecutionTargetBranches(targetRef)
	return schema
}

// runInputSchema describes launch intent with optional session/attachment-set locators,
// closed target-type branches and an open bounded input object. It does not resolve
// attachments, authorize continuation or launch the requested execution.
// runInputSchema описывает launch intent с optional session/attachment-set locators,
// закрытыми target-type branches и открытым ограниченным input object. Attachments
// не разрешаются, continuation не авторизуется и execution не запускается.
func runInputSchema(projectRef, targetRef map[string]any) map[string]any {
	schema := objectSchema([]string{"projectRef", "targetType", "targetRef", "title", "task", "input"}, map[string]any{
		"projectRef": projectRef, "targetType": enumSchema("AGENT", "WORKFLOW"), "targetRef": opaqueRefSchema(),
		"title": stringSchema(1, 240), "task": stringSchema(1, 32768), "sessionRef": opaqueRefSchema(),
		"input":            map[string]any{"type": "object", "maxProperties": 100, "additionalProperties": true},
		"attachmentSetRef": opaqueRefSchema(),
	})
	schema["oneOf"] = assistantExecutionTargetBranches(targetRef)
	return schema
}

// assistantExecutionTargetBranches separates the supplied agent-ref constraint from
// a syntactic workflow ref. Branches add no required keys themselves and resolve no target.
// assistantExecutionTargetBranches отделяет переданное agent-ref ограничение от формы
// workflow ref. Сами branches не требуют keys и не разрешают target.
func assistantExecutionTargetBranches(agentRef map[string]any) []map[string]any {
	return []map[string]any{
		{"properties": map[string]any{"targetType": map[string]any{"const": "AGENT"}, "targetRef": agentRef}},
		{"properties": map[string]any{"targetType": map[string]any{"const": "WORKFLOW"}, "targetRef": opaqueRefSchema()}},
	}
}

// textReviewTool selects existing chat text without accepting any replacement content or decision.
// textReviewTool выбирает текст чата без передачи замены или решения сотрудником.
func textReviewTool() map[string]any {
	return map[string]any{
		"name":        runtimecontract.TextReviewTool,
		"description": "Only when the user asks for human review of a text proposal, call once before finishing. CURRENT_FINAL selects your forthcoming final Markdown. Put only the proposal there. PREVIOUS_FINAL selects the preceding completed employee reply in this chat without retyping it. To exclude recommendations select only the requested inclusive line range, first_line and last_line as positive decimal strings. Do not guess the range. Purpose explains what is being reviewed. No external action is authorized.",
		"inputSchema": objectSchema([]string{"purpose", "source"}, map[string]any{
			"purpose": stringSchema(1, 240), "source": enumSchema("CURRENT_FINAL", "PREVIOUS_FINAL"),
			"first_line": stringSchema(1, 5), "last_line": stringSchema(1, 5),
		}),
	}
}

// objectSchema returns a closed object descriptor retaining the supplied properties
// map and nonnil required slice; nil is normalized to an empty JSON array for
// strict MCP clients. It performs no argument validation or defensive copy.
// objectSchema возвращает закрытый object descriptor с исходными properties map
// и required slice без nil: nil превращается в пустой JSON array для строгих
// MCP-клиентов. Проверки аргументов и защитного копирования нет.
func objectSchema(required []string, properties map[string]any) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "additionalProperties": false, "required": required, "properties": properties}
}

// stringSchema records the supplied length bounds as JSON Schema character limits;
// it does not check bound ordering, count bytes or validate a string value.
// stringSchema записывает переданные length bounds как JSON Schema character limits,
// не проверяя их порядок, byte count и само строковое значение.
func stringSchema(minimum, maximum int) map[string]any {
	return map[string]any{"type": "string", "minLength": minimum, "maxLength": maximum}
}

// opaqueRefSchema describes eight through 96 ASCII identifier characters only;
// prefix, existence, tenant membership and authority must be checked by the owner.
// opaqueRefSchema описывает лишь восемь–96 ASCII identifier characters; prefix,
// существование, tenant membership и authority проверяет owner.
func opaqueRefSchema() map[string]any {
	return map[string]any{"type": "string", "pattern": "^[A-Za-z0-9_-]{8,96}$", "maxLength": 96}
}

// capabilityKeySchema describes a lowercase capability key beginning with a letter
// or digit and capped at eighty characters; it does not prove registry membership or grants.
// capabilityKeySchema описывает lowercase capability key с начальной буквой/цифрой
// до восьмидесяти characters, не доказывая registry membership или grants.
func capabilityKeySchema() map[string]any {
	return map[string]any{"type": "string", "pattern": "^[a-z0-9][a-z0-9._-]{0,79}$", "maxLength": 80}
}

// enumSchema describes the supplied string choices without deduplication or copying
// their backing slice; constructing an enum neither validates choices nor grants access.
// enumSchema описывает переданные string choices без deduplication и копирования
// backing slice; создание enum не проверяет варианты и не выдаёт доступ.
func enumSchema(values ...string) map[string]any {
	return map[string]any{"type": "string", "enum": values}
}

// stringArraySchema describes a unique bounded array of the supplied string choices,
// retaining that choice slice; array bounds and candidate values are not evaluated here.
// stringArraySchema описывает unique bounded array переданных string choices, сохраняя
// их slice; array bounds и конкретные значения здесь не проверяются.
func stringArraySchema(minimum, maximum int, values []string) map[string]any {
	return map[string]any{"type": "array", "minItems": minimum, "maxItems": maximum, "uniqueItems": true,
		"items": map[string]any{"type": "string", "enum": values}}
}
