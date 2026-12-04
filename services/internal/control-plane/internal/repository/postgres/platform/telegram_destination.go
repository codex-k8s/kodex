package platform

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

var (
	// queryPersonalTelegramRead resolves only the exact active user and project destination.
	// queryPersonalTelegramRead читает настройку только точного активного пользователя и проекта.
	//go:embed sql/telegram_personal_destination__read.sql
	queryPersonalTelegramRead string
	// queryPersonalTelegramCreate assigns a private connection bound to the exact shipped package.
	// queryPersonalTelegramCreate создаёт закрытое подключение с точной поставляемой версией пакета.
	//go:embed sql/telegram_personal_destination__create.sql
	queryPersonalTelegramCreate string
	// queryPersonalTelegramBind makes a new connection reachable only from its private scope.
	// queryPersonalTelegramBind открывает новое подключение лишь в собственной области.
	//go:embed sql/telegram_personal_destination__bind.sql
	queryPersonalTelegramBind string
	// queryPersonalTelegramConfigure pins the current protected credential and invalidates prior eligibility.
	// queryPersonalTelegramConfigure закрепляет реквизиты и прекращает прежний допуск.
	//go:embed sql/telegram_personal_destination__configure.sql
	queryPersonalTelegramConfigure string
	// queryPersonalTelegramRevoke closes the current destination and clears the active credential pin.
	// queryPersonalTelegramRevoke отключает текущий адрес и снимает привязку активных реквизитов.
	//go:embed sql/telegram_personal_destination__revoke.sql
	queryPersonalTelegramRevoke string
	// queryPersonalTelegramLock serializes competing changes for the same project and user.
	// queryPersonalTelegramLock упорядочивает конкурирующие изменения пользователя в проекте.
	//go:embed sql/telegram_personal_destination__lock.sql
	queryPersonalTelegramLock string
	// queryPersonalTelegramMatch distinguishes a private exact owner from a legacy shared connection.
	// queryPersonalTelegramMatch отличает точного владельца закрытого подключения от общего подключения.
	//go:embed sql/telegram_personal_destination__match.sql
	queryPersonalTelegramMatch string
	// queryExpirePersonalTelegramTests closes timed-out or no-longer-authorized checks in bounded batches.
	// queryExpirePersonalTelegramTests закрывает просроченные или более недоступные проверки ограниченными пакетами.
	//go:embed sql/telegram_personal_destination__expire_tests.sql
	queryExpirePersonalTelegramTests string
)

// personalTelegramDestinationRow adds the internal connection ID to the safe view for owner changes.
// personalTelegramDestinationRow добавляет к безопасному представлению внутренний ID подключения для записи.
type personalTelegramDestinationRow struct {
	id   string
	view entity.PersonalTelegramDestination
}

// personalTelegramProjectTx checks the signed project and independently requires an active user.
// personalTelegramProjectTx проверяет подписанный проект и отдельно требует активного пользователя.
func personalTelegramProjectTx(ctx context.Context, tx pgx.Tx, current scope, projectRef string) (string, error) {
	if current.authorityProjectID == "" || current.actorID == "" {
		return "", errs.ErrForbidden
	}
	projectID, err := telegramProjectOwnerTx(ctx, tx, current, projectRef, "project.view")
	if err != nil {
		return "", err
	}
	var actorID string
	err = tx.QueryRow(ctx, queryEmailPersonalActor, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "subject_id": current.actorID,
	}).Scan(&actorID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errs.ErrForbidden
	}
	if err != nil || actorID != current.actorID {
		return "", errs.ErrUnavailable
	}
	return projectID, nil
}

// personalTelegramScopeArgs binds every destination lookup to the verified tenant and user, plus the resolved project.
// personalTelegramScopeArgs привязывает чтение настройки к проверенным пользователю, организации и разрешённому проекту.
func personalTelegramScopeArgs(current scope, projectID string) pgx.StrictNamedArgs {
	return pgx.StrictNamedArgs{"organization_id": current.organizationID, "project_id": projectID, "subject_id": current.actorID}
}

