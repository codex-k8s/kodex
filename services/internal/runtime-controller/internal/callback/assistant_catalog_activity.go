package callback

import (
	"encoding/json"
	"slices"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

const (
	// assistantCatalogIndexMode marks a read of the supported operation index without expanding schemas.
	// assistantCatalogIndexMode обозначает чтение индекса доступных операций без развёртывания схем.
	assistantCatalogIndexMode = "INDEX"
	// assistantCatalogSchemasMode marks an explicit operation schema request, including an invalid selection.
	// assistantCatalogSchemasMode обозначает явный запрос схем операций, включая недопустимый выбор.
	assistantCatalogSchemasMode = "OPERATION_SCHEMAS"
	// assistantCatalogDefinitionsKind is the closed activity label for the definition lookup selector.
	// assistantCatalogDefinitionsKind задаёт закрытую метку активности для поиска определений интеграций.
	assistantCatalogDefinitionsKind = "INTEGRATION_DEFINITIONS"
)

// assistantCatalogOperationSelection checks the bounded operation list against the same turn-scoped catalog that the runner uses.
// assistantCatalogOperationSelection проверяет ограниченный список операций по тому же каталогу текущего хода, который использует runner.
func assistantCatalogOperationSelection(raw any, allowed []string) ([]string, error) {
	values, ok := raw.([]any)
	if !ok || len(values) > maximumAssistantDiscoveredSchemas {
		return nil, errAssistantCatalogSelection
	}
	selected := make([]string, 0, len(values))
	for _, value := range values {
		kind, ok := value.(string)
		if !ok || !slices.Contains(allowed, kind) || slices.Contains(selected, kind) {
			return nil, errAssistantCatalogSelection
		}
		selected = append(selected, kind)
	}
	return selected, nil
}

// assistantCatalogActivityParameters keeps only the request mode and approved operation names in the tool journal.
// assistantCatalogActivityParameters оставляет в журнале инструмента только режим запроса и допущенные названия операций.
func assistantCatalogActivityParameters(input runtimecontract.RunnerInput, arguments map[string]any) map[string]any {
	parameters := make(map[string]any)
	if !onlyKeys(arguments, "operation_types", "agent_query", "agent_offset", "definition_query", "definition_offset") {
		return parameters
	}
	if _, definitions := arguments["definition_query"]; definitions {
		parameters["catalogKind"] = assistantCatalogDefinitionsKind
	} else if _, offsetOnly := arguments["definition_offset"]; offsetOnly {
		return parameters
	}

	if raw, exists := arguments["operation_types"]; exists {
		selected, err := assistantCatalogOperationSelection(raw, assistantOperationTypes(input))
		if err != nil {
			parameters["catalogMode"] = assistantCatalogSchemasMode
			return parameters
		}
		if len(selected) != 0 {
			names := make([]any, len(selected))
			for index, name := range selected {
				names[index] = name
			}
			parameters["catalogMode"], parameters["operationTypes"] = assistantCatalogSchemasMode, names
			return parameters
		}
	}
	if len(parameters) == 0 {
		parameters["catalogMode"] = assistantCatalogIndexMode
	}
	return parameters
}

// assistantCatalogActivityResult records only the operation count and actual returned schema names from a successful index or schema request.
// assistantCatalogActivityResult записывает только число операций и названия фактически возвращённых схем из успешного запроса индекса или схем.
func assistantCatalogActivityResult(input runtimecontract.RunnerInput, parameters map[string]any, result any) string {
	catalog, ok := result.(map[string]any)
	if !ok || catalog == nil {
		return toolProjectionUnavailable
	}
	types, typesOK := catalog["operation_types"].([]string)
	schemas, schemasOK := catalog["operation_schemas"].([]map[string]any)
	allowed := assistantOperationTypes(input)
	if !typesOK || !schemasOK || !slices.Equal(types, allowed) || len(schemas) > len(types) {
		return toolProjectionUnavailable
	}
	requested, _ := parameters["operationTypes"].([]any)
	returned := make([]string, 0, len(schemas))
	for _, schema := range schemas {
		properties, _ := schema["properties"].(map[string]any)
		constant, _ := properties["type"].(map[string]any)
		kind, _ := constant["const"].(string)
		if !slices.Contains(requested, any(kind)) {
			return toolProjectionUnavailable
		}
		if !slices.Contains(returned, kind) {
			returned = append(returned, kind)
		}
	}
	receipt, _ := json.Marshal(struct {
		Kind                    string   `json:"kind"`
		Version                 int      `json:"version"`
		AvailableOperationCount int      `json:"availableOperationCount"`
		ReturnedOperationTypes  []string `json:"returnedOperationTypes"`
	}{"assistant_configuration_catalog", 1, len(types), returned})
	return string(receipt)
}
