package platform

import (
	"context"
	_ "embed"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

//go:embed sql/vfs_upload_project.sql
var queryVFSUploadProject string

//go:embed sql/vfs_upload_agent.sql
var queryVFSUploadAgent string

//go:embed sql/vfs_upload_environment.sql
var queryVFSUploadEnvironment string

//go:embed sql/vfs_bind_environment_file.sql
var queryVFSBindEnvironmentFile string

//go:embed sql/vfs_unbind_environment_file.sql
var queryVFSUnbindEnvironmentFile string

//go:embed sql/vfs_artifact_folder.sql
var queryVFSArtifactFolder string

//go:embed sql/vfs_artifact_folder_create.sql
var queryVFSArtifactFolderCreate string

type vfsUploadScope struct {
	entity.VFSUploadTarget
	projectID, environmentVersionID string
	available                       bool
}

func parseVFSUploadPath(path string) (project, kind, target string) {
	segments := strings.Split(path, "/")
	if len(segments) < 4 || segments[0] != "" || segments[1] != "projects" || !validOverlayHistoryRef(segments[2]) {
		return "", "", ""
	}
	if segments[3] == "files" && len(path) <= 1000 {
		for _, part := range segments[4:] {
			if !strings.HasPrefix(part, "dir:") || !validFolderName(part[4:]) {
				return "", "", ""
			}
		}
		return segments[2], "PROJECT", segments[2]
	}
	if len(segments) != 7 || !validOverlayHistoryRef(segments[4]) || segments[5] != "workspace" || segments[6] != "inputs" {
		return "", "", ""
	}
	switch segments[3] {
	case "agents":
		return segments[2], "AGENT", segments[4]
	case "environments":
		return segments[2], "ENVIRONMENT", segments[4]
	default:
		return "", "", ""
	}
}

func vfsFolderQueryError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return errs.ErrNotFound
	}
	if err != nil {
		return errs.ErrUnavailable
	}
	return nil
}

// resolveVFSUploadScope derives exact project and destination from the canonical folder.
// A folder selector never grants project or target authority.
func (repository *Repository) resolveVFSUploadScope(ctx context.Context, tx pgx.Tx, current scope, path string, allowRemoval, lock bool) (vfsUploadScope, error) {
	project, kind, ref := parseVFSUploadPath(path)
	var target vfsUploadScope
	if kind == "" {
		return target, errs.ErrNotFound
	}
	target.VFSUploadTarget = entity.VFSUploadTarget{Path: path, ProjectRef: project, Kind: kind, TargetRef: ref}
	projectScope := entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "PROJECT", ResourceRef: project, ProjectRef: project}
	if err := repository.requireAccess(ctx, tx, current, "project.view", projectScope); err != nil {
		return target, err
	}
	projectSQL := queryVFSUploadProject
	if lock {
		projectSQL = strings.TrimSuffix(strings.TrimSpace(projectSQL), ";") + " FOR SHARE"
	}
	if err := vfsFolderQueryError(tx.QueryRow(ctx, projectSQL, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "authority_project_id": current.authorityProjectID, "project_ref": project,
	}).Scan(&target.projectID, &target.Name, &target.TargetVersion)); err != nil {
		return target, err
	}
	if kind == "PROJECT" {
		if path != "/projects/"+project+"/files" {
			var exists bool
			if err := tx.QueryRow(ctx, queryFolderExists, target.projectID, path).Scan(&exists); err != nil {
				return target, errs.ErrUnavailable
			}
			if !exists {
				return target, errs.ErrNotFound
			}
		}
		target.available = true
		return target, nil
	}
	arguments := pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "project_id": target.projectID, "target_ref": ref, "allow_removal": allowRemoval,
	}
	if kind == "AGENT" {
		if err := repository.requireAccess(ctx, tx, current, "agent.view", entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "AGENT", ResourceRef: ref, ProjectRef: project}); err != nil {
			return target, err
		}
		text := queryVFSUploadAgent
		if lock {
			text += " FOR UPDATE"
		}
		err := vfsFolderQueryError(tx.QueryRow(ctx, text, arguments).Scan(&target.TargetRef, &target.Name, &target.TargetVersion, &target.available))
		return target, err
	}
	if err := repository.requireAccess(ctx, tx, current, "project.manage", projectScope); err != nil {
		return target, err
	}
	text := queryVFSUploadEnvironment
	if lock {
		text += " FOR SHARE OF environment"
	}
	err := vfsFolderQueryError(tx.QueryRow(ctx, text, arguments).Scan(&target.TargetRef, &target.Name, &target.TargetVersion, &target.environmentVersionID, &target.available))
	return target, err
}