// readPersonalTelegramDestinationTx maps only closed internal states and refuses malformed address metadata.
// readPersonalTelegramDestinationTx отображает только известные внутренние состояния и отклоняет неправильные метаданные.
func readPersonalTelegramDestinationTx(ctx context.Context, tx pgx.Tx, current scope, projectID, projectRef string) (*personalTelegramDestinationRow, error) {
	row := &personalTelegramDestinationRow{view: entity.PersonalTelegramDestination{ProjectRef: projectRef}}
	var enabled bool
	var state string
	err := tx.QueryRow(ctx, queryPersonalTelegramRead, personalTelegramScopeArgs(current, projectID)).Scan(
		&row.id, &row.view.ConnectionRef, &row.view.Version, &state, &enabled,
		&row.view.ChatID, &row.view.BotID, &row.view.CredentialConfigured)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil || row.view.Version < 1 || row.view.BotID < 1 || row.view.ChatID == "" {
		return nil, errs.ErrUnavailable
	}
	switch {
	case !enabled && state == "DISABLED" && !row.view.CredentialConfigured:
		row.view.State = "DISABLED"
	case enabled && state == "TESTING" && row.view.CredentialConfigured:
		row.view.State = "CHECKING"
	case enabled && state == "CONNECTED" && row.view.CredentialConfigured:
		row.view.State = "READY"
	case enabled && state == "DEGRADED" && row.view.CredentialConfigured:
		row.view.State = "CHECK_FAILED"
	default:
		return nil, errs.ErrUnavailable
	}
	return row, nil
}

// GetPersonalTelegramDestination checks the real project permission before any state or credential preparation.
// GetPersonalTelegramDestination проверяет фактическое право проекта до чтения состояния либо подготовки учётных данных.
func (repository *Repository) GetPersonalTelegramDestination(ctx context.Context, principal value.Principal, projectRef string) (*entity.PersonalTelegramDestination, error) {
	if principal.CallerWorkload != "control-api-gateway" || principal.Permission != controlplaneclient.ReadPersonalTelegramDestinationOperation {
		return nil, errs.ErrForbidden
	}
	current, tx, err := repository.beginScopedTransaction(ctx, principal, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	projectID, err := personalTelegramProjectTx(ctx, tx, current, projectRef)
	if err != nil {
		return nil, err
	}
	row, err := readPersonalTelegramDestinationTx(ctx, tx, current, projectID, projectRef)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, errs.ErrUnavailable
	}
	if row == nil {
		return nil, nil
	}
	return &row.view, nil
}

