package platform

import (
	"context"
	_ "embed"
	"errors"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// queryRuntimeCatalogNativeModelCompatible prevents accepting a continuation that the native restore contract must reject; a new model requires an explicit new session.
// queryRuntimeCatalogNativeModelCompatible не допускает продолжение, которое отвергнет контракт native restore; другая модель требует явной новой сессии.
//
//go:embed sql/runtime_catalog__native_model_compatible.sql
var queryRuntimeCatalogNativeModelCompatible string

// queryRuntimeCatalogBindSession embeds insertion of session/account catalog pins and model
// snapshot tied to the current agent policy within the supplied tenant. Validation, authorization,
// exactly-one-row handling and commit belong to the caller.
// queryRuntimeCatalogBindSession встраивает вставку session/account catalog pins и model snapshot,
// связанных с current agent policy переданного tenant. Validation, authorization, exactly-one-row
// handling и commit принадлежат caller.
//
//go:embed sql/runtime_catalog__bind_session.sql
var queryRuntimeCatalogBindSession string

// queryRuntimeCatalogSessionAccount embeds tenant-bound session account lookup with SHARE locks on
// session/account. It returns a ref without evaluating caller permissions or catalog freshness.
// queryRuntimeCatalogSessionAccount встраивает tenant-bound session account lookup с SHARE locks
// session/account. Возвращает ref без проверки caller permissions либо catalog freshness.
//
//go:embed sql/runtime_catalog__session_account.sql
var queryRuntimeCatalogSessionAccount string

// queryRuntimeCatalogReadSessionBinding embeds exact tenant/session/account catalog binding,
// retaining policy identity/version/digest and model JSON only while the session still uses that
// account. It does not validate the decoded models or authorize execution.
// queryRuntimeCatalogReadSessionBinding встраивает exact tenant/session/account catalog binding,
// сохраняя policy identity/version/digest и model JSON только пока session использует account. Не
// проверяет decoded models и не авторизует execution.
//
//go:embed sql/runtime_catalog__read_session_binding.sql
var queryRuntimeCatalogReadSessionBinding string

// sessionCatalogBinding holds retained catalog/model and account-policy pins for session affinity
// after configuration changes. It is a database snapshot, not current account eligibility or a
// transferable execution grant.
// sessionCatalogBinding хранит retained catalog/model и account-policy pins для session affinity
// после configuration changes. Это DB snapshot, а не current account eligibility или transferable
// execution grant.
type sessionCatalogBinding struct {
	UserSelected                             bool
	CatalogRevision, CatalogDigest, Provider string
	PolicyID, PolicyRef, PolicyDigest        string
	OriginalProfile, OriginalModel           string
	PolicyVersion                            int64
	Models                                   []platformrepo.ProviderModelCatalogRecord
}

// bindSessionModelCatalog pins the initial route chosen by the system before executing a session.
// bindSessionModelCatalog закрепляет начальный маршрут системы перед исполнением сессии.
func bindSessionModelCatalog(ctx context.Context, tx pgx.Tx, organizationID, sessionID, agentRef string) error {
	return bindChosenSessionCatalog(ctx, tx, organizationID, sessionID, agentRef, nil, "")
}

// bindChosenSessionCatalog appends a catalog binding at the locked session's next turn. Automatic
// selection skips opt-in-only routes, even if they share the same provider account.
// bindChosenSessionCatalog добавляет привязку каталога со следующего хода заблокированной сессии.
// Автоматический выбор пропускает ручные варианты даже на той же учётной записи.
func bindChosenSessionCatalog(ctx context.Context, tx pgx.Tx, organizationID, sessionID, agentRef string, requested *entity.ProviderAccountCandidate, actorID string) error {
	var accountRef string
	var personal bool
	if err := tx.QueryRow(ctx, queryRuntimeCatalogSessionAccount, sessionID, organizationID).Scan(&accountRef, &personal); err != nil {
		return errs.ErrConflict
	}
	configuration, overlay, err := readRuntimeCatalogConfiguration(ctx, tx, organizationID, agentRef, "")
	if err != nil {
		return err
	}
	if err := requireCurrentRuntimeOverlayImageFeature(ctx, tx, organizationID, agentRef, overlay); err != nil {
		return err
	}
	candidates := configuration.ProviderPolicy.AccountCandidates
	if requested != nil {
		if personal || !manualRouteAllowed(*requested) || configuration.ProviderPolicy.Mode != "FIXED" {
			return errs.ErrConflict
		}
		accountRef = requested.AccountRef
		candidates = []entity.ProviderAccountCandidate{*requested}
	} else if personal && configuration.ProviderPolicy.Mode == "PERSONAL" {
		candidates = []entity.ProviderAccountCandidate{{AccountRef: accountRef, Weight: 1}}
	}
	var selected entity.ProviderAccountCandidate
	for _, candidate := range candidates {
		if candidate.AccountRef != accountRef || requested == nil && candidate.SelectionMode == manualModelChoice {
			continue
		}
		if requested == nil && configuration.ProviderPolicy.Mode == "FIXED" {
			// Preflight returns an account, which may have several automatic routes.
			// Lock the exact enabled profile before pinning this candidate's model.
			// Предварительный выбор возвращает аккаунт с одним или несколькими маршрутами.
			// Перед закреплением модели блокируем её точный действующий профиль.
			provider, _, profile := configuredModelRoute(configuration, candidate)
			var accountID string
			if err := tx.QueryRow(ctx, queryManualAccount, organizationID, accountRef, provider, profile).Scan(&accountID); errors.Is(err, pgx.ErrNoRows) {
				continue
			} else if err != nil {
				return errs.ErrUnavailable
			}
		}
		if _, _, checkErr := validateRuntimeCatalogCandidates(ctx, tx, scope{organizationID: organizationID}, configuration.Provider, configuration.Model, overlay, []entity.ProviderAccountCandidate{candidate}, false); checkErr != nil {
			if requested == nil && continuationIneligible(checkErr) {
				continue
			}
			return checkErr
		}
		selected = candidate
		break
	}
	if selected.AccountRef == "" {
		return errs.ErrConflict
	}
	provider, modelID, profile := configuredModelRoute(configuration, selected)
	if requested == nil && !hasAlternativeModelRoute(configuration) {
		profile, modelID = "", ""
	}
	catalog, err := readModelCatalogTx(ctx, tx, scope{organizationID: organizationID}, provider, accountRef)
	if err != nil {
		return err
	}
	models := []platformrepo.ProviderModelCatalogRecord{}
	for _, model := range catalog.Models {
		if !model.Available {
			return errs.ErrConflict
		}
		models = append(models, platformrepo.ProviderModelCatalogRecord{
			ID: model.ID, DefaultReasoningEffort: model.DefaultReasoningEffort, ReasoningEfforts: model.ReasoningEfforts,
			IsDefault: model.IsDefault, ReasoningQualificationSHA256: model.ReasoningQualificationSHA256,
		})
	}
	result, err := tx.Exec(ctx, queryRuntimeCatalogBindSession, sessionID, organizationID, agentRef, catalog.Revision, catalog.Digest, asJSON(models), accountRef, profile, modelID, requested != nil, actorID)
	if err != nil {
		return errs.ErrUnavailable
	}
	if result.RowsAffected() != 1 {
		return errs.ErrConflict
	}
	return nil
}

// readSessionModelCatalog reads one exact binding and decodes stored model JSON with the existing
// decodeStrict rules. Missing binding is Conflict, backend/decode errors Unavailable; partial
// binding values may accompany errors and must be discarded by callers.
// readSessionModelCatalog читает один exact binding и декодирует stored model JSON по существующим
// decodeStrict rules. Missing binding даёт Conflict, backend/decode errors — Unavailable; partial
// binding values могут сопровождать errors и должны отбрасываться caller.
func readSessionModelCatalog(ctx context.Context, tx pgx.Tx, organizationID, sessionID, accountRef string) (sessionCatalogBinding, error) {
	var binding sessionCatalogBinding
	var raw []byte
	if err := tx.QueryRow(ctx, queryRuntimeCatalogReadSessionBinding, sessionID, organizationID, accountRef).Scan(
		&binding.CatalogRevision, &binding.CatalogDigest, &raw, &binding.Provider, &binding.PolicyID,
		&binding.PolicyRef, &binding.PolicyVersion, &binding.PolicyDigest, &binding.OriginalProfile, &binding.OriginalModel, &binding.UserSelected); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return binding, errs.ErrConflict
		}
		return binding, errs.ErrUnavailable
	}
	if decodeStrict(raw, &binding.Models) != nil {
		return binding, errs.ErrUnavailable
	}
	return binding, nil
}

