package integrationpackage

import "testing"

// TestEffectPreviewInputsOrdersMetadataOverTheTypedSchema checks versioned order and rejects
// presentation metadata that cannot safely describe a declared input.
// TestEffectPreviewInputsOrdersMetadataOverTheTypedSchema проверяет версионированный порядок
// и отклоняет метаданные, которые нельзя безопасно применить к объявленному параметру.
func TestEffectPreviewInputsOrdersMetadataOverTheTypedSchema(t *testing.T) {
	capability := Capability{
		InputFields: []Field{
			{Key: "count", Type: "INTEGER", Required: true},
			{Key: "notes", Type: "STRING"},
			{Key: "api_token", Type: "STRING"},
		},
		PreviewFields: []EffectPreviewField{{Key: "notes", Label: "Notes", Format: "MARKDOWN", Important: true}},
	}
	fields, err := capability.EffectPreviewInputs(Metadata{})
	if err != nil || len(fields) != 3 || fields[0].Key != "notes" || !fields[0].Important ||
		fields[1].Key != "count" || fields[1].Type != "INTEGER" || !fields[1].Required {
		t.Fatalf("unexpected ordered effect projection: %v, %v", fields, err)
	}
	for _, invalid := range []EffectPreviewField{
		{Key: "notes", Label: "Duplicate", Format: "SHORT_TEXT"},
		{Key: "count", Label: "Unsupported Markdown", Format: "MARKDOWN"},
		{Key: "api_token", Label: "Protected value", Format: "SHORT_TEXT"},
		{Key: "unknown", Label: "Unknown input", Format: "SHORT_TEXT"},
	} {
		current := capability
		current.PreviewFields = append([]EffectPreviewField{invalid}, capability.PreviewFields...)
		if _, err := current.EffectPreviewInputs(Metadata{}); err == nil {
			t.Errorf("accepted invalid presentation metadata for %s", invalid.Key)
		}
	}
}

// TestGitHubMarkdownDefaultsRequireShippedMetadata checks exact operation fallback and explicit package overrides.
// TestGitHubMarkdownDefaultsRequireShippedMetadata проверяет точный выбор операции и приоритет явного описания пакета.
func TestGitHubMarkdownDefaultsRequireShippedMetadata(t *testing.T) {
	metadata := Metadata{Key: "github", Origin: Origin}
	capability := Capability{
		Operation:   "github.pull_request.review.create",
		InputFields: []Field{{Key: "body", Type: "STRING", MaximumLength: 32768}},
	}
	for _, test := range []struct {
		name      string
		metadata  Metadata
		operation string
		override  []EffectPreviewField
		want      string
	}{
		{name: "shipped review", metadata: metadata, operation: capability.Operation, want: "MARKDOWN"},
		{name: "managed definition", metadata: Metadata{Key: "github", Origin: OriginUI}, operation: capability.Operation, want: "MULTILINE"},
		{name: "unknown operation", metadata: metadata, operation: "github.repository.content.create", want: "MULTILINE"},
		{name: "declared override", metadata: metadata, operation: capability.Operation, override: []EffectPreviewField{{Key: "body", Label: "Body", Format: "CODE"}}, want: "CODE"},
	} {
		t.Run(test.name, func(t *testing.T) {
			current := capability
			current.Operation, current.PreviewFields = test.operation, test.override
			fields, err := current.EffectPreviewInputs(test.metadata)
			if err != nil || len(fields) != 1 || fields[0].Format != test.want {
				t.Fatalf("unexpected body format: %v, %v", fields, err)
			}
		})
	}
}