// CheckPersonalTelegramCredentialWrite checks current permission and OCC or an exact receipt
// before using external credential storage. The final owner transaction repeats the checks.
// CheckPersonalTelegramCredentialWrite проверяет полномочия и версию или точную квитанцию до
// записи реквизитов. Конечная транзакция владельца повторяет проверки.
func (repository *Repository) CheckPersonalTelegramCredentialWrite(ctx context.Context, principal value.Principal, mutation value.Mutation, change port.PersonalTelegramDestinationChange) (*entity.PersonalTelegramDestination, error) {
	operation := controlplaneclient.ConfigurePersonalTelegramDestinationOperation
	if principal.CallerWorkload != "control-api-gateway" || principal.Permission != operation {
		return nil, errs.ErrForbidden
	}
	mutation = personalTelegramMutation(mutation, operation, change)
	if mutation.Validate() != nil {
		return nil, errs.ErrInvalid
	}
	current, tx, err := repository.beginScopedTransaction(ctx, principal, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	projectID, err := personalTelegramProjectTx(ctx, tx, current, change.ProjectRef)
	if err != nil {
		return nil, err
	}
	var digest string
	var encoded []byte
	err = tx.QueryRow(ctx, queryCommandsExecuteSelectIdempotencyReceiptsOrganizationIdActorIdOperation,
		current.organizationID, current.actorID, operation, mutation.IdempotencyKey).Scan(&digest, &encoded)
	var receipt *entity.PersonalTelegramDestination
	switch {
	case err == nil:
		if digest != mutation.IntentDigest {
			return nil, errs.ErrIdempotencyReuse
		}
		var result command.Result
		if json.Unmarshal(encoded, &result) != nil || result.PersonalTelegramDestination == nil ||
			result.PersonalTelegramDestination.ProjectRef != change.ProjectRef {
			return nil, errs.ErrUnavailable
		}
		receipt = result.PersonalTelegramDestination
	case errors.Is(err, pgx.ErrNoRows):
		row, err := readPersonalTelegramDestinationTx(ctx, tx, current, projectID, change.ProjectRef)
		if err != nil {
			return nil, err
		}
		if !personalTelegramVersionMatches(row, mutation.ExpectedVersion) {
			return nil, errs.ErrVersionMismatch
		}
	default:
		return nil, errs.ErrUnavailable
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, errs.ErrUnavailable
	}
	return receipt, nil
}

// personalTelegramVersionMatches distinguishes a first setup from an exact update.
// personalTelegramVersionMatches отличает первую настройку от изменения точной версии.
func personalTelegramVersionMatches(row *personalTelegramDestinationRow, expected *int64) bool {
	if row == nil {
		return expected == nil
	}
	return expected != nil && *expected == row.view.Version
}

// personalTelegramMutation hashes the caller's semantic intent independently of the mutable
// Kubernetes resource version. A retry of the same input can read the original receipt.
// personalTelegramMutation вычисляет digest смысла команды без изменяемой версии Kubernetes.
// Повтор того же ввода может прочитать исходную квитанцию.
func personalTelegramMutation(mutation value.Mutation, operation string, change port.PersonalTelegramDestinationChange) value.Mutation {
	mutation.Operation = operation
	mutation.IntentDigest = interactionDigest(operation, string(asJSON(struct {
		ProjectRef, ChatID, CredentialSHA256 string
		BotID                                int64
		Expected                             *int64
	}{
		ProjectRef: change.ProjectRef, ChatID: change.ChatID, BotID: change.BotID,
		CredentialSHA256: change.CredentialSHA256, Expected: mutation.ExpectedVersion,
	})))
	return mutation
}

// ConfigurePersonalTelegramDestination commits a protected descriptor through the normal owner receipt and audit path.
// ConfigurePersonalTelegramDestination сохраняет закрытый дескриптор через штатную квитанцию владельца и аудит.
func (repository *Repository) ConfigurePersonalTelegramDestination(ctx context.Context, principal value.Principal, mutation value.Mutation, change port.PersonalTelegramDestinationChange) (entity.PersonalTelegramDestination, error) {
	return repository.executePersonalTelegramDestination(ctx, principal, mutation, command.ConfigurePersonalTelegramDestination,
		controlplaneclient.ConfigurePersonalTelegramDestinationOperation, change)
}

// RevokePersonalTelegramDestination records the caller's exact versioned disable operation with the same receipt semantics.
// RevokePersonalTelegramDestination фиксирует отключение точной версии пользователя через тот же механизм квитанций.
func (repository *Repository) RevokePersonalTelegramDestination(ctx context.Context, principal value.Principal, mutation value.Mutation, projectRef string) (entity.PersonalTelegramDestination, error) {
	return repository.executePersonalTelegramDestination(ctx, principal, mutation, command.RevokePersonalTelegramDestination,
		controlplaneclient.RevokePersonalTelegramDestinationOperation, port.PersonalTelegramDestinationChange{ProjectRef: projectRef})
}

// executePersonalTelegramDestination builds a deterministic protected digest and requires an owner receipt.
// executePersonalTelegramDestination вычисляет стабильный закрытый digest и требует квитанцию владельца.
func (repository *Repository) executePersonalTelegramDestination(ctx context.Context, principal value.Principal, mutation value.Mutation, kind command.Kind, operation string, change port.PersonalTelegramDestinationChange) (entity.PersonalTelegramDestination, error) {
	mutation = personalTelegramMutation(mutation, operation, change)
	if mutation.Validate() != nil {
		return entity.PersonalTelegramDestination{}, errs.ErrInvalid
	}
	result, err := repository.Execute(ctx, command.Command{Kind: kind, Principal: principal, Mutation: mutation, Payload: change})
	if err != nil {
		return entity.PersonalTelegramDestination{}, err
	}
	if result.PersonalTelegramDestination == nil {
		return entity.PersonalTelegramDestination{}, errs.ErrUnavailable
	}
	return *result.PersonalTelegramDestination, nil
}

// authorizePersonalTelegramDestinationTx verifies caller and scope before even replaying an existing receipt.
// authorizePersonalTelegramDestinationTx проверяет caller и область до чтения сохранённой квитанции.
func (repository *Repository) authorizePersonalTelegramDestinationTx(ctx context.Context, tx pgx.Tx, current scope, input command.Command) error {
	change, ok := input.Payload.(port.PersonalTelegramDestinationChange)
	expectedPermission := controlplaneclient.ConfigurePersonalTelegramDestinationOperation
	if input.Kind == command.RevokePersonalTelegramDestination {
		expectedPermission = controlplaneclient.RevokePersonalTelegramDestinationOperation
	}
	if !ok || input.Principal.CallerWorkload != "control-api-gateway" || input.Principal.Permission != expectedPermission {
		return errs.ErrForbidden
	}
	if input.Kind == command.RevokePersonalTelegramDestination && input.Mutation.ExpectedVersion == nil {
		return errs.ErrInvalid
	}
	_, err := personalTelegramProjectTx(ctx, tx, current, change.ProjectRef)
	return err
}

// changePersonalTelegramDestinationTx serializes setup revisions, stale test cancellation and the new read-only verification.
// changePersonalTelegramDestinationTx упорядочивает ревизии, отзыв устаревшей проверки и постановку новой проверки чтением.
func (repository *Repository) changePersonalTelegramDestinationTx(ctx context.Context, tx pgx.Tx, current scope, input command.Command) (commandOutcome, error) {
	change := input.Payload.(port.PersonalTelegramDestinationChange)
	projectID, err := personalTelegramProjectTx(ctx, tx, current, change.ProjectRef)
	if err != nil {
		return commandOutcome{}, err
	}
	if _, err := tx.Exec(ctx, queryPersonalTelegramLock, personalTelegramScopeArgs(current, projectID)); err != nil {
		return commandOutcome{}, errs.ErrUnavailable
	}
	row, err := readPersonalTelegramDestinationTx(ctx, tx, current, projectID, change.ProjectRef)
	if err != nil {
		return commandOutcome{}, err
	}
	expected := input.Mutation.ExpectedVersion
	if !personalTelegramVersionMatches(row, expected) {
		return commandOutcome{}, errs.ErrVersionMismatch
	}
	summary := "i18n:TELEGRAM_PERSONAL_DESTINATION_CONFIGURED"
	if input.Kind == command.RevokePersonalTelegramDestination {
		err = revokePersonalTelegramDestinationTx(ctx, tx, current, row)
		summary = "i18n:TELEGRAM_PERSONAL_DESTINATION_REVOKED"
	} else {
		err = repository.configurePersonalTelegramDestinationTx(ctx, tx, current, projectID, row, change)
	}
	if err != nil {
		return commandOutcome{}, err
	}
	row, err = readPersonalTelegramDestinationTx(ctx, tx, current, projectID, change.ProjectRef)
	if err != nil || row == nil {
		return commandOutcome{}, errs.ErrUnavailable
	}
	return commandOutcome{result: command.Result{PersonalTelegramDestination: &row.view}, projectID: projectID, projectRef: change.ProjectRef,
		resourceKind: "PROJECT", resourceRef: change.ProjectRef, summary: summary}, nil
}

// revokePersonalTelegramDestinationTx clears the active pin and cancels verification; the existing
// connection-version trigger invalidates any delivery authority on the previous exact version.
// revokePersonalTelegramDestinationTx очищает активный pin и отзывает проверку. Существующий
// триггер изменения версии отзывает полномочия доставки прежней точной версии.
func revokePersonalTelegramDestinationTx(ctx context.Context, tx pgx.Tx, current scope, row *personalTelegramDestinationRow) error {
	var version int64
	err := tx.QueryRow(ctx, queryPersonalTelegramRevoke, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "connection_id": row.id, "version": row.view.Version,
	}).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return errs.ErrVersionMismatch
	}
	if err != nil {
		return mapWriteError(err)
	}
	return cancelPersonalTelegramVerificationTx(ctx, tx, current, row.view.ConnectionRef)
}

