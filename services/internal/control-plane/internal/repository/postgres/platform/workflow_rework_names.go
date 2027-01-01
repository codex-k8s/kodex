package platform

import (
	"context"
	_ "embed"
	"strings"
	"unicode"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// queryWorkflowReworkNames joins the pinned workflow and original nodes for one already visible gate.
// It checks workflow and agent permissions independently; missing access yields no label.
// queryWorkflowReworkNames связывает закреплённый процесс с исходными узлами доступного решения.
// Права на процесс и сотрудников проверяются раздельно. Недоступные имена пропускаются.
//
//go:embed sql/workflow_rework_names.sql
var queryWorkflowReworkNames string

// projectWorkflowReworkNames adds human-readable labels before manager prose on actor reads only.
// It never persists names, changes the step plan, or copies them to events or command results.
// projectWorkflowReworkNames ставит названия перед текстом менеджера при чтении от лица пользователя.
// Они не сохраняются, не меняют план и не передаются в события или результаты команд.
func projectWorkflowReworkNames(ctx context.Context, runner queryRunner, current scope, gate *entity.OwnerGate) error {
	rows, err := runner.Query(ctx, queryWorkflowReworkNames, current.organizationID, gate.Ref, gate.RunRef, current.actorID, current.authorityProjectID)
	if err != nil {
		return errs.ErrUnavailable
	}
	defer rows.Close()
	var labels []string
	for rows.Next() {
		var key, name, agent string
		if rows.Scan(&key, &name, &agent) != nil {
			return errs.ErrUnavailable
		}
		labels = append(labels, "- "+workflowReworkLabel(key, 96)+" · "+workflowReworkLabel(name, 60)+" · "+workflowReworkLabel(agent, 60))
	}
	if rows.Err() != nil {
		return errs.ErrUnavailable
	}
	if len(labels) != 0 {
		gate.ContextSummary = truncate(strings.Join(labels, "\n")+"\n\n"+gate.ContextSummary, 4000)
	}
	return nil
}

// workflowReworkLabel confines a user-provided title to one inline code span in Markdown.
// It strips direction controls and quotes embedded backticks before applying the rune budget.
// workflowReworkLabel ограничивает введённое название одним фрагментом кода в Markdown.
// Убирает управляющие символы направления и заменяет обратные кавычки до ограничения длины.
func workflowReworkLabel(value string, limit int) string {
	safe := strings.Map(func(r rune) rune {
		switch {
		case r == '`':
			return '’'
		case unicode.Is(unicode.Cf, r):
			return -1
		case unicode.IsControl(r):
			return ' '
		default:
			return r
		}
	}, value)
	return "`" + truncate(strings.Join(strings.Fields(safe), " "), limit) + "`"
}
