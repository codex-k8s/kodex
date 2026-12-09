package platform

import (
	"context"
	_ "embed"
	"errors"
	"net/url"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// queryChatIconCurrentRevision locks the authorized artifact head and rechecks the exact image revision.
// queryChatIconCurrentRevision блокирует проверенный head файла и повторно допускает точную версию изображения.
//
//go:embed sql/chat_icon_current_revision.sql
var queryChatIconCurrentRevision string

// queryChatIconSetProject updates one active project using its version as a compare-and-swap boundary.
// queryChatIconSetProject обновляет активный проект с проверкой его версии.
//
//go:embed sql/chat_icon_set_project.sql
var queryChatIconSetProject string

// queryChatIconSetWorkflow updates one workflow in its exact active project with a version fence.
// queryChatIconSetWorkflow обновляет процесс в точном активном проекте с проверкой версии.
//
//go:embed sql/chat_icon_set_workflow.sql
var queryChatIconSetWorkflow string

// queryChatIconPaths selects eligible image locators for already authorized parent resources.
// queryChatIconPaths выбирает ссылки допущенных изображений для уже авторизованных ресурсов.
//
//go:embed sql/chat_icon_paths.sql
var queryChatIconPaths string

// resolveChatIconRevision applies the image binding policy before pinning the current immutable revision.
// resolveChatIconRevision применяет политику привязки изображения до фиксации текущей неизменяемой версии.
func (repository *Repository) resolveChatIconRevision(ctx context.Context, tx pgx.Tx, current scope, projectID, artifactRef string) (string, error) {
	if artifactRef == "" {
		return "", nil
	}
	if _, err := repository.validateAvatarArtifact(ctx, tx, current, projectID, avatarArtifactContentURL(artifactRef)); err != nil {
		return "", err
	}
	var revisionID string
	err := tx.QueryRow(ctx, queryChatIconCurrentRevision, current.organizationID, projectID, artifactRef).Scan(&revisionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errs.ErrInvalid
	}
	if err != nil {
		return "", errs.ErrUnavailable
	}
	return revisionID, nil
}

// setProjectIcon applies one project version change and returns the metadata event in the owner transaction.
// setProjectIcon изменяет одну версию проекта и возвращает событие метаданных в транзакции владельца.
func (repository *Repository) setProjectIcon(ctx context.Context, tx pgx.Tx, current scope, input command.Command) (commandOutcome, error) {
	payload, ok := input.Payload.(command.ProjectIconInput)
	if !ok || payload.ProjectRef == "" || input.Mutation.ExpectedVersion == nil {
		return commandOutcome{}, errs.ErrInvalid
	}
	projectID := mustProjectID(ctx, tx, current.organizationID, payload.ProjectRef)
	if projectID == "" {
		return commandOutcome{}, errs.ErrNotFound
	}
	icon, err := repository.resolveChatIconRevision(ctx, tx, current, projectID, payload.ArtifactRef)
	if err != nil {
		return commandOutcome{}, err
	}
	var item entity.Project
	err = tx.QueryRow(ctx, queryChatIconSetProject, current.organizationID, payload.ProjectRef, *input.Mutation.ExpectedVersion, icon).
		Scan(&projectID, &item.Ref, &item.Name, &item.Purpose, &item.Language, &item.Lifecycle, &item.Version, &item.CreatedAt, &item.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return commandOutcome{}, errs.ErrVersionMismatch
	}
	if err != nil {
		return commandOutcome{}, mapWriteError(err)
	}
	return commandOutcome{result: command.Result{Project: &item}, projectID: projectID, projectRef: item.Ref, resourceKind: "PROJECT", resourceRef: item.Ref, summary: "i18n:PROJECT_ICON_CHANGED", platformEvent: "PROJECT_METADATA_CHANGED", platformAggregateVersion: item.Version}, nil
}

// setWorkflowIcon keeps draft and published specifications intact and changes the exact workflow presentation.
// setWorkflowIcon сохраняет черновик и опубликованную схему, меняя изображение точного процесса.
func (repository *Repository) setWorkflowIcon(ctx context.Context, tx pgx.Tx, current scope, input command.Command) (commandOutcome, error) {
	payload, ok := input.Payload.(command.WorkflowIconInput)
	if !ok || payload.ProjectRef == "" || payload.WorkflowRef == "" || input.Mutation.ExpectedVersion == nil {
		return commandOutcome{}, errs.ErrInvalid
	}
	projectID := mustProjectID(ctx, tx, current.organizationID, payload.ProjectRef)
	if projectID == "" {
		return commandOutcome{}, errs.ErrNotFound
	}
	icon, err := repository.resolveChatIconRevision(ctx, tx, current, projectID, payload.ArtifactRef)
	if err != nil {
		return commandOutcome{}, err
	}
	tag, err := tx.Exec(ctx, queryChatIconSetWorkflow, current.organizationID, projectID, payload.WorkflowRef, *input.Mutation.ExpectedVersion, icon)
	if err != nil {
		return commandOutcome{}, mapWriteError(err)
	}
	if tag.RowsAffected() != 1 {
		return commandOutcome{}, errs.ErrVersionMismatch
	}
	item, err := scanWorkflow(tx.QueryRow(ctx, queryQueriesGetworkflowSelectWorkflowsOrganizationIdRefProjectId, current.organizationID, payload.WorkflowRef, current.role, current.actorID), true)
	if err != nil {
		return commandOutcome{}, err
	}
	return commandOutcome{result: command.Result{Workflow: &item}, projectID: projectID, projectRef: payload.ProjectRef, resourceKind: "WORKFLOW", resourceRef: item.Ref, summary: "i18n:WORKFLOW_ICON_CHANGED", platformEvent: "WORKFLOW_CHANGED"}, nil
}

// chatIconPaths returns only relative download locators allowed for the current actor.
// chatIconPaths возвращает только относительные пути скачивания, разрешённые текущему субъекту.
func chatIconPaths(ctx context.Context, runner queryRunner, current scope, kind string, refs []string) (map[string]string, error) {
	rows, err := runner.Query(ctx, queryChatIconPaths, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "authority_project": current.authorityProjectID,
		"actor_id": current.actorID, "refs": refs, "resource_kind": kind,
	})
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	defer rows.Close()
	paths := make(map[string]string)
	for rows.Next() {
		var ref, artifactRef, revisionRef string
		if err := rows.Scan(&ref, &artifactRef, &revisionRef); err != nil {
			return nil, errs.ErrUnavailable
		}
		paths[ref] = avatarContentPathPrefix + url.PathEscape(artifactRef) + "/revisions/" + url.PathEscape(revisionRef) + "/content?purpose=PREVIEW"
	}
	if rows.Err() != nil {
		return nil, errs.ErrUnavailable
	}
	return paths, nil
}