// cancelPersonalTelegramVerificationTx releases obsolete due and claimed tests before a new verification can be created.
// cancelPersonalTelegramVerificationTx закрывает прежние ожидающие и захваченные проверки до постановки новой.
func cancelPersonalTelegramVerificationTx(ctx context.Context, tx pgx.Tx, current scope, connectionRef string) error {
	_, err := tx.Exec(ctx, queryConfigurationChangeconnectionUpdateIntegrationConnectionTestsStateLeaseRefFenceDigest,
		pgx.StrictNamedArgs{"organization_id": current.organizationID, "connection_ref": connectionRef})
	if err != nil {
		return mapWriteError(err)
	}
	return nil
}

// configurePersonalTelegramDestinationTx commits only fixed Telegram coordinates, an optional
// protected credential, and one existing owner-health job. Changing a chat cannot switch bots.
// configurePersonalTelegramDestinationTx сохраняет фиксированные координаты Telegram, закрытые
// реквизиты при замене и одну штатную проверку. Изменение чата не подменяет бота.
func (repository *Repository) configurePersonalTelegramDestinationTx(ctx context.Context, tx pgx.Tx, current scope, projectID string, row *personalTelegramDestinationRow, change port.PersonalTelegramDestinationChange) error {
	botID := change.BotID
	if change.Credential != nil {
		if !validIntegrationCredentialInput(true, change.Credential) || len(change.MaterializationRef) != 44 ||
			!strings.HasPrefix(change.MaterializationRef, "integration-") || !strings.HasSuffix(change.Credential.SecretRef, "#"+change.MaterializationRef) ||
			change.Credential.ContentSHA256 != change.CredentialSHA256 {
			return errs.ErrInvalid
		}
	} else {
		if row == nil || !row.view.CredentialConfigured || change.BotID != 0 || change.MaterializationRef != "" || change.CredentialSHA256 != "" {
			return errs.ErrInvalid
		}
		botID = row.view.BotID
	}
	configuration := map[string]string{
		"base_url": integrationpackage.TelegramAPIOrigin, "bot_id": strconv.FormatInt(botID, 10),
		"chat_id": change.ChatID, "topic": integrationpackage.TelegramNoTopic,
	}
	if _, err := integrationpackage.ParseTelegramConfiguration(configuration); err != nil {
		return errs.ErrInvalid
	}
	if row == nil {
		var err error
		row, err = repository.createPersonalTelegramConnectionTx(ctx, tx, current, projectID, configuration)
		if err != nil {
			return err
		}
	}
	var credentialID string
	if change.Credential != nil {
		credentialRef, err := newRef("icr")
		if err != nil {
			return errs.ErrUnavailable
		}
		credential := *change.Credential
		err = tx.QueryRow(ctx, queryConfigurationChangeconnectionInsertCredentialRevision,
			credentialRef, current.organizationID, row.id, credential.SecretRef, credential.SecretUID,
			credential.SecretResourceVersion, credential.ContentSHA256, current.actorID,
		).Scan(&credentialID, &credential.Ref, &credential.Revision, &credential.SecretRef, &credential.SecretUID,
			&credential.SecretResourceVersion, &credential.ContentSHA256, &credential.CreatedAt)
		if err != nil {
			return mapWriteError(err)
		}
	}
	var version int64
	err := tx.QueryRow(ctx, queryPersonalTelegramConfigure, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "connection_id": row.id, "version": row.view.Version,
		"configuration": asJSON(configuration), "credential_id": credentialID, "materialization_ref": change.MaterializationRef,
	}).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return errs.ErrVersionMismatch
	}
	if err != nil {
		return mapWriteError(err)
	}
	if err := cancelPersonalTelegramVerificationTx(ctx, tx, current, row.view.ConnectionRef); err != nil {
		return err
	}
	testRef, err := newRef("tst")
	if err != nil {
		return errs.ErrUnavailable
	}
	var testID string
	err = tx.QueryRow(ctx, queryConfigurationChangeconnectionInsertIntegrationConnectionTestsRefConnectionIdCreatedBy,
		testRef, current.organizationID, row.id, current.actorID, string(integrationpackage.CredentialDeliveryToken), "", "").Scan(&testID)
	return mapWriteError(err)
}

