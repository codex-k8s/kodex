package integrationpackage

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// TestJiraDescriptionContract keeps source identity server-owned and exposes exactly one ticket and proposal for each approval.
// TestJiraDescriptionContract оставляет версию источника серверу и разрешает согласовать только одну задачу и одно предложение.
func TestJiraDescriptionContract(t *testing.T) {
	packages, err := LoadShipped()
	if err != nil {
		t.Fatal(err)
	}
	capability, ok := packages["jira-server-dc"].Capability(JiraDescriptionUpdate)
	if !ok || !slices.Equal(capability.AllowedApprovalPolicies, []string{"HUMAN_EACH_EFFECT"}) {
		t.Fatal("Jira edit lacks mandatory approval")
	}
	raw, err := capability.InputSchema()
	var schema struct {
		Properties           map[string]any
		Required             []string
		AdditionalProperties bool
	}
	if err != nil || json.Unmarshal(raw, &schema) != nil || schema.AdditionalProperties || len(schema.Properties) != 3 || len(schema.Required) != 3 {
		t.Fatal("unexpected Jira edit input schema", err)
	}
	for _, field := range []string{"issue_key", "source_receipt_ref", "description_wiki"} {
		if schema.Properties[field] == nil || !slices.Contains(schema.Required, field) {
			t.Fatal("missing required input", field)
		}
	}
	if _, ok := legacyPolicyPackage(t, "jira-server-dc", "1.5.0").Capability(JiraDescriptionUpdate); ok {
		t.Fatal("historical connection gained edit authority")
	}
}

// TestJiraWikiDescription checks project-only configuration, unsupported markup and both UTF-16 and UTF-8 limits.
// TestJiraWikiDescription проверяет привязку к проекту, недопустимую разметку и ограничения UTF-16 и UTF-8.
func TestJiraWikiDescription(t *testing.T) {
	config := map[string]string{"description_renderer": "WIKI", "description_limit": "3", "project_key": "DEMO"}
	if JiraDescriptionLimit(config) != 3 || !ValidJiraWikiDescription("☀🌙", 3) || ValidJiraWikiDescription("☀🌙", 2) || !ValidJiraWikiDescription("* [Ссылка|https://example.invalid]\n||A||B||\n|1|2|", 100) {
		t.Fatal("valid Jira Wiki or UTF-16 limit mishandled")
	}
	for field, bad := range map[string]string{"description_renderer": "", "description_limit": "0", "scope_kind": "INSTANCE", "project_key": ""} {
		prior := config[field]
		config[field] = bad
		if JiraDescriptionLimit(config) != 0 {
			t.Fatal("unsupported configuration", field)
		}
		config[field] = prior
	}
	for _, text := range []string{" ", "A\r\nB", "[A](https://example.invalid)", "## Heading", "**Bold**", "|---|---|", "<p>", "{macro}", strings.Repeat("Ю", 8193)} {
		if ValidJiraWikiDescription(text, 20000) {
			t.Fatal("unsupported text admitted")
		}
	}
}
