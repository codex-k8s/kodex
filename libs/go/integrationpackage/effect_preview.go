package integrationpackage

import (
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
)

// EffectPreviewField defines how to display one typed operation input. Its position in the package list sets its order.
// EffectPreviewField задаёт отображение одного типизированного параметра операции. Позиция в списке пакета определяет порядок.
type EffectPreviewField struct {
	Key       string `yaml:"key" json:"key"`
	Label     string `yaml:"label" json:"label"`
	Format    string `yaml:"format" json:"format"`
	Important bool   `yaml:"important" json:"important"`
}

// EffectPreviewInput combines versioned presentation with the exact input schema's type and presence requirements.
// EffectPreviewInput объединяет версионированное отображение с типом и обязательностью из точной схемы ввода.
type EffectPreviewInput struct {
	EffectPreviewField
	Type     string
	Required bool
}

// EffectPreviewInputs resolves the package's ordered overrides and lists remaining inputs in schema order.
// EffectPreviewInputs разрешает упорядоченные настройки пакета и добавляет остальные параметры в порядке схемы.
func (capability Capability) EffectPreviewInputs(metadata Metadata) ([]EffectPreviewInput, error) {
	fields, err := capability.effectPreviewSchemaFields()
	if err != nil || len(fields) > 64 || len(capability.PreviewFields) > len(fields) {
		return nil, errors.New("integration preview schema is invalid")
	}
	ordered := make([]EffectPreviewInput, 0, len(fields))
	seen := make(map[string]bool, len(capability.PreviewFields))
	for _, preview := range capability.PreviewFields {
		index := slices.IndexFunc(fields, func(field Field) bool { return field.Key == preview.Key })
		if index < 0 || seen[preview.Key] || ProtectedEffectPreviewKey(preview.Key) ||
			!validDisplayText(preview.Label, 120) || strings.TrimSpace(preview.Label) == "" {
			return nil, errors.New("integration preview field is invalid")
		}
		field := fields[index]
		if !oneOf(preview.Format, "SHORT_TEXT", "MULTILINE", "MARKDOWN", "CODE", "STRUCTURED") ||
			oneOf(preview.Format, "MARKDOWN", "CODE", "MULTILINE") && field.Type != "STRING" {
			return nil, errors.New("integration preview format does not match its field")
		}
		seen[preview.Key] = true
		ordered = append(ordered, EffectPreviewInput{EffectPreviewField: preview, Type: field.Type, Required: field.Required})
	}
	for _, field := range fields {
		if seen[field.Key] {
			continue
		}
		presentation := EffectPreviewField{Key: field.Key, Label: field.Label, Format: "SHORT_TEXT"}
		switch {
		case field.Key == "body" && field.Type == "STRING" && shippedGitHubMarkdownBody(metadata, capability.Operation):
			presentation.Format, presentation.Important = "MARKDOWN", true
		case capability.Operation == "ssh.execute" && field.Key == "command":
			presentation.Format, presentation.Important = "CODE", true
		case kubernetesInputCapability(capability) && (field.Key == "body" || field.Key == "options"):
			// Patches may be objects or arrays. Never approve a hidden change.
			// Изменение бывает объектом или массивом. Скрытое изменение нельзя согласовать.
			presentation.Format, presentation.Important = "STRUCTURED", true
		case oneOf(field.Type, "OBJECT", "ARRAY", "NUMBER"):
			presentation.Format = "STRUCTURED"
		case field.Type == "STRING" && field.MaximumLength > 256:
			presentation.Format = "MULTILINE"
		}
		ordered = append(ordered, EffectPreviewInput{EffectPreviewField: presentation, Type: field.Type, Required: field.Required})
	}
	return ordered, nil
}

// shippedGitHubMarkdownBody recognizes body inputs whose GitHub operations treat them as Markdown,
// including previous copies of the shipped package whose digests must stay immutable.
// shippedGitHubMarkdownBody распознаёт поля тела, которые операции GitHub обрабатывают как Markdown,
// включая ранее поставленные пакеты с неизменяемыми дайджестами.
func shippedGitHubMarkdownBody(metadata Metadata, operation string) bool {
	if metadata.Key != "github" || metadata.Origin != Origin {
		return false
	}
	switch operation {
	case "github.issue.create", "github.issue.update",
		"github.issue.comment.create", "github.issue.comment.update",
		"github.pull_request.create", "github.pull_request.update",
		"github.pull_request.comment.create", "github.pull_request.comment.update",
		"github.pull_request.review.create":
		return true
	default:
		return false
	}
}

// effectPreviewSchemaFields reads exact top-level properties of imported operations without inventing fields from the request.
// effectPreviewSchemaFields читает точные свойства импортированной операции без построения полей из запроса.
func (capability Capability) effectPreviewSchemaFields() ([]Field, error) {
	var encoded []byte
	var err error
	switch {
	case kubernetesInputCapability(capability):
		encoded, err = capability.InputSchema()
	case capability.OpenAPI != nil:
		encoded, err = json.Marshal(capability.OpenAPI.InputSchema)
	default:
		return capability.InputFields, nil
	}
	if err != nil {
		return nil, err
	}
	var schema struct {
		Properties map[string]struct {
			Type  string `json:"type"`
			Title string `json:"title"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(encoded, &schema); err != nil {
		return nil, err
	}
	fields := make([]Field, 0, len(schema.Properties))
	for key, property := range schema.Properties {
		fields = append(fields, Field{Key: key, Label: property.Title, Type: strings.ToUpper(property.Type), Required: slices.Contains(schema.Required, key)})
	}
	sort.Slice(fields, func(i, j int) bool { return fields[i].Key < fields[j].Key })
	return fields, nil
}

// ProtectedEffectPreviewKey reserves sensitive values for their dedicated bounded projections.
// ProtectedEffectPreviewKey оставляет чувствительные значения за их специализированными ограниченными проекциями.
func ProtectedEffectPreviewKey(key string) bool {
	key = strings.ToLower(key)
	for _, part := range []string{"credential", "password", "token", "header", "secret", "authorization", "cookie", "attachment", "base64", "workflow_inputs"} {
		if strings.Contains(key, part) {
			return true
		}
	}
	return false
}