// GetVFSUploadTarget returns an optional hint for the current authorized path.
func (repository *Repository) GetVFSUploadTarget(ctx context.Context, principal value.Principal, projectRef, path string) (*entity.VFSUploadTarget, error) {
	project, kind, _ := parseVFSUploadPath(path)
	if kind == "" || (projectRef != "" && projectRef != project) {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	current, tx, err := repository.beginScopedSnapshotRead(ctx, principal)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	target, err := repository.resolveVFSUploadScope(ctx, tx, current, path, false, false)
	if err == nil {
		err = repository.requireAccess(ctx, tx, current, "artifact.upload", entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "PROJECT", ResourceRef: project, ProjectRef: project})
	}
	if errors.Is(err, errs.ErrNotFound) || errors.Is(err, errs.ErrForbidden) || !target.available && err == nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, errs.ErrUnavailable
	}
	return &target.VFSUploadTarget, nil
}

func (repository *Repository) vfsBindingTarget(ctx context.Context, tx pgx.Tx, current scope, payload command.ArtifactBindingInput, projectID string, lock bool) (vfsUploadScope, error) {
	if payload.AgentRef != "" || payload.TargetVersion < 1 {
		return vfsUploadScope{}, errs.ErrInvalid
	}
	target, err := repository.resolveVFSUploadScope(ctx, tx, current, payload.FolderPath, !payload.Enabled, lock)
	if err != nil {
		return target, err
	}
	if target.projectID != projectID || target.Kind == "PROJECT" {
		return target, errs.ErrNotFound
	}
	if target.TargetVersion != payload.TargetVersion {
		return target, errs.ErrVersionMismatch
	}
	if payload.Enabled && !target.available {
		return target, errs.ErrConflict
	}
	return target, nil
}

func (repository *Repository) changeVFSEnvironmentBinding(ctx context.Context, tx pgx.Tx, current scope, payload command.ArtifactBindingInput, target vfsUploadScope, artifactID string) (commandOutcome, error) {
	text := queryVFSUnbindEnvironmentFile
	args := pgx.StrictNamedArgs{"artifact_id": artifactID, "target_ref": target.TargetRef}
	if payload.Enabled {
		text = queryVFSBindEnvironmentFile
		args["actor_id"], args["environment_version_id"] = current.actorID, target.environmentVersionID
	}
	tag, err := tx.Exec(ctx, text, args)
	if err != nil {
		return commandOutcome{}, errs.ErrUnavailable
	}
	if tag.RowsAffected() == 0 {
		return commandOutcome{}, errs.ErrConflict
	}
	if _, err := tx.Exec(ctx, queryArtifactsChangeartifactbindingUpdateArtifactsVersion, artifactID); err != nil {
		return commandOutcome{}, errs.ErrUnavailable
	}
	artifact, err := scanArtifact(tx.QueryRow(ctx, queryQueriesGetartifactSelectArtifactBindingsArtifactIdIdOrganizationId, current.organizationID, payload.ArtifactRef, current.role, current.actorID))
	if err != nil {
		return commandOutcome{}, err
	}
	return commandOutcome{result: command.Result{Artifact: &artifact}, projectID: target.projectID, projectRef: target.ProjectRef,
		resourceKind: "ARTIFACT", resourceRef: artifact.Ref, summary: "i18n:ARTIFACT_BINDING_UPDATED", platformEvent: "ARTIFACT_CHANGED"}, nil
}

