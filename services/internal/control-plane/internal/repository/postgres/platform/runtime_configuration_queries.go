package platform

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	accessservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/access"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// GetAgentRuntimeConfiguration bounds the read to five seconds, resolves the exact editable/system agent target and authority-project boundary, requires its current permission and returns the enriched view in a read-only repeatable-read transaction. Infrastructure/commit failures are not converted into a successful view.
// GetAgentRuntimeConfiguration ограничивает чтение пятью секундами, разрешает точную цель обычного/системного агента и authority-project границу, требует текущее полномочие и возвращает дополненный view в read-only repeatable-read транзакции. Инфраструктурный отказ и ошибка commit успешным view не становятся.
func (repository *Repository) GetAgentRuntimeConfiguration(ctx context.Context, principal value.Principal, ref string) (entity.AgentRuntimeConfigurationView, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	scope, tx, err := repository.beginScopedSnapshotRead(ctx, principal)
	if err != nil {
		return entity.AgentRuntimeConfigurationView{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	permission, target, err := repository.resolveRuntimeConfigurationTarget(ctx, tx, scope, "agent.view", ref)
	if err != nil {
		return entity.AgentRuntimeConfigurationView{}, err
	}
	if scope.authorityProjectID != "" && scope.authorityProjectID != target.projectID {
		return entity.AgentRuntimeConfigurationView{}, errs.ErrForbidden
	}
	if err := repository.requireAccess(ctx, tx, scope, permission, target); err != nil {
		return entity.AgentRuntimeConfigurationView{}, err
	}
	view, err := repository.getRuntimeConfigurationViewTx(ctx, tx, scope, ref)
	if err != nil {
		return entity.AgentRuntimeConfigurationView{}, err
	}
	if tx.Commit(ctx) != nil {
		return entity.AgentRuntimeConfigurationView{}, errs.ErrUnavailable
	}
	return view, nil
}

// ListAgentRuntimeConfigurations lists exact agent config/policy versions through the existing scoped SQL row rule and positive version cursor, collecting one extra row before trimming and emitting the next version token. Typed scan/iteration failures remain Unavailable; callers do not gain edit rights from a listed version.
// ListAgentRuntimeConfigurations перечисляет точные версии config/policy агента через прежнее scoped SQL условие и положительный курсор версии, собирая дополнительную строку до обрезки и выдачи следующего токена. Ошибки чтения/итерации остаются Unavailable; перечисленная версия не даёт права изменения.
func (repository *Repository) ListAgentRuntimeConfigurations(ctx context.Context, principal value.Principal, filter query.Filter) ([]entity.AgentRuntimeConfiguration, string, error) {
	scope, err := repository.resolveScope(ctx, principal)
	if err != nil {
		return nil, "", err
	}
	before, err := versionCursor(filter.Page.Token)
	if err != nil || filter.ResourceRef == "" {
		return nil, "", errs.ErrInvalid
	}
	limit := boundedPage(filter.Page)
	rows, err := repository.pool.Query(ctx, queryRuntimeConfigurationListAgentVersions, pgx.StrictNamedArgs{
		"organization_id": scope.organizationID, "agent_ref": filter.ResourceRef, "before_version": before,
		"platform_role": scope.role, "actor_id": scope.actorID, "page_size": limit + 1,
	})
	if err != nil {
		return nil, "", errs.ErrUnavailable
	}
	defer rows.Close()
	items, err := scanRuntimeVersionRows(rows, limit, scanAgentRuntimeConfiguration)
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(items) > int(limit) {
		items = items[:limit]
		next = strconv.FormatInt(items[len(items)-1].Version, 10)
	}
	return items, next, nil
}

// ListRuntimeEnvironments uses authorizedCatalog for scoped environment metadata, exact row eligibility and action projection; its typed SQL fetcher verifies stored content/digests before returning a page. Project-manage, disable and delete hints are evaluated separately and never authorize a mutation by themselves.
// ListRuntimeEnvironments использует authorizedCatalog для scoped метаданных окружений, точной доступности строк и действий; типизированный SQL fetcher проверяет сохранённое содержимое/digest до страницы. Project-manage, disable и delete подсказки вычисляются отдельно и сами не разрешают изменение.
func (repository *Repository) ListRuntimeEnvironments(ctx context.Context, principal value.Principal, filter query.Filter) ([]entity.RuntimeEnvironmentSet, string, error) {
	scope, err := repository.resolveScope(ctx, principal)
	if err != nil {
		return nil, "", err
	}
	return authorizedCatalog(ctx, repository, scope, "RUNTIME_ENVIRONMENT", filter,
		func(ctx context.Context, tx pgx.Tx, cursor string, limit int32) ([]entity.RuntimeEnvironmentSet, error) {
			rows, err := tx.Query(ctx, queryRuntimeConfigurationListEnvironments, scopedCatalogPageArgs(scope, filter, cursor, limit))
			if err != nil {
				return nil, errs.ErrUnavailable
			}
			defer rows.Close()
			return readCatalogRows(rows, repository.scanRuntimeEnvironment)
		}, func(item entity.RuntimeEnvironmentSet) entity.AccessScope {
			return entity.AccessScope{ResourceKind: "RUNTIME_ENVIRONMENT", ResourceRef: item.Ref, ProjectRef: item.ProjectRef}
		}, func(_ pgx.Tx, item *entity.RuntimeEnvironmentSet, allowed func(string) bool) error {
			item.NextActions = runtimeEnvironmentActions(*item, allowed("project.manage"),
				allowed("runtime.environment.disable"), allowed("runtime.environment.delete"))
			return nil
		})
}

// GetRuntimeEnvironment uses the shared exact environment read, computes current action hints in the same snapshot and commits before returning metadata. The deferred rollback still closes every early-failure path; secret descriptors do not expose secret values.
// GetRuntimeEnvironment использует общее точное чтение окружения, вычисляет текущие action hints в том же snapshot и делает commit до возврата метаданных. Отложенный rollback закрывает ранние отказы; дескрипторы секретов не раскрывают значения.
func (repository *Repository) GetRuntimeEnvironment(ctx context.Context, principal value.Principal, ref string) (entity.RuntimeEnvironmentSet, error) {
	current, tx, item, err := repository.runtimeEnvironmentRead(ctx, principal, ref)
	if err != nil {
		return entity.RuntimeEnvironmentSet{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	item.NextActions, err = repository.runtimeEnvironmentActions(ctx, tx, current, item)
	if err != nil {
		return entity.RuntimeEnvironmentSet{}, err
	}
	if tx.Commit(ctx) != nil {
		return entity.RuntimeEnvironmentSet{}, errs.ErrUnavailable
	}
	return item, nil
}

// runtimeEnvironmentRead resolves the verified scope and exact ENVIRONMENT context before scanning its stored snapshot in a read-only repeatable-read transaction, with extra organization-owner access for shared environments. Failures roll back locally; success transfers the open transaction to the caller for further read/commit work.
// runtimeEnvironmentRead разрешает проверенную область и точный ENVIRONMENT context перед чтением сохранённого snapshot в read-only repeatable-read транзакции с дополнительным organization-owner доступом для общих окружений. При отказе выполняет rollback; при успехе передаёт открытую транзакцию вызывающему для дальнейшего чтения/commit.
func (repository *Repository) runtimeEnvironmentRead(
	ctx context.Context,
	principal value.Principal,
	ref string,
) (scope, pgx.Tx, entity.RuntimeEnvironmentSet, error) {
	scope, err := repository.resolveScope(ctx, principal)
	if err != nil {
		return scope, nil, entity.RuntimeEnvironmentSet{}, err
	}
	tx, err := repository.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return scope, nil, entity.RuntimeEnvironmentSet{}, errs.ErrUnavailable
	}
	if _, err := repository.resolveAssistantContext(ctx, tx, scope, entity.AssistantContextDescriptor{EntityKind: "ENVIRONMENT", EntityRef: ref}, ""); err != nil {
		_ = tx.Rollback(ctx)
		return scope, nil, entity.RuntimeEnvironmentSet{}, err
	}
	item, err := repository.scanRuntimeEnvironment(tx.QueryRow(ctx, queryRuntimeConfigurationGetEnvironment, scope.organizationID, ref, scope.role, scope.actorID))
	if errors.Is(err, pgx.ErrNoRows) {
		_ = tx.Rollback(ctx)
		return scope, nil, entity.RuntimeEnvironmentSet{}, errs.ErrNotFound
	}
	if err != nil {
		_ = tx.Rollback(ctx)
		return scope, nil, entity.RuntimeEnvironmentSet{}, errs.ErrUnavailable
	}
	if item.ScopeKind == "ORGANIZATION" {
		if err := repository.requireRuntimeEnvironmentOwnerAccess(ctx, tx, scope, item.ScopeKind, item.ProjectRef); err != nil {
			_ = tx.Rollback(ctx)
			return scope, nil, entity.RuntimeEnvironmentSet{}, err
		}
	}
	return scope, tx, item, nil
}

// runtimeEnvironmentActions projects state and independently supplied manage/disable/delete booleans into ordered UI actions, returning an empty list for DELETED and permitting DELETE only while DISABLED. It does not check actual bindings, fresh authentication or command authority.
// runtimeEnvironmentActions проецирует состояние и отдельно переданные manage/disable/delete признаки в упорядоченные UI-действия, возвращая пустой список для DELETED и DELETE лишь при DISABLED. Реальные привязки, свежую аутентификацию и полномочия команды не проверяет.
func runtimeEnvironmentActions(item entity.RuntimeEnvironmentSet, canManage, canDisable, canDelete bool) []string {
	if item.State == "DELETED" {
		return []string{}
	}
	actions := []string{"OPEN"}
	if canManage {
		actions = append(actions, "UPDATE")
		if item.CurrentVersion.Revision > 1 {
			actions = append(actions, "ROLLBACK")
		}
	}
	if canDisable {
		if item.State == "ACTIVE" {
			actions = append(actions, "DISABLE")
		} else if item.State == "DISABLED" {
			actions = append(actions, "ENABLE")
		}
	}
	if canDelete && item.State == "DISABLED" {
		actions = append(actions, "DELETE")
	}
	return actions
}

// runtimeEnvironmentActions requires organization-owner access for shared environment hints, otherwise resolves actor bindings plus exact project/environment targets at one evaluation time. Organization hints intentionally omit enable/disable/delete; every real mutation must recheck its own authority and lifecycle.
// runtimeEnvironmentActions требует organization-owner доступ для подсказок общего окружения, иначе разрешает actor bindings и точные project/environment targets с единым временем оценки. Общие окружения намеренно не получают enable/disable/delete hints; реальное изменение повторно проверяет собственные полномочия и жизненный цикл.
func (repository *Repository) runtimeEnvironmentActions(
	ctx context.Context,
	tx pgx.Tx,
	current scope,
	item entity.RuntimeEnvironmentSet,
) ([]string, error) {
	if item.ScopeKind == "ORGANIZATION" {
		if err := repository.requireRuntimeEnvironmentOwnerAccess(ctx, tx, current, item.ScopeKind, item.ProjectRef); err != nil {
			return nil, err
		}
		return runtimeEnvironmentActions(item, true, false, false), nil
	}
	subject, err := repository.resolveAccessSubject(ctx, tx, current.organizationID, current.actorRef)
	if err != nil {
		return nil, err
	}
	bindings, err := repository.loadAccessBindings(ctx, tx, current.organizationID, subject)
	if err != nil {
		return nil, err
	}
	project, err := repository.resolveAccessTarget(ctx, tx, current.organizationID, entity.AccessScope{
		Kind: "RESOURCE_INSTANCE", ResourceKind: "PROJECT", ResourceRef: item.ProjectRef, ProjectRef: item.ProjectRef,
	})
	if err != nil {
		return nil, err
	}
	environment, err := repository.resolveAccessTarget(ctx, tx, current.organizationID, entity.AccessScope{
		Kind: "RESOURCE_INSTANCE", ResourceKind: "RUNTIME_ENVIRONMENT", ResourceRef: item.Ref, ProjectRef: item.ProjectRef,
	})
	if err != nil {
		return nil, err
	}
	at := time.Now().UTC()
	allowed := func(permission string, target resolvedAccessTarget) bool {
		return accessservice.Evaluate(subject.AccessSubject, permission, target.scope, target.ownerSubjectRef, bindings, at).Allowed
	}
	return runtimeEnvironmentActions(item, allowed("project.manage", project),
		allowed("runtime.environment.disable", environment), allowed("runtime.environment.delete", environment)), nil
}

// ListRuntimeEnvironmentVersions authorizes the exact environment through runtimeEnvironmentRead, collects the scoped descending version page and closes SQL rows before cursor construction and transaction commit. Stored revision decoding/digest failure blocks the page rather than returning a partial successful history.
// ListRuntimeEnvironmentVersions авторизует точное окружение через runtimeEnvironmentRead, собирает scoped страницу версий по убыванию и закрывает SQL rows до построения курсора и commit. Ошибка разбора сохранённой ревизии/digest блокирует страницу вместо частично успешной истории.
func (repository *Repository) ListRuntimeEnvironmentVersions(ctx context.Context, principal value.Principal, filter query.Filter) ([]entity.RuntimeEnvironmentVersion, string, error) {
	before, err := versionCursor(filter.Page.Token)
	if err != nil || filter.ResourceRef == "" {
		return nil, "", errs.ErrInvalid
	}
	scope, tx, _, err := repository.runtimeEnvironmentRead(ctx, principal, filter.ResourceRef)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	limit := boundedPage(filter.Page)
	rows, err := tx.Query(ctx, queryRuntimeConfigurationListEnvironmentVersions, pgx.StrictNamedArgs{
		"organization_id": scope.organizationID, "environment_ref": filter.ResourceRef, "before_version": before,
		"platform_role": scope.role, "actor_id": scope.actorID, "page_size": limit + 1,
	})
	if err != nil {
		return nil, "", errs.ErrUnavailable
	}
	defer rows.Close()
	items, err := scanRuntimeVersionRows(rows, limit, scanRuntimeEnvironmentVersion)
	if err != nil {
		return nil, "", err
	}
	rows.Close()
	next := ""
	if len(items) > int(limit) {
		items = items[:limit]
		next = strconv.FormatInt(items[len(items)-1].Version, 10)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, "", errs.ErrUnavailable
	}
	return items, next, nil
}

// ListTemplateVariables builds the server-owned variable schema catalog with context-derived availability/reasons under a five-second budget, validating project access, bounded UTF-8 filters and a scope/filter-bound cursor. It returns schema/presentation metadata with pagination, not runtime values or additional file/integration grants.
// ListTemplateVariables строит серверный каталог схем переменных с availability/reasons из контекста под пятисекундным бюджетом, проверяя доступ проекта, ограниченные UTF-8 фильтры и scope/filter-bound cursor. Возвращает schema/presentation метаданные с пагинацией, а не runtime значения и дополнительные file/integration grants.
func (repository *Repository) ListTemplateVariables(ctx context.Context, principal value.Principal, filter query.Filter) ([]entity.TemplateVariable, int64, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	current, err := repository.resolveScope(ctx, principal)
	if err != nil {
		return nil, 0, "", err
	}
	if filter.ProjectRef != "" {
		if _, err := repository.GetProject(ctx, principal, filter.ProjectRef); err != nil {
			return nil, 0, "", err
		}
	}
	filter.Query = strings.TrimSpace(filter.Query)
	filter.SourceKind = strings.TrimSpace(filter.SourceKind)
	if !utf8.ValidString(filter.Query) || len([]rune(filter.Query)) > 200 || strings.ContainsRune(filter.Query, 0) || !validTemplateVariableSourceKind(filter.SourceKind) {
		return nil, 0, "", errs.ErrInvalid
	}
	cursor, err := decodeCatalogCursor(current, "TEMPLATE_VARIABLE", filter)
	if err != nil {
		return nil, 0, "", err
	}
	availability, materialized, err := repository.templateAvailability(ctx, principal, current, filter)
	if err != nil {
		return nil, 0, "", err
	}
	catalog := templateVariableCatalog()
	needle := strings.ToLower(strings.TrimSpace(filter.Query))
	filtered := make([]entity.TemplateVariable, 0, len(catalog))
	for _, item := range catalog {
		item.Available = availability[item.Name]
		item.Reason = variableAvailabilityReason(item, availability, materialized)
		if templateVariableMatchesFilter(item, needle, filter.SourceKind) {
			filtered = append(filtered, item)
		}
	}
	total := int64(len(filtered))
	start := 0
	if cursor != "" {
		for index, item := range filtered {
			if item.Name == cursor {
				start = index + 1
				break
			}
		}
		if start == 0 {
			return nil, 0, "", errs.ErrInvalid
		}
	}
	limit := int(boundedPage(filter.Page))
	next := ""
	end := min(start+limit, len(filtered))
	items := filtered[start:end]
	if end < len(filtered) {
		next = encodeCatalogCursor(current, "TEMPLATE_VARIABLE", filter, items[len(items)-1].Name)
		if next == filter.Page.Token {
			return nil, 0, "", errs.ErrConflict
		}
	}
	return items, total, next, nil
}

// templateVariableMatchesFilter matches the already normalized query against lowercase variable name/description and an optional exact source kind, without mutating catalog entries or determining runtime availability.
// templateVariableMatchesFilter сопоставляет уже нормализованный запрос с lowercase именем/описанием переменной и необязательным точным source kind без изменения каталога и определения runtime-доступности.
func templateVariableMatchesFilter(item entity.TemplateVariable, normalizedQuery, source string) bool {
	return (source == "" || item.Source == source) &&
		(normalizedQuery == "" || strings.Contains(strings.ToLower(item.Name+" "+item.Description), normalizedQuery))
}

// validTemplateVariableSourceKind accepts the closed source-kind filter vocabulary plus an empty all-sources selector; unsupported source text is rejected before catalog pagination.
// validTemplateVariableSourceKind принимает закрытый набор source-kind фильтров и пустой выбор всех источников; неподдержанный текст отклоняется до пагинации каталога.
func validTemplateVariableSourceKind(source string) bool {
	switch source {
	case "", "AGENT", "AUTOMATION", "GATE", "INPUT", "ORGANIZATION", "PROJECT", "RUN", "RUNTIME", "SESSION", "USER", "WORKFLOW":
		return true
	default:
		return false
	}
}

// templateVariableCatalog allocates a fresh name-sorted set of scalar/object/collection schemas for the supported server-owned prompt variables, including file/tool/integration descriptor fields and rendering examples. Declaring a variable grants no access and does not materialize its context value or files.
// templateVariableCatalog выделяет новый отсортированный по имени набор scalar/object/collection схем поддержанных серверных переменных промпта с file/tool/integration descriptor полями и примерами. Объявление переменной доступа не даёт и её контекстное значение либо файлы не материализует.
func templateVariableCatalog() []entity.TemplateVariable {
	items := []entity.TemplateVariable{
		{Name: "agent.purpose", Type: "string", Description: "Назначение сотрудника", Example: "{{ .agent.purpose }}", Source: "AGENT"},
		{Name: "agent.description", Type: "string", Description: "Описание роли сотрудника", Example: "{{ .agent.description }}", Source: "AGENT"},
		{Name: "user.locale", Type: "string", Description: "Язык интерфейса инициатора при отправке запроса, если передан", Example: "{{ .user.locale }}", Source: "USER"},
		{Name: "installation.locale", Type: "string", Description: "Базовый язык интерфейса установки", Example: "{{ .installation.locale }}", Source: "RUNTIME"},
		{Name: "project.locale", Type: "string", Description: "Язык проекта", Example: "{{ .project.locale }}", Source: "PROJECT"},
		{Name: "runtime.delegator", Type: "string", Description: "Имя и ссылка делегирующего сотрудника при наличии прямой связи", Example: "{{ .runtime.delegator }}", Source: "RUNTIME"},
		{Name: "runtime.policy", Type: "string", Description: "Ресурсы, сроки, команды и доступ к сети из текущей версии окружения", Example: "{{ .runtime.policy }}", Source: "RUNTIME"},
		{Name: "runtime.employee_template", Type: "string", Description: "Исходник для подготовки сотрудника в контексте помощника", Example: "{{ .runtime.employee_template }}", Source: "RUNTIME"},
		{Name: "agent.name", Type: "string", Description: "Server-owned имя текущего ИИ-сотрудника", Example: "{{ .agent.name }}", Source: "AGENT"},
		{Name: "agent.ref", Type: "reference", Description: "Ссылка текущего ИИ-сотрудника", Example: "{{ .agent.ref }}", Source: "AGENT"},
		{Name: "automation.ref", Type: "reference", Description: "Ссылка текущей Automation", Example: "{{ .automation.ref }}", Source: "AUTOMATION"},
		{Name: "automation.name", Type: "string", Description: "i18n:AUTOMATION_VARIABLE_NAME", Example: "{{ .automation.name }}", Source: "AUTOMATION"},
		{Name: "automation.task", Type: "string", Description: "i18n:AUTOMATION_VARIABLE_TASK", Example: "{{ .automation.task }}", Source: "AUTOMATION"},
		{Name: "automation.scheduled_at", Type: "string", Description: "i18n:AUTOMATION_VARIABLE_SCHEDULED_AT", Example: "{{ .automation.scheduled_at }}", Source: "AUTOMATION"},
		{Name: "automation.timezone", Type: "string", Description: "i18n:AUTOMATION_VARIABLE_TIMEZONE", Example: "{{ .automation.timezone }}", Source: "AUTOMATION"},
		{Name: "automation.revision", Type: "reference", Description: "i18n:AUTOMATION_VARIABLE_REVISION", Example: "{{ .automation.revision }}", Source: "AUTOMATION"},
		{Name: "environment.ref", Type: "reference", Description: "Ссылка exact runtime environment", Example: "{{ .environment.ref }}", Source: "RUNTIME"},
		promptFileCollection("gate.files", "Вложения текущего Human Gate message", "GATE"),
		{Name: "gate.files_count", Type: "integer", Description: "Количество файлов текущего Human Gate message", Example: "{{ .gate.files_count }}", Source: "GATE"},
		{Name: "gate.files_dir", Type: "string", Description: "Каталог файлов текущего Human Gate message", Example: "{{ .gate.files_dir }}", Source: "GATE"},
		{Name: "gate.manifest_path", Type: "string", Description: "Путь к manifest текущего Human Gate message", Example: "{{ .gate.manifest_path }}", Source: "GATE"},
		promptFileCollection("input.files", "Файлы текущего сообщения или запуска", "INPUT"),
		{Name: "input.files_count", Type: "integer", Description: "Количество файлов текущего входа", Example: "{{ .input.files_count }}", Source: "INPUT"},
		{Name: "input.files_dir", Type: "string", Description: "Каталог файлов текущего входа в workspace", Example: "{{ .input.files_dir }}", Source: "INPUT"},
		{Name: "input.manifest_path", Type: "string", Description: "Путь к manifest текущего входа", Example: "{{ .input.manifest_path }}", Source: "INPUT"},
		{Name: "node.ref", Type: "reference", Description: "Ссылка текущего узла Run", Example: "{{ .node.ref }}", Source: "RUN"},
		{Name: "organization.name", Type: "string", Description: "Server-owned имя организации", Example: "{{ .organization.name }}", Source: "ORGANIZATION"},
		{Name: "organization.ref", Type: "reference", Description: "Ссылка текущей организации", Example: "{{ .organization.ref }}", Source: "ORGANIZATION"},
		promptFileCollection("project.files", "Явно выбранные файлы знаний Проекта", "PROJECT"),
		{Name: "project.files_count", Type: "integer", Description: "Количество выбранных файлов знаний Проекта", Example: "{{ .project.files_count }}", Source: "PROJECT"},
		{Name: "project.files_dir", Type: "string", Description: "Каталог выбранных файлов знаний Проекта", Example: "{{ .project.files_dir }}", Source: "PROJECT"},
		{Name: "project.manifest_path", Type: "string", Description: "Путь к manifest выбранных знаний Проекта", Example: "{{ .project.manifest_path }}", Source: "PROJECT"},
		{Name: "project.name", Type: "string", Description: "Server-owned имя текущего Проекта", Example: "{{ .project.name }}", Source: "PROJECT"},
		{Name: "project.ref", Type: "reference", Description: "Ссылка текущего Проекта", Example: "{{ .project.ref }}", Source: "PROJECT"},
		promptFileCollection("run.files", "Файлы текущего запуска, вошедшие в RuntimeRevision", "RUN"),
		{Name: "run.files_count", Type: "integer", Description: "Количество файлов текущего запуска", Example: "{{ .run.files_count }}", Source: "RUN"},
		{Name: "run.files_dir", Type: "string", Description: "Каталог файлов текущего запуска", Example: "{{ .run.files_dir }}", Source: "RUN"},
		{Name: "run.manifest_path", Type: "string", Description: "Путь к manifest файлов текущего запуска", Example: "{{ .run.manifest_path }}", Source: "RUN"},
		{Name: "run.ref", Type: "reference", Description: "Ссылка текущего запуска", Example: "{{ .run.ref }}", Source: "RUN"},
		{Name: "runtime.environment.image.digest", Type: "string", Description: "Digest exact runtime image", Example: "{{ .runtime.environment.image.digest }}", Source: "RUNTIME"},
		{Name: "runtime.environment.image.reference", Type: "string", Description: "Exact reference runtime image", Example: "{{ .runtime.environment.image.reference }}", Source: "RUNTIME"},
		{Name: "runtime.environment.ref", Type: "reference", Description: "Ссылка опубликованного окружения", Example: "{{ .runtime.environment.ref }}", Source: "RUNTIME"},
		{Name: "runtime.environment.tools", Type: "collection", Description: "Проверенные инструменты exact runtime image", Example: "{{ range .runtime.environment.tools }}{{ .name }}: {{ .description }}{{ end }}", Source: "RUNTIME", Collection: true, ItemType: "tool_descriptor", RangeExample: "{{ range .runtime.environment.tools }}{{ .name }}: {{ .description }}{{ end }}", ItemFields: []entity.TemplateVariableField{{Name: "name", Type: "string", Description: "Имя инструмента"}, {Name: "description", Type: "string", Description: "Безопасное описание инструмента"}, {Name: "command", Type: "string", Description: "Имя программы в образе"}}},
		promptFileCollection("session.files", "Immutable inputs текущей сессии", "SESSION"),
		{Name: "session.files_count", Type: "integer", Description: "Количество доступных файлов текущей сессии", Example: "{{ .session.files_count }}", Source: "SESSION"},
		{Name: "session.files_dir", Type: "string", Description: "Корневой каталог файлов текущей сессии", Example: "{{ .session.files_dir }}", Source: "SESSION"},
		{Name: "session.manifest_path", Type: "string", Description: "Путь к manifest файлов текущей сессии", Example: "{{ .session.manifest_path }}", Source: "SESSION"},
		{Name: "session.ref", Type: "reference", Description: "Ссылка текущей сессии", Example: "{{ .session.ref }}", Source: "SESSION"},
		{Name: "target.ref", Type: "reference", Description: "Ссылка exact target materialization", Example: "{{ .target.ref }}", Source: "RUNTIME"},
		{Name: "task", Type: "string", Description: "Server-owned задача текущего Run", Example: "{{ .task }}", Source: "RUN"},
		{Name: "tools.summary", Type: "string", Description: "Стабильная сводка effective tools", Example: "{{ .tools.summary }}", Source: "RUNTIME"},
		{Name: "turn.ref", Type: "reference", Description: "Ссылка текущего turn", Example: "{{ .turn.ref }}", Source: "SESSION"},
		{Name: "user.name", Type: "string", Description: "Server-owned имя инициатора", Example: "{{ .user.name }}", Source: "USER"},
		{Name: "user.ref", Type: "reference", Description: "Ссылка инициатора", Example: "{{ .user.ref }}", Source: "USER"},
		promptFileCollection("workflow.files", "Файлы входного snapshot текущего Workflow", "WORKFLOW"),
		{Name: "workflow.files_count", Type: "integer", Description: "Количество файлов входного snapshot Workflow", Example: "{{ .workflow.files_count }}", Source: "WORKFLOW"},
		{Name: "workflow.files_dir", Type: "string", Description: "Каталог файлов входного snapshot Workflow", Example: "{{ .workflow.files_dir }}", Source: "WORKFLOW"},
		{Name: "workflow.manifest_path", Type: "string", Description: "Путь к manifest входного snapshot Workflow", Example: "{{ .workflow.manifest_path }}", Source: "WORKFLOW"},
		{Name: "workflow.ref", Type: "reference", Description: "Ссылка текущего Workflow", Example: "{{ .workflow.ref }}", Source: "WORKFLOW"},
		{Name: "workflow.stage.key", Type: "string", Description: "Ключ exact этапа Workflow", Example: "{{ .workflow.stage.key }}", Source: "WORKFLOW"},
	}
	for _, item := range []struct{ name, description, source string }{
		{"workflow.name", "Имя выбранного Процесса", "WORKFLOW"}, {"workflow.purpose", "Назначение выбранного Процесса", "WORKFLOW"},
		{"step.key", "Ключ выбранного этапа", "WORKFLOW"}, {"step.name", "Имя выбранного этапа", "WORKFLOW"},
		{"step.purpose", "Материализованное назначение этапа", "WORKFLOW"}, {"step.expected_result", "Материализованный ожидаемый результат этапа", "WORKFLOW"},
		{"integrations.summary", "Сводка точных доступных integration grants", "RUNTIME"},
	} {
		items = append(items, entity.TemplateVariable{Name: item.name, Type: "string", Description: item.description, Example: "{{ ." + item.name + " }}", Source: item.source})
	}
	items = append(items, entity.TemplateVariable{Name: "input.values", Type: "object", Description: "Типизированные входные данные выбранного запуска", Example: "{{ .input.values }}", Source: "INPUT"},
		entity.TemplateVariable{Name: "integrations.items", Type: "collection", Collection: true, ItemType: "integration_descriptor", Description: "Точные разрешённые integration grants", Example: "{{ range .integrations.items }}{{ .name }}{{ end }}", RangeExample: "{{ range .integrations.items }}{{ .name }}{{ end }}", Source: "RUNTIME",
			ItemFields: []entity.TemplateVariableField{{Name: "ref", Type: "reference", Description: "Ссылка разрешённого grant"}, {Name: "version", Type: "integer", Description: "Версия grant"}, {Name: "name", Type: "string", Description: "Название возможности"}, {Name: "description", Type: "string", Description: "Описание возможности"}, {Name: "capability", Type: "string", Description: "Ключ возможности"}}})
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items
}

// promptFileCollection constructs the fixed file-descriptor collection schema and range example for a supplied catalog name/source. Its fields describe immutable artifact pins and workspace paths; it performs no lookup, download, mount or authority assignment.
// promptFileCollection строит фиксированную схему коллекции file descriptors и range-пример для переданных имени/источника каталога. Поля описывают неизменяемые artifact pins и пути workspace; поиск, скачивание, mount и назначение полномочий не выполняются.
func promptFileCollection(name, description, source string) entity.TemplateVariable {
	rangeExample := "{{ range ." + name + " }}{{ .name }}: {{ .path }}{{ end }}"
	return entity.TemplateVariable{
		Name: name, Type: "collection", Description: description, Example: rangeExample, Source: source,
		Collection: true, ItemType: "file_descriptor", RangeExample: rangeExample,
		ItemFields: []entity.TemplateVariableField{
			{Name: "artifact_ref", Type: "reference", Description: "Ссылка Artifact"},
			{Name: "revision_ref", Type: "reference", Description: "Ссылка immutable Artifact revision"},
			{Name: "name", Type: "string", Description: "Исходное display name"},
			{Name: "media_type", Type: "string", Description: "Проверенный media type"},
			{Name: "size", Type: "integer", Description: "Размер в байтах"},
			{Name: "sha256", Type: "string", Description: "SHA-256 содержимого"},
			{Name: "path", Type: "string", Description: "Read-only путь внутри workspace"},
			{Name: "source", Type: "string", Description: "Server-owned источник"},
			{Name: "version", Type: "integer", Description: "Версия Artifact"},
			{Name: "purpose", Type: "string", Description: "Server-owned назначение"},
		},
	}
}

// scanAgentRuntimeConfiguration decodes the fixed runtime config/policy row and its stored candidate JSON, mapping either scan or candidate-decoding failure to the existing fixed error. It does not select an account or validate current provider/model availability.
// scanAgentRuntimeConfiguration читает фиксированную runtime config/policy строку и сохранённый JSON кандидатов, заменяя ошибку чтения либо разбора кандидатов прежней фиксированной ошибкой. Аккаунт не выбирает и текущую доступность provider/model не проверяет.
func scanAgentRuntimeConfiguration(scanner rowScanner) (entity.AgentRuntimeConfiguration, error) {
	var item entity.AgentRuntimeConfiguration
	var rawCandidates []byte
	err := scanner.Scan(&item.Ref, &item.Version, &item.AgentRef, &item.RuntimeProfileRef, &item.Provider,
		&item.Model, &item.Digest, &item.CreatedAt, &item.ProviderPolicy.Ref, &item.ProviderPolicy.Version,
		&item.ProviderPolicy.Mode, &rawCandidates, &item.ProviderPolicy.Digest, &item.ProviderPolicy.CreatedAt)
	if err != nil || decodeStrict(rawCandidates, &item.ProviderPolicy.AccountCandidates) != nil {
		return entity.AgentRuntimeConfiguration{}, errors.New("scan agent runtime configuration")
	}
	return item, nil
}

// scanAgentRuntimeConfigurationView decodes the composed config/overlay/environment row, normalizes version aliases, verifies stored policy and image-present content digests, and derives readiness plus safe effective config. Only the existing projectless absent-image exception skips image digests; internal role-contract pins are cleared from the returned projection and caller authorization remains separate.
// scanAgentRuntimeConfigurationView разбирает составную config/overlay/environment строку, нормализует псевдонимы версий, проверяет policy и digest содержимого при наличии образа, вычисляя readiness и safe effective config. Лишь прежнее отсутствие образа без проекта пропускает image digests; внутренние role-contract pins очищаются из результата, а авторизация выполняется отдельно.
func (repository *Repository) scanAgentRuntimeConfigurationView(scanner rowScanner) (entity.AgentRuntimeConfigurationView, error) {
	var view entity.AgentRuntimeConfigurationView
	var rawCandidates, rawPublishedProblems, rawDraftProblems, rawValues, rawSecrets, rawTools []byte
	var managedWorkspace bool
	var rawResources, rawVolumes, rawNetwork, rawKubernetesAccess []byte
	var coreDigest string
	var draftRef, draftState, draftContent, draftDigest *string
	var draftVersion *int64
	var draftCreatedAt, draftPublishedAt *time.Time
	err := scanner.Scan(&view.Configuration.Ref, &view.Configuration.Version, &view.Configuration.AgentRef,
		&view.Configuration.RuntimeProfileRef, &view.Configuration.Provider, &view.Configuration.Model,
		&view.Configuration.Digest, &view.Configuration.CreatedAt, &view.Configuration.ProviderPolicy.Ref,
		&view.Configuration.ProviderPolicy.Version, &view.Configuration.ProviderPolicy.Mode, &rawCandidates,
		&view.Configuration.ProviderPolicy.Digest, &view.Configuration.ProviderPolicy.CreatedAt,
		&view.PublishedOverlay.Ref, &view.PublishedOverlay.Revision, &view.PublishedOverlay.State,
		&view.PublishedOverlay.Content, &view.PublishedOverlay.Digest, &rawPublishedProblems,
		&view.PublishedOverlay.CreatedAt, &view.PublishedOverlay.PublishedAt,
		&draftRef, &draftVersion, &draftState, &draftContent, &draftDigest, &rawDraftProblems,
		&draftCreatedAt, &draftPublishedAt, &view.EnvironmentBinding.Ref, &view.EnvironmentBinding.Version,
		&view.EnvironmentBinding.Digest, &view.Environment.Ref, &view.Environment.Version, &view.Environment.ProjectRef,
		&view.Environment.Name, &view.Environment.Description, &view.Environment.State, &view.Environment.UpdatedAt,
		&view.Environment.CurrentVersion.Ref, &view.Environment.CurrentVersion.Revision, &rawValues, &rawSecrets,
		&view.Environment.CurrentVersion.Image.ArtifactRef, &view.Environment.CurrentVersion.Image.RecipeRef,
		&view.Environment.CurrentVersion.Image.RecipeGeneration, &view.Environment.CurrentVersion.Image.Reference,
		&view.Environment.CurrentVersion.Image.Digest, &view.Environment.CurrentVersion.Image.RoleRuntimeContractRevision,
		&view.Environment.CurrentVersion.Image.RoleRuntimeContractSHA256,
		&view.Environment.CurrentVersion.Image.PlatformOwnedBootstrap, &rawTools, &coreDigest,
		&managedWorkspace, &rawResources, &rawVolumes, &rawNetwork, &rawKubernetesAccess,
		&view.Environment.CurrentVersion.Policy.ResourcesDigest, &view.Environment.CurrentVersion.Policy.VolumesDigest,
		&view.Environment.CurrentVersion.Policy.NetworkDigest, &view.Environment.CurrentVersion.Policy.RBACDigest,
		&view.Environment.CurrentVersion.Digest, &view.Environment.CurrentVersion.CreatedAt, &view.AgentVersion, &view.Environment.ScopeKind, &view.Environment.OrganizationRef)
	if err != nil {
		return entity.AgentRuntimeConfigurationView{}, err
	}
	view.PublishedOverlay.Version = view.PublishedOverlay.Revision
	view.Environment.CurrentVersion.Version = view.Environment.CurrentVersion.Revision
	view.EnvironmentBinding.AgentRef = view.Configuration.AgentRef
	view.EnvironmentBinding.EnvironmentRef = view.Environment.Ref
	view.EnvironmentBinding.VersionRef = view.Environment.CurrentVersion.Ref
	if decodeStrict(rawCandidates, &view.Configuration.ProviderPolicy.AccountCandidates) != nil ||
		decodeStrict(rawPublishedProblems, &view.PublishedOverlay.ValidationMessages) != nil ||
		decodeStrict(rawValues, &view.Environment.CurrentVersion.Values) != nil ||
		decodeStrict(rawSecrets, &view.Environment.CurrentVersion.SecretDescriptors) != nil ||
		decodeStrict(rawTools, &view.Environment.CurrentVersion.Tools) != nil {
		return entity.AgentRuntimeConfigurationView{}, errors.New("decode agent runtime configuration")
	}
	view.Environment.CurrentVersion.Policy, err = decodeRuntimeEnvironmentPolicy(managedWorkspace, rawResources, rawVolumes, rawNetwork,
		rawKubernetesAccess, view.Environment.CurrentVersion.Policy.ResourcesDigest, view.Environment.CurrentVersion.Policy.VolumesDigest,
		view.Environment.CurrentVersion.Policy.NetworkDigest, view.Environment.CurrentVersion.Policy.RBACDigest)
	if err != nil {
		return entity.AgentRuntimeConfigurationView{}, err
	}
	values, secrets := runtimeEnvironmentContract(view.Environment.CurrentVersion)
	if view.Environment.CurrentVersion.Image.Reference != "" {
		if !runtimeEnvironmentVersionDigestsMatch(values, secrets, view.Environment.CurrentVersion, coreDigest) {
			return entity.AgentRuntimeConfigurationView{}, errors.New("runtime environment digest mismatch")
		}
	} else if view.Environment.ProjectRef != "" {
		return entity.AgentRuntimeConfigurationView{}, errors.New("project runtime environment image is absent")
	}
	readiness := repository.runtimeEnvironmentReadiness(view.Environment)
	view.Environment.Ready = readiness.Ready
	view.Environment.ReadinessBlockers = readiness.Blockers
	view.Environment.CurrentVersion.Image.RoleRuntimeContractRevision = 0
	view.Environment.CurrentVersion.Image.RoleRuntimeContractSHA256 = ""
	if draftRef != nil {
		draft := entity.ConfigOverlayVersion{Ref: *draftRef, State: *draftState, Content: *draftContent,
			Digest: *draftDigest, Revision: *draftVersion, Version: *draftVersion, CreatedAt: *draftCreatedAt,
			PublishedAt: draftPublishedAt}
		if decodeStrict(rawDraftProblems, &draft.ValidationMessages) != nil {
			return entity.AgentRuntimeConfigurationView{}, errors.New("decode config overlay validation")
		}
		view.DraftOverlay = &draft
	}
	view.SafeEffectiveConfig, err = runtimecontract.RenderSafeEffectiveConfig(runtimecontract.SafeEffectiveConfigInput{
		ModelProvider: repository.configuredModelProvider(view.Configuration.Provider),
		Model:         view.Configuration.Model, Provider: view.Configuration.Provider, RuntimeProfileRef: view.Configuration.RuntimeProfileRef,
		RuntimeConfigRef: view.Configuration.Ref, RuntimeConfigVersion: view.Configuration.Version, RuntimeConfigDigest: view.Configuration.Digest,
		ProviderPolicyRef: view.Configuration.ProviderPolicy.Ref, ProviderPolicyVersion: view.Configuration.ProviderPolicy.Version,
		ProviderPolicyMode: view.Configuration.ProviderPolicy.Mode, ProviderPolicyDigest: view.Configuration.ProviderPolicy.Digest,
		ConfigOverlayRef: view.PublishedOverlay.Ref, ConfigOverlayVersion: view.PublishedOverlay.Version, ConfigOverlayDigest: view.PublishedOverlay.Digest,
		RuntimeEnvironmentRef: view.Environment.Ref, RuntimeEnvironmentVersion: view.Environment.CurrentVersion.Version,
		RuntimeEnvironmentDigest: view.Environment.CurrentVersion.Digest, EnvironmentBindingRef: view.EnvironmentBinding.Ref,
		EnvironmentBindingVersion: view.EnvironmentBinding.Version, EnvironmentBindingDigest: view.EnvironmentBinding.Digest,
		Overlay: view.PublishedOverlay.Content, Values: values, Secrets: secrets,
	})
	if err != nil {
		return entity.AgentRuntimeConfigurationView{}, err
	}
	return view, nil
}

// scanRuntimeEnvironment decodes the exact environment/current-version SQL projection, validates JSON/policy and both content digests before deriving readiness. It clears internal role-contract pins only after validation and returns the existing fixed errors on malformed stored content; row visibility is the caller/query responsibility.
// scanRuntimeEnvironment разбирает точную environment/current-version SQL-проекцию, проверяет JSON/policy и оба digest содержимого до вычисления readiness. Очищает внутренние role-contract pins лишь после проверки и возвращает прежние фиксированные ошибки повреждённых данных; видимость строки обеспечивает вызывающий/запрос.
func (repository *Repository) scanRuntimeEnvironment(scanner rowScanner) (entity.RuntimeEnvironmentSet, error) {
	var item entity.RuntimeEnvironmentSet
	var managedWorkspace bool
	var rawValues, rawSecrets, rawTools, rawResources, rawVolumes, rawNetwork, rawKubernetesAccess []byte
	var coreDigest string
	err := scanner.Scan(&item.Ref, &item.Version, &item.ProjectRef, &item.Name, &item.Description, &item.State,
		&item.UpdatedAt, &item.CurrentVersion.Ref, &item.CurrentVersion.Revision, &rawValues, &rawSecrets,
		&item.CurrentVersion.Image.ArtifactRef, &item.CurrentVersion.Image.RecipeRef,
		&item.CurrentVersion.Image.RecipeGeneration, &item.CurrentVersion.Image.Reference,
		&item.CurrentVersion.Image.Digest, &item.CurrentVersion.Image.RoleRuntimeContractRevision,
		&item.CurrentVersion.Image.RoleRuntimeContractSHA256,
		&item.CurrentVersion.Image.PlatformOwnedBootstrap, &rawTools,
		&coreDigest, &managedWorkspace, &rawResources, &rawVolumes, &rawNetwork, &rawKubernetesAccess,
		&item.CurrentVersion.Policy.ResourcesDigest, &item.CurrentVersion.Policy.VolumesDigest,
		&item.CurrentVersion.Policy.NetworkDigest, &item.CurrentVersion.Policy.RBACDigest,
		&item.CurrentVersion.Digest, &item.CurrentVersion.CreatedAt, &item.ScopeKind, &item.OrganizationRef)
	if err != nil {
		return entity.RuntimeEnvironmentSet{}, err
	}
	item.CurrentVersion.Version = item.CurrentVersion.Revision
	if decodeStrict(rawValues, &item.CurrentVersion.Values) != nil ||
		decodeStrict(rawSecrets, &item.CurrentVersion.SecretDescriptors) != nil ||
		decodeStrict(rawTools, &item.CurrentVersion.Tools) != nil {
		return entity.RuntimeEnvironmentSet{}, errors.New("decode runtime environment")
	}
	item.CurrentVersion.Policy, err = decodeRuntimeEnvironmentPolicy(managedWorkspace, rawResources, rawVolumes, rawNetwork, rawKubernetesAccess,
		item.CurrentVersion.Policy.ResourcesDigest, item.CurrentVersion.Policy.VolumesDigest,
		item.CurrentVersion.Policy.NetworkDigest, item.CurrentVersion.Policy.RBACDigest)
	if err != nil {
		return entity.RuntimeEnvironmentSet{}, err
	}
	values, secrets := runtimeEnvironmentContract(item.CurrentVersion)
	if !runtimeEnvironmentVersionDigestsMatch(values, secrets, item.CurrentVersion, coreDigest) {
		return entity.RuntimeEnvironmentSet{}, errors.New("runtime environment digest mismatch")
	}
	readiness := repository.runtimeEnvironmentReadiness(item)
	item.Ready = readiness.Ready
	item.ReadinessBlockers = readiness.Blockers
	item.CurrentVersion.Image.RoleRuntimeContractRevision = 0
	item.CurrentVersion.Image.RoleRuntimeContractSHA256 = ""
	return item, nil
}

// scanRuntimeEnvironmentVersion decodes immutable version values, secret/tool descriptors and policy, verifies exact core/full digests and preserves the stored revision as the public version alias. It performs no readiness or authority decision and retains version-specific decode/digest errors.
// scanRuntimeEnvironmentVersion разбирает неизменяемые значения версии, secret/tool descriptors и policy, проверяет точные core/full digest и сохраняет ревизию как публичный псевдоним версии. Readiness и полномочия не определяет, сохраняя отдельные decode/digest ошибки версии.
func scanRuntimeEnvironmentVersion(scanner rowScanner) (entity.RuntimeEnvironmentVersion, error) {
	var item entity.RuntimeEnvironmentVersion
	var managedWorkspace bool
	var rawValues, rawSecrets, rawTools, rawResources, rawVolumes, rawNetwork, rawKubernetesAccess []byte
	var coreDigest string
	if err := scanner.Scan(&item.Ref, &item.Revision, &rawValues, &rawSecrets,
		&item.Image.ArtifactRef, &item.Image.RecipeRef, &item.Image.RecipeGeneration,
		&item.Image.Reference, &item.Image.Digest, &rawTools, &coreDigest,
		&managedWorkspace, &rawResources, &rawVolumes, &rawNetwork, &rawKubernetesAccess,
		&item.Policy.ResourcesDigest, &item.Policy.VolumesDigest, &item.Policy.NetworkDigest, &item.Policy.RBACDigest,
		&item.Digest, &item.CreatedAt); err != nil {
		return entity.RuntimeEnvironmentVersion{}, err
	}
	item.Version = item.Revision
	if decodeStrict(rawValues, &item.Values) != nil || decodeStrict(rawSecrets, &item.SecretDescriptors) != nil ||
		decodeStrict(rawTools, &item.Tools) != nil {
		return entity.RuntimeEnvironmentVersion{}, errors.New("decode runtime environment version")
	}
	var err error
	item.Policy, err = decodeRuntimeEnvironmentPolicy(managedWorkspace, rawResources, rawVolumes, rawNetwork, rawKubernetesAccess,
		item.Policy.ResourcesDigest, item.Policy.VolumesDigest, item.Policy.NetworkDigest, item.Policy.RBACDigest)
	if err != nil {
		return entity.RuntimeEnvironmentVersion{}, err
	}
	values, secrets := runtimeEnvironmentContract(item)
	if !runtimeEnvironmentVersionDigestsMatch(values, secrets, item, coreDigest) {
		return entity.RuntimeEnvironmentVersion{}, errors.New("runtime environment version digest mismatch")
	}
	return item, nil
}

// scanRuntimeVersionRows collects the supplied bounded-query rows using the exact typed version decoder, preserving row order and mapping scan/iteration failures to Unavailable without returning partial success. It allocates limit+1 capacity for caller pagination; query bounds, row Close and transaction commit remain caller-owned.
// scanRuntimeVersionRows собирает строки переданного ограниченного запроса точным типизированным декодером версий, сохраняя порядок и заменяя ошибки чтения/итерации на Unavailable без частичного успеха. Выделяет capacity limit+1 для пагинации; границы запроса, Close rows и commit транзакции остаются у вызывающего.
func scanRuntimeVersionRows[T any](rows pgx.Rows, limit int32, scan func(rowScanner) (T, error)) ([]T, error) {
	items, err := collectTypedRows(rows, limit, scan)
	if err != nil {
		return nil, err
	}
	if rows.Err() != nil {
		return nil, errs.ErrUnavailable
	}
	return items, nil
}

// runtimeEnvironmentVersionDigestsMatch checks both stored core and full-policy digests against the canonical version inputs, returning false on contract validation error or either mismatch. It neither mutates data nor chooses the caller-specific absent-image exception or public error text.
// runtimeEnvironmentVersionDigestsMatch сверяет сохранённые core и full-policy digest с каноническими входами версии, возвращая false при ошибке контракта или любом несовпадении. Данные не меняет и не выбирает исключение отсутствующего образа либо публичный текст ошибки вызывающего.
func runtimeEnvironmentVersionDigestsMatch(values []runtimecontract.RuntimeEnvironmentValue, secrets []runtimecontract.RuntimeSecretProjection, version entity.RuntimeEnvironmentVersion, coreDigest string) bool {
	actualCore, actualFull, err := runtimeEnvironmentConfigurationDigests(values, secrets, version.Image, version.Tools, version.Policy)
	return err == nil && actualCore == coreDigest && actualFull == version.Digest
}

// decodeRuntimeEnvironmentPolicy decodes all four stored policy sections, normalizes them through the shared runtime contract and requires every resource/volume/network/RBAC digest to match. Any malformed section or mismatch returns the existing fixed error without trusting the stored digests as authority.
// decodeRuntimeEnvironmentPolicy разбирает четыре сохранённые секции policy, нормализует общим runtime-контрактом и требует совпадения каждого resource/volume/network/RBAC digest. Повреждённая секция или несовпадение возвращает прежнюю фиксированную ошибку; сохранённые digest полномочиями не считаются.
func decodeRuntimeEnvironmentPolicy(
	managedWorkspace bool,
	rawResources, rawVolumes, rawNetwork, rawKubernetesAccess []byte,
	resourcesDigest, volumesDigest, networkDigest, rbacDigest string,
) (runtimecontract.RuntimeEnvironmentPolicy, error) {
	policy := runtimecontract.RuntimeEnvironmentPolicy{ManagedWorkspace: managedWorkspace}
	if decodeStrict(rawResources, &policy.Resources) != nil || decodeStrict(rawVolumes, &policy.Volumes) != nil ||
		decodeStrict(rawNetwork, &policy.Network) != nil || decodeStrict(rawKubernetesAccess, &policy.KubernetesAccess) != nil {
		return runtimecontract.RuntimeEnvironmentPolicy{}, errors.New("decode runtime environment policy")
	}
	normalized, err := runtimecontract.NormalizeRuntimeEnvironmentPolicy(policy)
	if err != nil || normalized.ResourcesDigest != resourcesDigest || normalized.VolumesDigest != volumesDigest ||
		normalized.NetworkDigest != networkDigest || normalized.RBACDigest != rbacDigest {
		return runtimecontract.RuntimeEnvironmentPolicy{}, errors.New("runtime environment policy digest mismatch")
	}
	return normalized, nil
}

// runtimeEnvironmentContract copies non-secret values and secret object-identity/digest descriptors in their original order into non-nil runtime-contract slices, including empty input. It does not read secret material, reorder bindings or validate ownership.
// runtimeEnvironmentContract копирует несекретные значения и secret object-identity/digest дескрипторы в исходном порядке в non-nil runtime-contract срезы, включая пустой вход. Значения секретов не читает, привязки не сортирует и владение не проверяет.
func runtimeEnvironmentContract(version entity.RuntimeEnvironmentVersion) ([]runtimecontract.RuntimeEnvironmentValue, []runtimecontract.RuntimeSecretProjection) {
	values := runtimeEnvironmentValuesContract(version.Values)
	secrets := make([]runtimecontract.RuntimeSecretProjection, 0, len(version.SecretDescriptors))
	for _, item := range version.SecretDescriptors {
		secrets = append(secrets, runtimecontract.RuntimeSecretProjection{Name: item.Name, SecretName: item.SecretName,
			SecretKey: item.SecretKey, SecretUID: item.SecretUID, SecretResourceVersion: item.SecretResourceVersion,
			ContentSHA256: item.ContentSHA256})
	}
	return values, secrets
}

// decodeStrict decodes one stored JSON value with DisallowUnknownFields and a fixed error on failure. This existing helper does not explicitly enforce EOF or reject duplicate object keys; callers must not treat its name as proof of those additional guards.
// decodeStrict разбирает одно сохранённое JSON-значение с DisallowUnknownFields и фиксированной ошибкой при отказе. Существующий helper явно не проверяет EOF и не отклоняет повторные ключи объекта; его имя не доказывает наличие этих дополнительных guards.
func decodeStrict(raw []byte, target any) error {
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if decoder.Decode(target) != nil {
		return errors.New("invalid stored JSON")
	}
	return nil
}

// versionCursor maps an empty initial cursor to zero and otherwise parses a positive signed decimal int64, rejecting parse errors and nonpositive values. The numeric position is not a signature or proof of resource access.
// versionCursor преобразует пустой начальный курсор в ноль, иначе разбирает положительный знаковый десятичный int64, отклоняя ошибку разбора и неположительное значение. Числовая позиция не является подписью и доказательством доступа к ресурсу.
func versionCursor(token string) (int64, error) {
	if token == "" {
		return 0, nil
	}
	value, err := strconv.ParseInt(token, 10, 64)
	if err != nil || value < 1 {
		return 0, errors.New("invalid version cursor")
	}
	return value, nil
}

// runtimeEnvironmentValuesContract copies public environment name/value pairs into an independent,
// ordered runtime-contract slice, keeping duplicates for the caller validator and allocating an
// empty slice even for nil input. It performs no validation, normalization, secret read or hashing.
// runtimeEnvironmentValuesContract копирует публичные пары имени и значения в независимый
// упорядоченный срез runtime-контракта, сохраняя повторы для проверки вызывающим и создавая пустой
// срез даже при nil на входе. Не проверяет, не нормализует, не читает секреты и не хеширует данные.
func runtimeEnvironmentValuesContract(input []entity.RuntimeEnvironmentValue) []runtimecontract.RuntimeEnvironmentValue {
	values := make([]runtimecontract.RuntimeEnvironmentValue, 0, len(input))
	for _, item := range input {
		values = append(values, runtimecontract.RuntimeEnvironmentValue{Name: item.Name, Value: item.Value})
	}
	return values
}