// checkedSessionModelCatalog delegates session-affinity resolution with candidate validation
// locking enabled. It retains current configuration and tenant/session/account arguments exactly
// and does not open or commit a transaction.
// checkedSessionModelCatalog делегирует session-affinity resolution с enabled candidate validation
// locking. Сохраняет current configuration и tenant/session/account arguments точно, не открывает
// и не фиксирует transaction.
func checkedSessionModelCatalog(ctx context.Context, tx pgx.Tx, organizationID, sessionID, accountRef string, configuration entity.AgentRuntimeConfiguration, overlay string) (entity.ProviderAccountCandidate, *sessionCatalogBinding, error) {
	return checkedSessionModelCatalogSnapshot(ctx, tx, organizationID, sessionID, accountRef, configuration, overlay, true)
}

// checkedSessionModelCatalogSnapshot loads the session binding, selects a current or retained
// candidate and revalidates that single account through the requested snapshot-lock mode. It
// returns the verified candidate plus retained binding only when needed; the lock flag does not
// bypass eligibility or confer actor authority.
// checkedSessionModelCatalogSnapshot читает session binding, выбирает current либо retained
// candidate и заново проверяет единственный account через requested snapshot-lock mode. Возвращает
// verified candidate и retained binding только при необходимости; lock flag не обходит eligibility
// и не выдаёт actor authority.
func checkedSessionModelCatalogSnapshot(ctx context.Context, tx pgx.Tx, organizationID, sessionID, accountRef string, configuration entity.AgentRuntimeConfiguration, overlay string, lock bool) (entity.ProviderAccountCandidate, *sessionCatalogBinding, error) {
	binding, err := readSessionModelCatalog(ctx, tx, organizationID, sessionID, accountRef)
	if err != nil {
		return entity.ProviderAccountCandidate{}, nil, err
	}
	selected, retained, err := resolveSessionModelCatalogCandidate(accountRef, configuration, binding)
	if err != nil {
		return entity.ProviderAccountCandidate{}, nil, err
	}
	provider, model, profile := configuredModelRoute(configuration, selected)
	if binding.OriginalProfile != "" && (binding.OriginalProfile != profile || binding.OriginalModel != model) {
		return entity.ProviderAccountCandidate{}, nil, errs.ErrConflict
	}
	var compatible bool
	if err := tx.QueryRow(ctx, queryRuntimeCatalogNativeModelCompatible, organizationID, sessionID, model, profile).Scan(&compatible); err != nil {
		return entity.ProviderAccountCandidate{}, nil, errs.ErrUnavailable
	}
	if !compatible || provider != binding.Provider {
		return entity.ProviderAccountCandidate{}, nil, errs.ErrConflict
	}
	verified, _, err := validateRuntimeCatalogCandidatesSnapshot(ctx, tx, scope{organizationID: organizationID}, configuration.Provider, configuration.Model, overlay, []entity.ProviderAccountCandidate{selected}, false, lock)
	if err != nil {
		return entity.ProviderAccountCandidate{}, nil, err
	}
	return verified[0], retained, nil
}

