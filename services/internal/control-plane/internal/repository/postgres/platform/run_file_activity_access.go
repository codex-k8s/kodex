package platform

import (
	"context"
	_ "embed"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// queryRunFileActivityAccess checks a page of file calls against the viewer in the history snapshot.
// queryRunFileActivityAccess сверяет страницу файловых вызовов с правами читателя в снимке истории.
//
//go:embed sql/run_file_activity_access.sql
var queryRunFileActivityAccess string

// fileActivityCheck binds a single history row to its immutable catalog and optional exact page.
// fileActivityCheck привязывает строку истории к неизменяемому каталогу и точной странице при её наличии.
type fileActivityCheck struct {
	Index      int                                  `json:"idx"`
	RunRef     string                               `json:"root_ref"`
	NodeRef    string                               `json:"node_ref"`
	CatalogRef string                               `json:"catalog_ref"`
	Purpose    string                               `json:"purpose"`
	Receipt    *runtimecontract.FileReadPageReceipt `json:"receipt"`
}

// fileReadHasReceipt separates structured reads from older status-only records.
// Unknown payloads also require verification and fail closed if malformed.
// fileReadHasReceipt отделяет чтения с квитанцией от старых записей со статусом.
// Неизвестный результат также требует проверки и при ошибке скрывается.
func fileReadHasReceipt(call *entity.RunToolCall) bool {
	if call.Tool != runtimecontract.FileToolRead {
		return false
	}
	switch call.SafeResult {
	case "", "read_file:completed", "completed", "COMPLETED", "TOOL_UNAVAILABLE", "CANCELLED", "FAILED":
		return false
	default:
		return true
	}
}

// restrictFileActivity drops file metadata without erasing the tool's lifecycle or stored history.
// restrictFileActivity скрывает метаданные файла, сохраняя ход вызова и исходную историю.
func restrictFileActivity(call *entity.RunToolCall) {
	call.SafeParameters = map[string]any{"activityRestricted": true}
	call.SafeResult = ""
	call.GrantRef = ""
}

// projectFileActivity verifies file metadata once per history page. The viewer can keep a
// read receipt only while the exact file remains downloadable. Unreferenced list details
// are private to the initiator and require visibility of the captured catalog purpose.
// projectFileActivity проверяет сведения о файлах одним запросом на страницу истории.
// Квитанция чтения доступна, пока читатель может скачать точную версию. Детали списка
// без ссылок доступны инициатору при видимости всего назначения закреплённого каталога.
func projectFileActivity(ctx context.Context, tx pgx.Tx, current scope, initiator bool, events []entity.RunEvent) error {
	var checks []fileActivityCheck
	for i := range events {
		event := &events[i]
		tool := event.ToolCall
		if tool == nil || !runtimecontract.IsRuntimeFileTool(tool.Tool) {
			continue
		}
		purpose, _ := tool.SafeParameters["purpose"].(string)
		check := fileActivityCheck{Index: i, RunRef: event.RunRef, NodeRef: event.NodeRef, CatalogRef: tool.GrantRef, Purpose: purpose}
		if fileReadHasReceipt(tool) {
			page, err := runtimecontract.ParseFileReadPageReceipt(tool.SafeResult)
			if err != nil || tool.State != "SUCCEEDED" || page.CatalogRef != tool.GrantRef || page.Purpose != purpose || tool.Revision < 2 || len(commonToolParameters(tool.SafeParameters)) != 1 {
				restrictFileActivity(tool)
				continue
			}
			check.Receipt = &page
		} else if !initiator || tool.SafeParameters[runtimecontract.UserActivityKey] == nil {
			continue
		}
		checks = append(checks, check)
	}
	if len(checks) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, queryRunFileActivityAccess, pgx.StrictNamedArgs{
		"checks": asJSON(checks), "organization_id": current.organizationID, "actor_id": current.actorID, "authority_project": current.authorityProjectID,
	})
	if err != nil {
		return errs.ErrUnavailable
	}
	defer rows.Close()
	allowed := make([]bool, len(events))
	for rows.Next() {
		var index int
		if rows.Scan(&index) != nil || index < 0 || index >= len(events) {
			return errs.ErrUnavailable
		}
		allowed[index] = true
	}
	if rows.Err() != nil {
		return errs.ErrUnavailable
	}
	for _, check := range checks {
		if !allowed[check.Index] {
			restrictFileActivity(events[check.Index].ToolCall)
		}
	}
	return nil
}