func (repository *Repository) authorizeScopedArtifactUpload(ctx context.Context, tx pgx.Tx, current scope, input platformrepo.ArtifactUpload) error {
	if input.FolderPath == "" {
		return nil
	}
	if input.RunRef != "" {
		return errs.ErrInvalid
	}
	target, err := repository.resolveVFSUploadScope(ctx, tx, current, input.FolderPath, false, false)
	if err != nil {
		return err
	}
	if target.ProjectRef != input.ProjectRef || (target.Kind == "PROJECT" && target.Path == "/projects/"+input.ProjectRef+"/files") {
		return errs.ErrNotFound
	}
	if !target.available {
		return errs.ErrConflict
	}
	return nil
}

// queryFolderExists scopes the immutable directory to one authorized project.
// queryFolderExists ограничивает проверку существования папки разрешённым проектом.
//
//go:embed sql/project_file_folder_exists.sql
var queryFolderExists string

// queryCreateFolder inserts the directory and its audit record only on the first attempt.
// queryCreateFolder добавляет каталог и запись аудита только при первом выполнении.
//
//go:embed sql/project_file_folder_create.sql
var queryCreateFolder string

// queryProjectFileLocation links a newly uploaded project file to the exact selected directory.
// queryProjectFileLocation связывает новый файл проекта с выбранным каталогом.
//
//go:embed sql/project_file_location.sql
var queryProjectFileLocation string

// validFolderName permits one UTF-8 component without aliases, path separators or control characters.
// validFolderName допускает один сегмент UTF-8 без псевдонимов, разделителей пути и управляющих символов.
func validFolderName(name string) bool {
	return name != "" && name != "." && name != ".." && utf8.ValidString(name) && utf8.RuneCountInString(name) <= 120 && strings.TrimSpace(name) == name && !strings.ContainsAny(name, `/\:*?"<>|`) && strings.IndexFunc(name, unicode.IsControl) < 0
}

// CreateProjectFolder serializes an immutable directory with its actor-scoped receipt and audit.
// CreateProjectFolder создаёт неизменяемый каталог вместе с квитанцией субъекта и записью аудита.
func (repository *Repository) CreateProjectFolder(ctx context.Context, p value.Principal, m value.Mutation, project, parent, name string) (string, error) {
	ref, kind, _ := parseVFSUploadPath(parent)
	if kind != "PROJECT" || ref != project || !validFolderName(name) || len(parent)+5+len(name) > 1000 || m.Validate() != nil {
		return "", errs.ErrInvalid
	}
	current, err := repository.resolveScope(ctx, p)
	if err != nil {
		return "", err
	}
	tx, err := repository.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return "", errs.ErrUnavailable
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, queryCommandsExecuteLockIdempotencyScope, current.organizationID, current.actorID, m.Operation, m.IdempotencyKey); err != nil {
		return "", errs.ErrUnavailable
	}
	target, err := repository.resolveVFSUploadScope(ctx, tx, current, parent, false, true)
	if err != nil {
		return "", err
	}
	if err = repository.requireArtifactUploadAccess(ctx, tx, current, project); err != nil {
		return "", err
	}
	audit, err := newRef("aud")
	if err != nil {
		return "", errs.ErrUnavailable
	}
	var path string
	err = tx.QueryRow(ctx, queryCreateFolder, pgx.StrictNamedArgs{"actor_id": current.actorID, "project_id": target.projectID, "organization_id": current.organizationID, "project_ref": project, "audit_ref": audit, "request_key": m.IdempotencyKey, "parent_path": parent, "name": name, "correlation": p.CorrelationRef}).Scan(&path)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errs.ErrConflict
	}
	if err != nil || tx.Commit(ctx) != nil {
		return "", errs.ErrUnavailable
	}
	return path, nil
}