// configuredModelRoute returns the primary configuration unless the selected candidate has an explicit route.
// configuredModelRoute возвращает основную конфигурацию, если у выбранного кандидата отсутствует отдельный маршрут.
func configuredModelRoute(configuration entity.AgentRuntimeConfiguration, candidate entity.ProviderAccountCandidate) (provider, model, profile string) {
	if candidate.RuntimeProfileRef != "" {
		return candidate.ProviderDefinitionKey, candidate.Model, candidate.RuntimeProfileRef
	}
	return configuration.Provider, configuration.Model, configuration.RuntimeProfileRef
}

// hasAlternativeModelRoute distinguishes an ordered list of routes from legacy shared-model policies.
// hasAlternativeModelRoute отличает упорядоченные маршруты от прежних политик с общей моделью.
func hasAlternativeModelRoute(configuration entity.AgentRuntimeConfiguration) bool {
	candidates := configuration.ProviderPolicy.AccountCandidates
	return len(candidates) >= 2 && candidates[1].RuntimeProfileRef != ""
}

// resolveSessionModelCatalogCandidate prefers exactly one configured account match; only when
// absent and provider/model match may it synthesize a weight-one candidate from retained session
// catalog pins. Duplicate/missing selection is Conflict. It does no I/O or live eligibility check,
// and the returned retained pointer is a shallow copy of the binding.
// resolveSessionModelCatalogCandidate предпочитает ровно один configured account match; только при
// его отсутствии и совпадении provider/model может создать weight-one candidate из retained
// session catalog pins. Duplicate/missing selection даёт Conflict. Не делает I/O или live
// eligibility check; returned retained pointer указывает на shallow copy binding.
func resolveSessionModelCatalogCandidate(accountRef string, configuration entity.AgentRuntimeConfiguration, binding sessionCatalogBinding) (entity.ProviderAccountCandidate, *sessionCatalogBinding, error) {
	selected := []entity.ProviderAccountCandidate{}
	var retained *sessionCatalogBinding
	candidates := configuration.ProviderPolicy.AccountCandidates
	// Для прежней привязки без профиля основной аккаунт сохраняет основной маршрут.
	if binding.OriginalProfile == "" && hasAlternativeModelRoute(configuration) && candidates[0].AccountRef == accountRef {
		candidates = candidates[:1]
	}
	for _, candidate := range candidates {
		if candidate.AccountRef != accountRef {
			continue
		}
		provider, model, profile := configuredModelRoute(configuration, candidate)
		if binding.OriginalProfile != "" && (model != binding.OriginalModel || profile != binding.OriginalProfile || provider != binding.Provider) {
			continue
		}
		if binding.UserSelected && !manualRouteAllowed(candidate) || !binding.UserSelected && candidate.SelectionMode == manualModelChoice {
			continue
		}
		selected = append(selected, candidate)
	}
	if len(selected) == 0 && (binding.UserSelected || binding.OriginalProfile != "" && configuration.ProviderPolicy.Mode != "PERSONAL") {
		return entity.ProviderAccountCandidate{}, nil, errs.ErrConflict
	}
	if len(selected) == 0 && binding.Provider == configuration.Provider {
		for _, model := range binding.Models {
			if model.ID == configuration.Model {
				selected = append(selected, entity.ProviderAccountCandidate{AccountRef: accountRef, Weight: 1, ProviderDefinitionKey: binding.Provider, CatalogRevision: binding.CatalogRevision, CatalogDigest: binding.CatalogDigest, DefaultReasoningEffort: model.DefaultReasoningEffort})
				retained = &binding
				break
			}
		}
	}
	if len(selected) != 1 {
		return entity.ProviderAccountCandidate{}, nil, errs.ErrConflict
	}
	return selected[0], retained, nil
}

