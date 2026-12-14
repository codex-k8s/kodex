package platform

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strings"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/modeldiscovery"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/modeloffer"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

var (
	// modelOfferRef matches only the bounded locator issued for a model offer.
	// modelOfferRef сопоставляет только ограниченный локатор предложения модели.
	modelOfferRef = regexp.MustCompile(`^moffer_[A-Za-z0-9_-]{1,80}$`)

	// modelOfferAccountRef matches an exact opaque account ref before database work.
	// modelOfferAccountRef проверяет точный непрозрачный ref аккаунта перед запросом в базу.
	modelOfferAccountRef = regexp.MustCompile(`^pacc_[A-Za-z0-9_-]{1,80}$`)

	// queryModelOfferAccount resolves the scoped, nondeleted account for a snapshot read.
	// queryModelOfferAccount разрешает неудалённый аккаунт в области чтения снимка.
	//go:embed sql/provider_model_offers__read_account.sql
	queryModelOfferAccount string
	// queryModelOfferLockAccount serializes offer writes with account deletion and edits.
	// queryModelOfferLockAccount сериализует запись предложений с правкой и удалением аккаунта.
	//go:embed sql/provider_model_offers__lock_account.sql
	queryModelOfferLockAccount string
	// queryModelOfferList reads the latest immutable revision of each offer under one account.
	// queryModelOfferList выбирает последнюю неизменяемую редакцию каждого предложения аккаунта.
	//go:embed sql/provider_model_offers__list.sql
	queryModelOfferList string
	// queryModelOfferLatest resolves one existing offer after locking its account.
	// queryModelOfferLatest разрешает одно существующее предложение после блокировки аккаунта.
	//go:embed sql/provider_model_offers__latest.sql
	queryModelOfferLatest string
	// queryModelOfferReceipt recovers an exact mutation receipt even after later edits.
	// queryModelOfferReceipt восстанавливает квитанцию той же записи даже после следующих правок.
	//go:embed sql/provider_model_offers__receipt.sql
	queryModelOfferReceipt string
	// queryModelOfferInsert appends one immutable revision and bounds the distinct offer count.
	// queryModelOfferInsert добавляет неизменяемую редакцию и ограничивает число предложений.
	//go:embed sql/provider_model_offers__insert.sql
	queryModelOfferInsert string
)

// providerModelOfferAccount holds identifiers resolved under the account audience and row lock.
// providerModelOfferAccount хранит идентификаторы, разрешённые в области аккаунта и его блокировки.
type providerModelOfferAccount struct {
	ref, id, key string
	canEdit      bool
}

// providerModelOfferChange binds complete editable metadata and exact replay details to the same mutation.
// providerModelOfferChange связывает полные редактируемые данные и условия повтора с одной командой.
type providerModelOfferChange struct {
	OfferRef string
	Create   *entity.ProviderModelOfferCreate
	Spec     entity.ProviderModelOfferSpec
	Archived bool
	Expected *int64
}

