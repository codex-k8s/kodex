package platform

import (
	"errors"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// TestWorkflowConfluenceSlotSeparatesTargets проверяет идентичность цели и независимый digest тела.
func TestWorkflowConfluenceSlotSeparatesTargets(t *testing.T) {
	tests := []struct {
		operation string
		target    map[string]any
		field     string
		change    any
	}{
		{"confluence.page.create", map[string]any{"space_key": "DOCS", "parent_id": "100", "title": "Design"}, "title", "Checklist"},
		{"confluence.page.update", map[string]any{"page_id": "100", "expected_version": 1}, "expected_version", 2},
		{"confluence.page.comment.create", map[string]any{"page_id": "100"}, "page_id", "101"},
		{"confluence.page.comment.inline.create", map[string]any{"page_id": "100", "expected_version": 1, "original_selection": "Design"}, "original_selection", "Checklist"},
		{"confluence.page.comment.reply", map[string]any{"page_id": "100", "parent_comment_id": "200", "location": "footer"}, "parent_comment_id", "201"},
	}
	for _, test := range tests {
		t.Run(test.operation, func(t *testing.T) {
			step := entity.WorkflowStep{RequiredCapabilityKeys: []string{test.operation}}
			test.target["body"] = "One"
			first := asJSON(test.target)
			want, err := workflowConfluenceSlot(step, "confluence-server-dc", test.operation, "HUMAN_EACH_EFFECT", nil, first)
			if err != nil || want == "" {
				t.Fatalf("первый выбор слота: %q, %v", want, err)
			}
			test.target["body"] = "Two"
			modified := asJSON(test.target)
			got, err := workflowConfluenceSlot(step, "confluence-server-dc", test.operation, "HUMAN_EACH_EFFECT", nil, modified)
			if err != nil || got != want {
				t.Fatalf("изменение тела выбирает другой слот: %q, %v", got, err)
			}
			firstDigest, err := workflowEffectSemanticDigest(want, test.operation, "test-scope", first)
			if err != nil {
				t.Fatal(err)
			}
			newDigest, err := workflowEffectSemanticDigest(want, test.operation, "test-scope", modified)
			if err != nil || newDigest == firstDigest {
				t.Fatalf("изменение тела не обнаружено журналом: %q, %v", newDigest, err)
			}
			test.target[test.field] = test.change
			got, err = workflowConfluenceSlot(step, "confluence-server-dc", test.operation, "HUMAN_EACH_EFFECT", nil, asJSON(test.target))
			if err != nil || got == want || got == "" {
				t.Fatalf("смена цели не выбирает новый слот: %q, %v", got, err)
			}
		})
	}
}

// TestWorkflowConfluenceSlotRequiresDeclaredHumanEffect проверяет границы опубликованного шага.
func TestWorkflowConfluenceSlotRequiresDeclaredHumanEffect(t *testing.T) {
	const operation = "confluence.page.update"
	declared := entity.WorkflowStep{RequiredCapabilityKeys: []string{operation, "confluence.page.delete"}}
	input := asJSON(map[string]any{"page_id": "100", "expected_version": 1})
	for _, policy := range []string{"NONE", "HUMAN_SCOPED"} {
		if _, err := workflowConfluenceSlot(declared, "confluence-server-dc", operation, policy, nil, input); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("политика %s: %v", policy, err)
		}
	}
	if _, err := workflowConfluenceSlot(entity.WorkflowStep{}, "confluence-server-dc", operation, "HUMAN_EACH_EFFECT", nil, input); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("необъявленная операция: %v", err)
	}
	if _, err := workflowConfluenceSlot(declared, "confluence-server-dc", "confluence.page.delete", "HUMAN_EACH_EFFECT", nil, input); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("удаление страницы: %v", err)
	}
	if _, err := workflowConfluenceSlot(declared, "confluence-server-dc", operation, "HUMAN_EACH_EFFECT", nil, asJSON(map[string]any{"page_id": "100"})); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("обновление без версии: %v", err)
	}
	if key, err := workflowConfluenceSlot(declared, "confluence", operation, "HUMAN_EACH_EFFECT", nil, input); key != "" || err != nil {
		t.Fatalf("другой пакет: %q, %v", key, err)
	}
}
