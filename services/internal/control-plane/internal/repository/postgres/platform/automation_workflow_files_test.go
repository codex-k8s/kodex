package platform

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// automationPublicationTx supplies accepted results and projects each requested version onto the same output path.
// automationPublicationTx предоставляет принятые результаты и помещает каждую запрошенную версию по одному пути.
type automationPublicationTx struct {
	pgx.Tx
	version entity.WorkflowVersion
	anchors []serverWorkflowAnchor
	files   []automationStepFile
}

// QueryRow limits the fixture to the terminal root used by the production file selection path.
// QueryRow ограничивает оснастку завершённым корнем, к которому обращается штатный выбор файлов.
func (tx *automationPublicationTx) QueryRow(_ context.Context, query string, _ ...any) pgx.Row {
	if query != automationFileWorkflow {
		panic("unexpected workflow publication lookup")
	}
	return workflowRepairRow{"root", tx.version}
}

// Query returns one visible row per bound pin, leaving all duplicate-path decisions to readAutomationSelections.
// Query возвращает по видимой строке на каждую привязку. Совпадения путей проверяет readAutomationSelections.
func (tx *automationPublicationTx) Query(_ context.Context, query string, args ...any) (pgx.Rows, error) {
	if query == queryWorkflowDispatchAnchors {
		return &gateCompletionRows{anchors: tx.anchors}, nil
	}
	if query != automationFileResults {
		panic("unexpected workflow publication query")
	}
	if err := json.Unmarshal(args[0].(pgx.StrictNamedArgs)["step_files"].([]byte), &tx.files); err != nil {
		return nil, err
	}
	rows := &automationPublicationRows{}
	for _, file := range tx.files {
		rows.rows = append(rows.rows, []any{file.Ref, file.Ref, int64(1), int64(1), "report.md", "text/markdown", int64(8),
			file.Digest, "AGENT_RESULT", "report.md", file.Revision, "fixture/report", "version", "etag", true})
	}
	return rows, nil
}

// automationPublicationRows reuses the bounded workflow iterator for the wider file projection.
// automationPublicationRows переиспользует ограниченный итератор процесса для расширенной проекции файла.
type automationPublicationRows struct{ workflowEvaluatorRows }

// Scan copies the current synthetic publication into the actual selection destinations.
// Scan копирует текущую тестовую публикацию в переменные штатного выбора.
func (rows *automationPublicationRows) Scan(dest ...any) error {
	return workflowRepairRow(rows.rows[rows.index-1]).Scan(dest...)
}

// TestAutomationWorkflowFilePublications accepts two result keys for one file and rejects genuinely ambiguous paths.
// TestAutomationWorkflowFilePublications допускает два ключа результата для одного файла и отклоняет неоднозначный путь.
func TestAutomationWorkflowFilePublications(t *testing.T) {
	for _, change := range []string{"alias", "artifact", "revision", "digest", "run"} {
		t.Run(change, func(t *testing.T) {
			first := entity.WorkflowAcceptedResult{Key: "primary", Kind: "ARTIFACT", ArtifactRef: "art_report", ArtifactRevision: "rev_report", Digest: strings.Repeat("a", 64)}
			second := first
			second.Key = "copy"
			switch change {
			case "artifact":
				second.ArtifactRef = "art_other"
			case "revision":
				second.ArtifactRevision = "rev_next"
			case "digest":
				second.Digest = strings.Repeat("b", 64)
			}
			tx := &automationPublicationTx{version: validWorkflowFixture()}
			tx.version.ExecutionMode = "SERVER_DAG_V1"
			results := [][]entity.WorkflowAcceptedResult{{first, second}}
			if change == "run" {
				results = [][]entity.WorkflowAcceptedResult{{first}, {second}}
			}
			tx.version.Steps = tx.version.Steps[:len(results)]
			for i, items := range results {
				step := &tx.version.Steps[i]
				for _, item := range items {
					step.ResultRequirements = append(step.ResultRequirements, entity.WorkflowResultRequirement{Key: item.Key, Kind: item.Kind, FileName: "report.md", MediaType: "text/markdown"})
				}
				receipt := entity.WorkflowAttemptResult{Accepted: true, Attempt: 1, RunRef: "run-" + step.Key, Results: items, Provenance: &entity.WorkflowCompletionProvenance{OriginNodeID: step.Key, RootRunID: "root"}}
				tx.anchors = append(tx.anchors, serverWorkflowAnchor{Key: step.Key, ID: step.Key, LatestAttempt: 1, GateApproved: step.HumanGateAfter, Receipts: []entity.WorkflowAttemptResult{receipt}})
			}
			got, err := readAutomationSelections(t.Context(), tx, scope{organizationID: "tenant", actorID: "actor", authorityProjectID: "project"}, "project", "root", []byte(`[{"path":"report.md"}]`), false)
			if change == "alias" {
				if err != nil || len(tx.files) != 1 || len(got) != 1 || got[0].pin.Ref != first.ArtifactRef || got[0].pin.RevisionRef != first.ArtifactRevision || got[0].pin.Path != "report.md" {
					t.Fatalf("one publication should resolve once, got %d: %v", len(got), err)
				}
			} else if len(tx.files) != 2 || !errors.Is(err, errs.ErrConflict) || got != nil {
				t.Fatal("distinct publications with one path were merged")
			}
		})
	}
}