// ListProviderModelOffers returns the latest authorized offer revisions without using them as account readiness evidence.
// ListProviderModelOffers возвращает последние доступные редакции, не используя их в качестве доказательства готовности аккаунта.
func (repository *Repository) ListProviderModelOffers(ctx context.Context, principal value.Principal, accountRef string) (entity.ProviderModelOfferPage, error) {
	if !modelOfferAccountRef.MatchString(accountRef) {
		return entity.ProviderModelOfferPage{}, errs.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, catalogQueryTimeout)
	defer cancel()
	current, tx, err := repository.beginScopedSnapshotRead(ctx, principal)
	if err != nil {
		return entity.ProviderModelOfferPage{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	account, err := repository.providerModelOfferAccount(ctx, tx, current, accountRef, false)
	if err != nil {
		return entity.ProviderModelOfferPage{}, err
	}
	rows, err := tx.Query(ctx, queryModelOfferList, pgx.StrictNamedArgs{"organization_id": current.organizationID, "account_id": account.id})
	if err != nil {
		return entity.ProviderModelOfferPage{}, errs.ErrUnavailable
	}
	defer rows.Close()
	page := entity.ProviderModelOfferPage{Items: []entity.ProviderModelOffer{}, CanEdit: account.canEdit}
	for rows.Next() {
		record, _, err := scanProviderModelOffer(rows, account)
		if err != nil {
			return entity.ProviderModelOfferPage{}, errs.ErrUnavailable
		}
		page.Items = append(page.Items, record)
	}
	if rows.Err() != nil || len(page.Items) > 128 || tx.Commit(ctx) != nil {
		return entity.ProviderModelOfferPage{}, errs.ErrUnavailable
	}
	return page, nil
}

// CreateProviderModelOffer creates revision one after authorizing the current account and resolving any import source.
// CreateProviderModelOffer создаёт первую редакцию после проверки текущего аккаунта и источника импорта.
func (repository *Repository) CreateProviderModelOffer(ctx context.Context, principal value.Principal, accountRef string, mutation value.Mutation, input entity.ProviderModelOfferCreate) (entity.ProviderModelOffer, error) {
	if mutation.ExpectedVersion != nil || !modeloffer.ValidIdentity(input.ModelID, input.Plan) ||
		(input.CatalogProviderID == "") != (input.CatalogDigest == "") || len(input.CatalogProviderID) > 128 || len(input.CatalogDigest) > 64 {
		return entity.ProviderModelOffer{}, errs.ErrInvalid
	}
	return repository.changeProviderModelOffer(ctx, principal, accountRef, mutation, providerModelOfferChange{Create: &input, Spec: input.Spec})
}

// UpdateProviderModelOffer preserves identity and append-only history while changing metadata or archive state.
// UpdateProviderModelOffer сохраняет идентичность и историю редакций при изменении свойств или архивации.
func (repository *Repository) UpdateProviderModelOffer(ctx context.Context, principal value.Principal, accountRef, offerRef string, mutation value.Mutation, spec entity.ProviderModelOfferSpec, archived bool) (entity.ProviderModelOffer, error) {
	if !modelOfferRef.MatchString(offerRef) || mutation.ExpectedVersion == nil || *mutation.ExpectedVersion < 1 || *mutation.ExpectedVersion >= math.MaxInt32 {
		return entity.ProviderModelOffer{}, errs.ErrInvalid
	}
	return repository.changeProviderModelOffer(ctx, principal, accountRef, mutation, providerModelOfferChange{OfferRef: offerRef, Expected: mutation.ExpectedVersion, Spec: spec, Archived: archived})
}

// changeProviderModelOffer serializes exact account authorization, replay, OCC, revision insert and audit in one transaction.
// changeProviderModelOffer сериализует проверку аккаунта, повтор, версию, вставку редакции и аудит в одной транзакции.
func (repository *Repository) changeProviderModelOffer(ctx context.Context, principal value.Principal, accountRef string, mutation value.Mutation, change providerModelOfferChange) (entity.ProviderModelOffer, error) {
	if !modelOfferAccountRef.MatchString(accountRef) || !modeloffer.ValidSpec(change.Spec) ||
		len(mutation.IdempotencyKey) < 8 || len(mutation.IdempotencyKey) > 128 || strings.TrimSpace(mutation.IdempotencyKey) != mutation.IdempotencyKey {
		return entity.ProviderModelOffer{}, errs.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, catalogQueryTimeout)
	defer cancel()
	current, tx, err := repository.beginScopedTransaction(ctx, principal, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return entity.ProviderModelOffer{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	account, err := repository.providerModelOfferAccount(ctx, tx, current, accountRef, true)
	if err != nil {
		return entity.ProviderModelOffer{}, err
	}
	digest := digestBytes(asJSON(change))
	result, receiptDigest, err := scanProviderModelOffer(tx.QueryRow(ctx, queryModelOfferReceipt, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "account_id": account.id, "actor_id": current.actorID,
		"idempotency_key": mutation.IdempotencyKey,
	}), account)
	if err == nil {
		if receiptDigest != digest {
			return entity.ProviderModelOffer{}, errs.ErrConflict
		}
		return result, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return entity.ProviderModelOffer{}, errs.ErrUnavailable
	}
	result, err = repository.nextProviderModelOffer(ctx, tx, current, account, change)
	if err != nil {
		return entity.ProviderModelOffer{}, err
	}
	if err := tx.QueryRow(ctx, queryModelOfferInsert, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "account_id": account.id, "actor_id": current.actorID,
		"offer_ref": result.Ref, "model_id": result.ModelID, "plan_key": result.Plan, "version": result.Version,
		"archived": result.Archived, "spec": asJSON(result.Spec), "catalog_provider_id": result.CatalogProviderID,
		"catalog_digest": result.CatalogDigest, "request_digest": digest, "idempotency_key": mutation.IdempotencyKey,
	}).Scan(&result.CreatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.ProviderModelOffer{}, errs.ErrConflict
		}
		return entity.ProviderModelOffer{}, mapWriteError(err)
	}
	auditRef, err := newRef("aud")
	if err != nil {
		return entity.ProviderModelOffer{}, errs.ErrUnavailable
	}
	if _, err := tx.Exec(ctx, queryCommandsExecuteInsertAuditEventsRefProjectIdAction, auditRef, current.organizationID, nil, current.actorID,
		"PROVIDER_MODEL_OFFER_REVISION", "PROVIDER_ACCOUNT", account.ref, "i18n:PROVIDER_MODEL_OFFER_REVISION", current.correlationRef); err != nil {
		return entity.ProviderModelOffer{}, errs.ErrUnavailable
	}
	if err := tx.Commit(ctx); err != nil {
		return entity.ProviderModelOffer{}, errs.ErrUnavailable
	}
	return result, nil
}

// nextProviderModelOffer resolves immutable identity and optional import pins, or advances an exact existing revision.
// nextProviderModelOffer разрешает неизменяемую идентичность и источник импорта либо продвигает точную существующую редакцию.
func (repository *Repository) nextProviderModelOffer(ctx context.Context, tx pgx.Tx, current scope, account providerModelOfferAccount, change providerModelOfferChange) (entity.ProviderModelOffer, error) {
	if input := change.Create; input != nil {
		if input.CatalogProviderID != "" {
			config := repository.configuredModelProvider(account.key)
			if config == nil || config.ProviderID != input.CatalogProviderID {
				return entity.ProviderModelOffer{}, errs.ErrInvalid
			}
			found, err := modeldiscovery.HasImportedOffer(input.CatalogProviderID, input.ModelID, input.CatalogDigest)
			if errors.Is(err, modeldiscovery.ErrQuery) {
				return entity.ProviderModelOffer{}, errs.ErrConflict
			}
			if err != nil {
				return entity.ProviderModelOffer{}, errs.ErrUnavailable
			}
			if !found {
				return entity.ProviderModelOffer{}, errs.ErrNotFound
			}
		}
		ref, err := newRef("moffer")
		if err != nil {
			return entity.ProviderModelOffer{}, errs.ErrUnavailable
		}
		return entity.ProviderModelOffer{Ref: ref, AccountRef: account.ref, DefinitionKey: account.key, ModelID: input.ModelID,
			Plan: input.Plan, Version: 1, Spec: change.Spec, CatalogProviderID: input.CatalogProviderID, CatalogDigest: input.CatalogDigest}, nil
	}
	result, _, err := scanProviderModelOffer(tx.QueryRow(ctx, queryModelOfferLatest, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "account_id": account.id, "offer_ref": change.OfferRef,
	}), account)
	if errors.Is(err, pgx.ErrNoRows) {
		return entity.ProviderModelOffer{}, errs.ErrNotFound
	}
	if err != nil {
		return entity.ProviderModelOffer{}, errs.ErrUnavailable
	}
	if int64(result.Version) != *change.Expected {
		return entity.ProviderModelOffer{}, errs.ErrVersionMismatch
	}
	result.Version++
	result.Spec, result.Archived = change.Spec, change.Archived
	return result, nil
}

