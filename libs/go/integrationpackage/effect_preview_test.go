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
	fields, err := capability.EffectPreviewInputs()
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
		if _, err := current.EffectPreviewInputs(); err == nil {
			t.Errorf("accepted invalid presentation metadata for %s", invalid.Key)
		}
	}
}