// validateSessionRuntimeCatalog reads the locked session account and current agent configuration,
// then applies the locking session-affinity validator. Account lookup failures map to Conflict;
// later errors propagate. It validates in the caller transaction without changing the binding or
// committing.
// validateSessionRuntimeCatalog читает locked session account и current agent configuration, затем
// применяет locking session-affinity validator. Account lookup failures дают Conflict, последующие
// errors передаются далее. Проверяет в caller transaction без изменения binding либо commit.
func validateSessionRuntimeCatalog(ctx context.Context, tx pgx.Tx, organizationID, sessionID, agentRef string) error {
	var accountRef string
	var personal bool
	if err := tx.QueryRow(ctx, queryRuntimeCatalogSessionAccount, sessionID, organizationID).Scan(&accountRef, &personal); err != nil {
		return errs.ErrConflict
	}
	configuration, overlay, err := readRuntimeCatalogConfiguration(ctx, tx, organizationID, agentRef, "")
	if err != nil {
		return err
	}
	if err := requireCurrentRuntimeOverlayImageFeature(ctx, tx, organizationID, agentRef, overlay); err != nil {
		return err
	}
	if personal != (configuration.ProviderPolicy.Mode == "PERSONAL") {
		return errs.ErrConflict
	}
	_, _, err = checkedSessionModelCatalog(ctx, tx, organizationID, sessionID, accountRef, configuration, overlay)
	return err
}