// providerModelOfferAccount applies self-ownership to personal accounts and exact resource permissions to shared accounts.
// providerModelOfferAccount проверяет владение личным аккаунтом и точные ресурсные права для общего аккаунта.
func (repository *Repository) providerModelOfferAccount(ctx context.Context, tx pgx.Tx, current scope, accountRef string, mutate bool) (providerModelOfferAccount, error) {
	account := providerModelOfferAccount{ref: accountRef}
	personal, err := personalModelAccount(ctx, tx, current, accountRef)
	if err != nil {
		return providerModelOfferAccount{}, err
	}
	account.canEdit = personal
	if !personal {
		target := entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "PROVIDER_ACCOUNT", ResourceRef: accountRef}
		if err := repository.requireAccess(ctx, tx, current, "provider.account.view", target); err != nil {
			return providerModelOfferAccount{}, err
		}
		err = repository.requireAccess(ctx, tx, current, "provider.account.manage", target)
		if err != nil && (mutate || !errors.Is(err, errs.ErrNotFound)) {
			return providerModelOfferAccount{}, err
		}
		account.canEdit = err == nil
	}
	statement := queryModelOfferAccount
	if mutate {
		statement = queryModelOfferLockAccount
	}
	if err := tx.QueryRow(ctx, statement, pgx.StrictNamedArgs{"organization_id": current.organizationID, "account_ref": accountRef}).Scan(&account.id, &account.key); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return providerModelOfferAccount{}, errs.ErrNotFound
		}
		return providerModelOfferAccount{}, errs.ErrUnavailable
	}
	return account, nil
}

// scanProviderModelOffer decodes stored metadata in the exact account context, failing on a malformed owner record.
// scanProviderModelOffer декодирует метаданные в контексте точного аккаунта и закрыто отклоняет повреждённую запись.
func scanProviderModelOffer(row pgx.Row, account providerModelOfferAccount) (entity.ProviderModelOffer, string, error) {
	result := entity.ProviderModelOffer{AccountRef: account.ref, DefinitionKey: account.key}
	var raw []byte
	var digest string
	if err := row.Scan(&result.Ref, &result.ModelID, &result.Plan, &result.Version, &result.Archived, &raw,
		&result.CatalogProviderID, &result.CatalogDigest, &result.CreatedAt, &digest); err != nil {
		return entity.ProviderModelOffer{}, "", err
	}
	if json.Unmarshal(raw, &result.Spec) != nil || !modeloffer.ValidSpec(result.Spec) {
		return entity.ProviderModelOffer{}, "", errs.ErrUnavailable
	}
	return result, digest, nil
}
