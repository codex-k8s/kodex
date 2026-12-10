package main

import (
	_ "embed"
	"testing"

	"github.com/pressly/goose/v3"
)

// queuedWorkflowInitialStepDefinition reads the complete trigger and function metadata apart from
// the function body, whose checksum is compared independently.
// queuedWorkflowInitialStepDefinition читает полные метаданные триггера и функции отдельно
// от её тела, для которого сверяется контрольная сумма.
//
//go:embed testdata/workflow_queued_initial_step_definition.sql
var queuedWorkflowInitialStepDefinition string

// TestWorkflowQueuedInitialStepUpgrade checks an actual forward upgrade followed by replay. Only
// the function body changes, while the trigger, ACL, execution mode and function identity remain stable.
// TestWorkflowQueuedInitialStepUpgrade проверяет фактическое обновление схемы и его повтор. Меняется
// тело функции, сохраняются триггер, ACL, режим исполнения и идентификатор функции.
func TestWorkflowQueuedInitialStepUpgrade(t *testing.T) {
	ctx, database, observer := newWorkflowUpgradeDatabase(t)
	if err := goose.UpToContext(ctx, database, "migrations", 20261209001400); err != nil {
		t.Fatal("prepare queued workflow predecessor", err)
	}
	var before, beforeTrigger, digest string
	if err := observer.QueryRow(ctx, queuedWorkflowInitialStepDefinition).Scan(&before, &digest, &beforeTrigger); err != nil ||
		digest != "ba0116973da3d92b6720e45cb5973c0f" {
		t.Fatal("read exact queued workflow predecessor definition", err)
	}
	for i := 0; i < 2; i++ {
		if err := goose.UpToContext(ctx, database, "migrations", 20261210000100); err != nil {
			t.Fatal("migrate queued workflow initial step", err)
		}
		var after, afterTrigger string
		if err := observer.QueryRow(ctx, queuedWorkflowInitialStepDefinition).Scan(&after, &digest, &afterTrigger); err != nil ||
			after != before || afterTrigger != beforeTrigger || digest != "6bdd5b45cbd052c4be9df9f4066d1833" {
			t.Fatal("queued workflow migration changed the function or trigger outside the approved body", err)
		}
	}
}
