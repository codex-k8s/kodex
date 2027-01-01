package platform

import (
	"context"
	_ "embed"
	"errors"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/jackc/pgx/v5"
)

// automationFileWorkflow reads the published DAG only for a visible, successful root.
// automationFileWorkflow читает опубликованный граф только у доступного успешно завершённого процесса.
//
//go:embed sql/automation_files__workflow.sql
var automationFileWorkflow string

// automationStepFile binds an accepted revision to its physical run. It never grants access.
// automationStepFile связывает принятую редакцию с физическим запуском, не выдавая право доступа.
type automationStepFile struct {
	Run      string `json:"run"`
	Ref      string `json:"ref"`
	Revision string `json:"revision"`
	Digest   string `json:"digest"`
}

// automationStepFiles uses the dispatcher's current acceptance decisions, including rework and gates.
// A model declaration, a historical approval and the mere presence of a file are insufficient.
// automationStepFiles учитывает текущие решения планировщика, включая доработки и согласования.
// Объявление модели, старое согласование и наличие файла сами по себе не разрешают его выдачу.
func automationStepFiles(ctx context.Context, tx pgx.Tx, current scope, run string) ([]automationStepFile, error) {
	var root serverWorkflowRoot
	files := []automationStepFile{}
	err := tx.QueryRow(ctx, automationFileWorkflow, pgx.StrictNamedArgs{"organization_id": current.organizationID, "project_id": current.authorityProjectID, "actor_id": current.actorID, "run_ref": run}).Scan(&root.ID, &root.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return files, nil
	}
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	if !validWorkflowVersion(root.Version) {
		return nil, errs.ErrConflict
	}
	anchors, err := readServerWorkflowAnchorsTx(ctx, tx, current, &root)
	if err != nil {
		return nil, err
	}
	effective := effectiveServerWorkflowResults(&root, anchors)
	// Two result keys may name the same publication. Keep distinct versions for the path ambiguity check.
	// Два ключа результата могут указывать на одну публикацию. Разные версии сохраняем для проверки неоднозначности пути.
	seen := make(map[automationStepFile]bool)
	for _, step := range root.Version.Steps {
		receipt, ok := effective[step.Key]
		if !ok || receipt.Provenance.RootRunID != root.ID {
			return nil, errs.ErrConflict
		}
		for _, result := range receipt.Results {
			if result.Kind != "ARTIFACT" {
				continue
			}
			file := automationStepFile{Run: receipt.RunRef, Ref: result.ArtifactRef, Revision: result.ArtifactRevision, Digest: "sha256:" + result.Digest}
			if !seen[file] {
				seen[file] = true
				files = append(files, file)
			}
		}
	}
	return files, nil
}