// createPersonalTelegramConnectionTx assigns the exact shipped connection and private project binding together.
// createPersonalTelegramConnectionTx назначает точное поставляемое подключение вместе с его закрытой привязкой к проекту.
func (repository *Repository) createPersonalTelegramConnectionTx(ctx context.Context, tx pgx.Tx, current scope, projectID string, configuration map[string]string) (*personalTelegramDestinationRow, error) {
	definition, exists := repository.integrationDefinitions["telegram"]
	if !exists || !definition.ExecutableBy(integrationpackage.OwnerInteractionGateway, integrationpackage.RouteInteraction) {
		return nil, errs.ErrUnavailable
	}
	ref, err := newRef("int")
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	row := &personalTelegramDestinationRow{view: entity.PersonalTelegramDestination{ConnectionRef: ref}}
	err = tx.QueryRow(ctx, queryPersonalTelegramCreate, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "subject_id": current.actorID, "connection_ref": ref,
		"configuration": asJSON(configuration), "definition_version": definition.Metadata.Version, "definition_digest": definition.Digest,
	}).Scan(&row.id, &row.view.Version)
	if err != nil {
		return nil, mapWriteError(err)
	}
	args := personalTelegramScopeArgs(current, projectID)
	args["connection_id"] = row.id
	if _, err := tx.Exec(ctx, queryPersonalTelegramBind, args); err != nil {
		return nil, mapWriteError(err)
	}
	return row, nil
}

// personalTelegramConnectionMatchTx checks whether a ref is private and, separately, exactly owned by this project and subject.
// personalTelegramConnectionMatchTx выясняет, закрыта ли ссылка и принадлежит ли она точному проекту и пользователю.
func personalTelegramConnectionMatchTx(ctx context.Context, tx pgx.Tx, current scope, ref, projectID, subjectID string) (personal, owned bool, err error) {
	err = tx.QueryRow(ctx, queryPersonalTelegramMatch, pgx.StrictNamedArgs{"organization_id": current.organizationID,
		"connection_ref": ref, "project_id": projectID, "subject_id": subjectID}).Scan(&personal, &owned)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, errs.ErrNotFound
	}
	if err != nil {
		return false, false, errs.ErrUnavailable
	}
	return personal, owned, nil
}
