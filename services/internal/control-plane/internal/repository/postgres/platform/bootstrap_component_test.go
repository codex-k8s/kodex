package platform

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/libs/go/objectstorage"
	"github.com/codex-k8s/kodex/libs/go/objectstorage/objectstoragetest"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	domainerrs "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	roleimagerepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/roleimage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/modelcatalog"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/systemassistant"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// unavailableReadinessObjectStore embeds the configured object store while replacing only
// readiness Check with an unavailable response and a call counter. Other Store operations remain
// delegated; the fixture does not simulate object contents or successful readiness.
// unavailableReadinessObjectStore встраивает настроенное объектное хранилище, заменяя только
// readiness Check ответом о недоступности и счётчиком вызовов. Остальные операции Store
// делегируются; оснастка не имитирует содержимое объектов или успешную готовность.
type unavailableReadinessObjectStore struct {
	objectstorage.Store
	checkCalls int
}

// Check increments the fixture call counter and always returns objectstorage.ErrUnavailable
// without using the supplied context or calling the embedded store. The counter is unsynchronized
// and belongs to the sequential readiness assertions.
// Check увеличивает счётчик оснастки и всегда возвращает objectstorage.ErrUnavailable без
// использования переданного контекста и вызова встроенного хранилища. Счётчик не синхронизирован и
// предназначен для последовательных readiness assertions.
func (store *unavailableReadinessObjectStore) Check(context.Context) error {
	store.checkCalls++
	return objectstorage.ErrUnavailable
}

var (
	// bootstrapComponentReadbackQuery embeds a read-only aggregate of bootstrap rows: organizations,
	// pending owner contracts, ready system assistant, published core prompts, starting runtime,
	// capabilities, optional integrations, enabled provider definition, authorized default account,
	// first credential revisions and completed installation. Its counts are installation-wide fixture
	// observations, not caller authorization checks.
	// bootstrapComponentReadbackQuery содержит встроенный запрос сводных счётчиков bootstrap:
	// организаций, ожидающих owner contracts, готового системного ассистента, опубликованных core
	// prompts, запускаемого runtime, capabilities, optional integrations, включённого provider
	// definition, авторизованного default account, первых credential revisions и завершённой
	// установки. Это наблюдения по всей тестовой установке, а не проверка полномочий вызывающего.
	//go:embed testdata/sql/bootstrap_component_readback.sql
	bootstrapComponentReadbackQuery string
	// bootstrapComponentDisableSystemAssistantQuery embeds a direct fixture UPDATE that disables every
	// system-assistant agent, sets DISABLED and refreshes updated_at. The component test expects
	// database protection to reject this bypass; the variable itself performs no mutation.
	// bootstrapComponentDisableSystemAssistantQuery содержит прямой тестовый UPDATE: выключает всех
	// агентов system-assistant, задаёт DISABLED и обновляет updated_at. Компонентный тест ожидает
	// запрета такого обхода защитой БД; само объявление ничего не изменяет.
	//go:embed testdata/sql/bootstrap_component_disable_system_assistant.sql
	bootstrapComponentDisableSystemAssistantQuery string
	// bootstrapComponentDeleteSystemAssistantQuery embeds a direct DELETE selected by the
	// system-assistant key for the protected-row rejection test. It has no tenant parameter or service
	// authorization and is used only against the disposable component database.
	// bootstrapComponentDeleteSystemAssistantQuery содержит прямой DELETE по ключу system-assistant
	// для проверки запрета удаления защищённой строки. Tenant parameter и сервисная авторизация
	// отсутствуют; запрос предназначен только для одноразовой компонентной БД.
	//go:embed testdata/sql/bootstrap_component_delete_system_assistant.sql
	bootstrapComponentDeleteSystemAssistantQuery string
	// bootstrapComponentReplaceCorePromptQuery embeds an attempted replacement of every core
	// instruction content with a fixed fixture string. It deliberately bypasses publication commands
	// so the component test can assert database immutability protection.
	// bootstrapComponentReplaceCorePromptQuery содержит попытку заменить содержимое всех core
	// instructions фиксированной тестовой строкой. Намеренно обходит команды публикации, чтобы
	// компонентный тест проверял защиту неизменяемости в БД.
	//go:embed testdata/sql/bootstrap_component_replace_core_prompt.sql
	bootstrapComponentReplaceCorePromptQuery string
	// bootstrapComponentReplaceSessionProviderAccountQuery embeds a CTE that inserts a disabled
	// pending-authorization account for system-issued subjects and attempts to assign it to
	// SYSTEM_ASSISTANT sessions. The protected-affinity test expects rejection; it does not establish
	// a usable provider connection or authority.
	// bootstrapComponentReplaceSessionProviderAccountQuery содержит CTE, который создаёт выключенный
	// account в ожидании авторизации для системных subjects и пытается назначить его SYSTEM_ASSISTANT
	// sessions. Тест защищённой привязки ожидает запрета; запрос не создаёт пригодного provider
	// connection или полномочий.
	//go:embed testdata/sql/bootstrap_component_replace_session_provider_account.sql
	bootstrapComponentReplaceSessionProviderAccountQuery string
	// bootstrapComponentConnectIntegrationQuery embeds a fixture UPDATE by connection ref that sets
	// connected/configured states and a successful test summary, timestamps the test, increments
	// version and returns that version. It simulates persisted readiness without testing credentials
	// or contacting an integration.
	// bootstrapComponentConnectIntegrationQuery содержит тестовый UPDATE по connection ref: задаёт
	// connected/configured и успешное резюме проверки, сохраняет время теста, увеличивает и возвращает
	// version. Имитирует сохранённую готовность без проверки credentials или обращения к интеграции.
	//go:embed testdata/sql/bootstrap_component_connect_integration.sql
	bootstrapComponentConnectIntegrationQuery string
	// bootstrapComponentMakeInteractionDeliveryDueQuery embeds a fixture UPDATE that makes only the
	// referenced FAILED delivery immediately available using the database clock. It neither changes
	// the delivery state nor performs delivery, claim or retry processing.
	// bootstrapComponentMakeInteractionDeliveryDueQuery содержит тестовый UPDATE, делающий указанную
	// FAILED delivery доступной сейчас по часам БД. Не меняет состояние доставки и не выполняет
	// отправку, claim или обработку retry.
	//go:embed testdata/sql/bootstrap_component_make_interaction_delivery_due.sql
	bootstrapComponentMakeInteractionDeliveryDueQuery string
	// bootstrapComponentMakeScheduleDueQuery embeds a fixture UPDATE that subtracts seven days from
	// the referenced schedule next_run_at and refreshes updated_at. It preserves version and lifecycle
	// fields and only arranges the due-work precondition.
	// bootstrapComponentMakeScheduleDueQuery содержит тестовый UPDATE, вычитающий семь дней из
	// next_run_at указанного расписания и обновляющий updated_at. Сохраняет version и lifecycle
	// fields, подготавливая только условие наступившего срока.
	//go:embed testdata/sql/bootstrap_component_make_schedule_due.sql
	bootstrapComponentMakeScheduleDueQuery string
	// bootstrapComponentScheduleOccurrenceReadbackQuery embeds a read by occurrence ref joined to its
	// run, returning occurrence state, a combined null check for all four claim fields and run source.
	// It observes persisted claim cleanup without renewing, completing or authorizing the occurrence.
	// bootstrapComponentScheduleOccurrenceReadbackQuery содержит чтение occurrence по ref с
	// присоединённым run: возвращает состояние, общую проверку NULL для четырёх полей claim и источник
	// run. Наблюдает сохранённую очистку claim без продления, завершения или авторизации occurrence.
	//go:embed testdata/sql/bootstrap_component_schedule_occurrence_readback.sql
	bootstrapComponentScheduleOccurrenceReadbackQuery string
	// bootstrapComponentChangeScheduleAfterClaimQuery embeds a fixture UPDATE by schedule ref that
	// replaces input with a fixed task, increments version and refreshes updated_at. It creates a
	// post-claim configuration mismatch without changing the already captured occurrence snapshot.
	// bootstrapComponentChangeScheduleAfterClaimQuery содержит тестовый UPDATE по schedule ref:
	// заменяет input фиксированной задачей, увеличивает version и обновляет updated_at. Создаёт
	// несовпадение конфигурации после claim, не изменяя уже зафиксированный snapshot occurrence.
	//go:embed testdata/sql/bootstrap_component_change_schedule_after_claim.sql
	bootstrapComponentChangeScheduleAfterClaimQuery string
	// bootstrapComponentExpireScheduleClaimQuery embeds a fixture UPDATE that moves the referenced
	// occurrence lease expiry one second before the database clock. It leaves claim identity and state
	// intact so the real expiry path must perform cleanup.
	// bootstrapComponentExpireScheduleClaimQuery содержит тестовый UPDATE, сдвигающий истечение lease
	// указанного occurrence на секунду в прошлое по часам БД. Сохраняет identity claim и состояние,
	// оставляя очистку настоящему пути обработки истечения.
	//go:embed testdata/sql/bootstrap_component_expire_schedule_claim.sql
	bootstrapComponentExpireScheduleClaimQuery string
	// bootstrapComponentScheduleTargetStateReadbackQuery embeds a join constrained by both schedule
	// and occurrence refs, returning schedule enabled, occurrence state and whether all claim fields
	// are null. The read proves only persisted target/claim state and does not execute a lifecycle
	// transition.
	// bootstrapComponentScheduleTargetStateReadbackQuery содержит join с ограничением одновременно по
	// schedule и occurrence refs: возвращает enabled расписания, состояние occurrence и отсутствие
	// всех полей claim. Чтение подтверждает только сохранённое состояние цели и claim, не выполняя
	// переход жизненного цикла.
	//go:embed testdata/sql/bootstrap_component_schedule_target_state_readback.sql
	bootstrapComponentScheduleTargetStateReadbackQuery string
	// bootstrapComponentScheduleArchiveReadbackQuery embeds a read for the exact schedule/occurrence
	// pair, observing archived lifecycle, enabled/next-run and claim cleanup plus archive audit count
	// and matching SCHEDULE_CHANGED outbox count. Event matching includes aggregate ref/version and
	// archived state/summary; the query does not publish or acknowledge events.
	// bootstrapComponentScheduleArchiveReadbackQuery содержит чтение точной пары schedule/occurrence:
	// наблюдает архивный lifecycle, enabled/next-run, очистку claim, число archive audit и подходящих
	// SCHEDULE_CHANGED outbox records. Сопоставление события включает aggregate ref/version и архивные
	// state/summary; запрос не публикует и не подтверждает события.
	//go:embed testdata/sql/bootstrap_component_schedule_archive_readback.sql
	bootstrapComponentScheduleArchiveReadbackQuery string
	// bootstrapComponentCorePromptUpgradeReadbackQuery embeds the system-assistant
	// runtime/current-core-instruction join, returning prompt/runtime revisions, state,
	// content/version and counts of published core prompts and organization upgrade audits. This is a
	// database readback of upgrade effects, not runtime execution evidence.
	// bootstrapComponentCorePromptUpgradeReadbackQuery содержит join runtime системного ассистента с
	// текущей core instruction: возвращает prompt/runtime revisions, состояние, содержимое/version и
	// счётчики опубликованных core prompts и upgrade audits организации. Это чтение эффектов
	// обновления в БД, а не доказательство исполнения runtime.
	//go:embed testdata/sql/bootstrap_component_core_prompt_upgrade_readback.sql
	bootstrapComponentCorePromptUpgradeReadbackQuery string
	// bootstrapComponentWarmHeartbeatCountsQuery embeds two installation-wide counts: warm-runtime
	// report audits and control-plane platform outbox rows. Callers compare snapshots around heartbeat
	// operations; the query does not attribute rows to a particular runtime or consume events.
	// bootstrapComponentWarmHeartbeatCountsQuery содержит два счётчика всей установки: audits отчётов
	// warm runtime и строки platform outbox control-plane. Вызывающий сравнивает снимки вокруг
	// heartbeat; запрос не относит строки к отдельному runtime и не потребляет события.
	//go:embed testdata/sql/bootstrap_component_warm_heartbeat_counts.sql
	bootstrapComponentWarmHeartbeatCountsQuery string
	// bootstrapComponentProviderCredentialReadbackQuery embeds a join from the default provider
	// account to its current credential revision, reading revision number, secret identity/resource
	// version, content digest, account version and total account credential revisions. It reads
	// descriptor metadata only, never credential payload bytes.
	// bootstrapComponentProviderCredentialReadbackQuery содержит join default provider account с
	// текущей credential revision: читает номер ревизии, identity/resource version секрета, digest
	// содержимого, version account и число его credential revisions. Читает только метаданные
	// descriptor, без байтов credential payload.
	//go:embed testdata/sql/bootstrap_component_provider_credential_readback.sql
	bootstrapComponentProviderCredentialReadbackQuery string
	// bootstrapComponentInstructionDraftReadbackQuery embeds an aggregate for the agent resolved by
	// ref over DRAFT, VALID and INVALID instruction rows. It returns count plus minimum state/content
	// for test assertions; published versions are excluded and no validation or publication occurs.
	// bootstrapComponentInstructionDraftReadbackQuery содержит агрегат по DRAFT, VALID и INVALID
	// instructions агента, найденного по ref. Возвращает число строк и минимальные state/content для
	// тестовых assertions; опубликованные версии исключены, валидация и публикация не выполняются.
	//go:embed testdata/sql/bootstrap_component_instruction_draft_readback.sql
	bootstrapComponentInstructionDraftReadbackQuery string
	// bootstrapComponentEffectReceiptCountQuery embeds a count of integration effect receipts selected
	// by exact effect key. The fixture uses this observation for idempotency assertions; the query
	// creates no receipt and does not prove external effect delivery.
	// bootstrapComponentEffectReceiptCountQuery содержит подсчёт integration effect receipts по
	// точному effect key. Оснастка использует наблюдение для проверки идемпотентности; запрос не
	// создаёт receipt и не доказывает доставку внешнего эффекта.
	//go:embed testdata/sql/bootstrap_component_effect_receipt_count.sql
	bootstrapComponentEffectReceiptCountQuery string
	// bootstrapComponentSequenceReadbackQuery embeds a read of platform_sequence and
	// revision from the separate singleton proof counter. It snapshots durable counters for
	// before/after assertions without advancing either sequence or deriving caller authority.
	// bootstrapComponentSequenceReadbackQuery содержит чтение platform_sequence и
	// revision отдельного singleton proof counter. Получает устойчивые счётчики для
	// сравнения до/после, не увеличивая их и не выводя полномочия вызывающего.
	//go:embed testdata/sql/bootstrap_component_sequence_readback.sql
	bootstrapComponentSequenceReadbackQuery string
	// bootstrapComponentToolCallOutboxReadbackQuery embeds a run-event-ref lookup joined to outbox by
	// event_id and extracts the nested tool-call tool value from UTF-8 JSON payload. It reads stored
	// event materialization only and does not execute the tool or deliver the outbox record.
	// bootstrapComponentToolCallOutboxReadbackQuery содержит поиск run event по ref с join outbox по
	// event_id и извлечением вложенного tool-call tool из UTF-8 JSON payload. Читает только
	// сохранённую материализацию события, не исполняет tool и не доставляет outbox record.
	//go:embed testdata/sql/bootstrap_component_tool_call_outbox_readback.sql
	bootstrapComponentToolCallOutboxReadbackQuery string
	// bootstrapComponentInsertSecondaryProviderQuery embeds multi-statement fixture setup for an
	// authorized secondary account and first credential descriptor owned by the system subject. Its
	// final UPDATE links every matching account/credential pair, without limiting that UPDATE to the
	// inserted account; callers rely on isolated fixture state. No real provider or secret payload is
	// created.
	// bootstrapComponentInsertSecondaryProviderQuery содержит несколько операторов подготовки
	// авторизованного secondary account и первого credential descriptor от системного subject.
	// Последний UPDATE связывает все подходящие пары account/credential без ограничения только
	// добавленным account; вызывающий полагается на изоляцию оснастки. Реальный provider или secret
	// payload не создаётся.
	//go:embed testdata/sql/bootstrap_component_insert_secondary_provider.sql
	bootstrapComponentInsertSecondaryProviderQuery string
	// bootstrapComponentInsertWarmFailoverProviderQuery embeds multi-statement setup for an authorized
	// warm-failover account and synthetic first credential descriptor. Both descriptor selection and
	// final current-revision UPDATE are restricted to the fixture account ref; it prepares database
	// metadata without provisioning credentials or contacting the provider.
	// bootstrapComponentInsertWarmFailoverProviderQuery содержит несколько операторов подготовки
	// авторизованного warm-failover account и синтетического первого credential descriptor. Выбор
	// account для descriptor и последний UPDATE текущей ревизии ограничены ref тестового account;
	// подготавливаются метаданные БД без выдачи credentials и обращения к provider.
	//go:embed testdata/sql/bootstrap_component_insert_warm_failover_provider.sql
	bootstrapComponentInsertWarmFailoverProviderQuery string
	// bootstrapComponentIntegrationInvocationEffectKeyQuery embeds a read of the effect key for an
	// integration invocation selected by exact ref. It resolves persisted idempotency identity for
	// assertions without claiming the invocation or applying an effect.
	// bootstrapComponentIntegrationInvocationEffectKeyQuery содержит чтение effect key integration
	// invocation по точному ref. Разрешает сохранённую identity идемпотентности для assertions без
	// claim invocation или применения эффекта.
	//go:embed testdata/sql/bootstrap_component_integration_invocation_effect_key.sql
	bootstrapComponentIntegrationInvocationEffectKeyQuery string
	// bootstrapComponentRuntimeProviderReadbackQuery embeds a read by runtime-revision ref returning
	// provider account and credential-revision UUIDs as text. It observes the immutable revision
	// provider binding without resolving an active account, retrieving secret bytes or granting
	// runtime authority.
	// bootstrapComponentRuntimeProviderReadbackQuery содержит чтение runtime revision по ref с
	// возвратом UUID provider account и credential revision как текста. Наблюдает привязку provider в
	// immutable revision без разрешения активного account, чтения секрета или выдачи runtime
	// authority.
	//go:embed testdata/sql/bootstrap_component_runtime_provider_readback.sql
	bootstrapComponentRuntimeProviderReadbackQuery string
	// bootstrapComponentProviderAccountReadbackQuery embeds a provider-account lookup by UUID,
	// returning state, current credential-revision UUID as text and account version. It observes
	// stored lifecycle/OCC metadata without authorizing, enabling or rotating the account.
	// bootstrapComponentProviderAccountReadbackQuery содержит поиск provider account по UUID с
	// возвратом state, UUID текущей credential revision как текста и version account. Наблюдает
	// сохранённые lifecycle/OCC metadata без авторизации, включения или ротации account.
	//go:embed testdata/sql/bootstrap_component_provider_account_readback.sql
	bootstrapComponentProviderAccountReadbackQuery string
	// bootstrapComponentRotateProviderCredentialQuery embeds a fixture CTE that locks the selected
	// account, inserts the next credential descriptor using supplied identity/version/digest and
	// atomically advances the matching current pointer, authorized state and account version. It
	// returns the inserted UUID and preserves the previous descriptor; it does not rotate an external
	// secret or invoke production credential commands.
	// bootstrapComponentRotateProviderCredentialQuery содержит тестовый CTE: блокирует выбранный
	// account, добавляет следующий credential descriptor с переданными identity/version/digest и
	// атомарно обновляет совпавший current pointer, authorized state и version account. Возвращает
	// UUID новой записи и сохраняет предыдущий descriptor; не ротирует внешний секрет и не вызывает
	// production credential commands.
	//go:embed testdata/sql/bootstrap_component_rotate_provider_credential.sql
	bootstrapComponentRotateProviderCredentialQuery string
	// bootstrapComponentRuntimeEnvironmentReconcileReadbackQuery embeds the system-assistant
	// runtime/binding/environment/current-version join, reading version and digests, parent presence,
	// version count, runtime state/desired revision and cleared warm-instance/heartbeat flags. It
	// observes persisted reconciliation results without launching or proving readiness of a runtime.
	// bootstrapComponentRuntimeEnvironmentReconcileReadbackQuery содержит join runtime системного
	// ассистента, binding, environment и текущей version: читает номер/digests, наличие parent, число
	// версий, runtime state/desired revision и признаки очистки warm instance/heartbeat. Наблюдает
	// сохранённый результат reconciliation без запуска runtime или доказательства его готовности.
	//go:embed testdata/sql/bootstrap_component_runtime_environment_reconcile_readback.sql
	bootstrapComponentRuntimeEnvironmentReconcileReadbackQuery string
	// bootstrapComponentProviderRestartReadbackQuery embeds the fixture read of an account UUID joined
	// to its credential revisions, returning state, current credential UUID, account version and
	// revision count grouped by the account fields. The inner join preserves the original no-row
	// behavior when no revision exists; the query neither locks nor repairs the account and reads no
	// credential payload.
	// bootstrapComponentProviderRestartReadbackQuery содержит встроенное тестовое чтение account по
	// UUID с join его credential revisions: возвращает state, UUID текущего credential, version
	// account и число ревизий с группировкой по полям account. Inner join сохраняет прежнее отсутствие
	// строки без ревизий; запрос не блокирует и не исправляет account и не читает credential payload.
	//go:embed testdata/sql/bootstrap_component_provider_restart_readback.sql
	bootstrapComponentProviderRestartReadbackQuery string
)

// finalizedAttachmentSetRef creates and finalizes a fixture attachment-set draft through
// specialized commands with exact project/purpose/artifact refs and returned expected version. It
// requires FINALIZED and returns the server ref; the caller supplies its disposable service and
// principal, so this helper creates no grant by itself.
// finalizedAttachmentSetRef создаёт и финализирует fixture attachment-set draft
// специализированными командами с точными project, purpose, artifact refs и полученной expected
// version. Требует FINALIZED и возвращает server ref; disposable service и principal задаёт
// caller, helper сам не выдаёт grant.
func finalizedAttachmentSetRef(t *testing.T, ctx context.Context, service *platformservice.Service,
	principal value.Principal, projectRef, purpose, key string, artifactRefs ...string,
) string {
	t.Helper()
	draft, err := service.Execute(ctx, command.Command{Kind: command.CreateAttachmentSetDraft, Principal: principal,
		Mutation: value.Mutation{IdempotencyKey: key + "-draft"}, Payload: command.AttachmentSetDraftInput{
			ProjectRef: projectRef, Purpose: purpose, ArtifactRefs: artifactRefs,
		}})
	if err != nil || draft.AttachmentSet == nil {
		t.Fatalf("create attachment set draft: set=%#v err=%v", draft.AttachmentSet, err)
	}
	version := draft.AttachmentSet.Version
	finalized, err := service.Execute(ctx, command.Command{Kind: command.FinalizeAttachmentSet, Principal: principal,
		Mutation: value.Mutation{IdempotencyKey: key + "-finalize", ExpectedVersion: &version},
		Payload:  command.AttachmentSetDraftInput{AttachmentSetRef: draft.AttachmentSet.Ref},
	})
	if err != nil || finalized.AttachmentSet == nil || finalized.AttachmentSet.State != "FINALIZED" {
		t.Fatalf("finalize attachment set: set=%#v err=%v", finalized.AttachmentSet, err)
	}
	return finalized.AttachmentSet.Ref
}

// TestBootstrapComponent runs the existing sequential owner regression matrix only when the
// component DSN is configured, with a nine-minute context, synthetic object/provider/image
// fixtures and two idempotent bootstraps. It checks readiness independence and
// protected-state/cursor invariants before delegating
// catalog/authority/runtime/secret/graph/configuration scenarios to their existing helpers.
// Scenario order and the final account-disable case are preserved; missing DSN skips, and no live
// provider, broker, Kubernetes or browser acceptance is established.
// TestBootstrapComponent выполняет прежнюю последовательную owner regression matrix только при
// component DSN, с контекстом на девять минут, синтетическими object, provider и image fixtures и двумя
// idempotent bootstrap. Проверяет readiness independence, protected-state и cursor invariants,
// затем вызывает прежние catalog, authority, runtime, secret, graph и configuration helpers.
// Порядок и последний account-disable случай сохраняются; без DSN skip, живые provider, broker,
// Kubernetes и browser не принимаются.
func TestBootstrapComponent(t *testing.T) {
	dsn := os.Getenv("KODEX_CONTROL_PLANE_TEST_DSN")
	if dsn == "" {
		t.Skip("KODEX_CONTROL_PLANE_TEST_DSN is not configured")
	}
	// Bound the cumulative sequential matrix, leaving time for cleanup within the 15-minute suite.
	// Ограничиваем суммарное время последовательных проверок с запасом на очистку внутри 15 минут набора.
	ctx, cancel := context.WithTimeout(t.Context(), 9*time.Minute)
	defer cancel()
	configuration, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("parse disposable PostgreSQL configuration")
	}
	configuration.ConnConfig.Tracer = componentQueryRejectionTracer{t: t}
	pool, err := pgxpool.NewWithConfig(ctx, configuration)
	if err != nil {
		t.Fatalf("open disposable PostgreSQL: %v", err)
	}
	defer pool.Close()
	repository, err := New(pool, "opencode-synthetic", "gpt-5", objectstoragetest.New())
	if err != nil {
		t.Fatalf("construct repository: %v", err)
	}
	// Existing background-source cases qualify the historical6.4 connection contract; the current6.5 discovery/service setup requires its own explicit qualification.
	// Существующие background-source cases квалифицируют historical6.4 connection contract; текущий6.5 discovery/service setup требует собственной явной квалификации.
	pinHistoricalGitHubComponent(t, repository)
	configureComponentArtifactScanner(t, repository)
	configureComponentProviderAndRoleImages(t, repository)
	profile := *repository.defaultModelProvider()
	for _, model := range []string{"non-reasoning", "secondary-only", bootstrapCatalogPagingModel} {
		profile.Models = append(profile.Models, runtimecontract.ModelProviderModel{ID: model, ContextWindowTokens: 32768, MaximumOutputTokens: 1024})
	}
	if err := repository.ConfigureModelProvider(profile, "gpt-5"); err != nil {
		t.Fatal("configure explicit component models", err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		if err := repository.Bootstrap(ctx); err != nil {
			t.Fatalf("bootstrap attempt %d: %v", attempt+1, err)
		}
	}
	t.Run("readiness ignores unavailable object storage", func(t *testing.T) {
		original := repository.objects
		unavailable := &unavailableReadinessObjectStore{Store: original}
		repository.objects = unavailable
		defer func() { repository.objects = original }()
		if err := repository.Ready(ctx); err != nil {
			t.Fatalf("readiness depends on object storage: %v", err)
		}
		if unavailable.checkCalls != 0 {
			t.Fatal("readiness checked object storage")
		}
	})
	assertBootstrapReadback(t, ctx, pool)
	t.Run("catalog owner probe", func(t *testing.T) { testCatalogOwnerProbe(t, ctx, repository) })

	for name, query := range map[string]string{
		"disable system assistant":         bootstrapComponentDisableSystemAssistantQuery,
		"delete system assistant":          bootstrapComponentDeleteSystemAssistantQuery,
		"replace core prompt":              bootstrapComponentReplaceCorePromptQuery,
		"replace session provider account": bootstrapComponentReplaceSessionProviderAccountQuery,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := pool.Exec(ctx, query); err == nil {
				t.Fatal("protected system state was changed")
			}
		})
	}
	assertBootstrapReadback(t, ctx, pool)
	t.Run("public access query scopes", func(t *testing.T) { testPublicAccessQueryScopes(t, ctx, repository) })
	t.Run("model catalog is version bound", func(t *testing.T) { testModelCatalogVersion(t, ctx, repository) })
	t.Run("artifact antivirus binds exact bytes and fails closed", func(t *testing.T) { testArtifactAntivirus(t, ctx, repository) })
	t.Run("catalog cards preserve eligible activity and counts", func(t *testing.T) { testCatalogCardProjections(t, ctx, repository) })
	t.Run("provider usage dimensions and authority", func(t *testing.T) { testProviderUsageProjection(t, ctx, repository) })
	t.Run("provider concurrency settings are versioned and isolated", func(t *testing.T) { testProviderAccountConcurrency(t, ctx, repository) })
	t.Run("assistant parallel admission preserves session and capacity isolation", func(t *testing.T) {
		testAssistantParallelAdmission(t, ctx, repository)
	})
	t.Run("authorized API verification requires a fresh exact observation", func(t *testing.T) {
		testProviderVerificationFreshObservation(t, ctx, repository)
	})
	t.Run("provider queued cancellation preserves snapshot and exact receipt", func(t *testing.T) {
		testProviderQueuedWorkSnapshot(t, ctx, repository)
	})
	t.Run("retry requires fresh target launch before receipt and version", func(t *testing.T) {
		testRetryTargetAuthority(t, ctx, repository)
	})
	t.Run("provider authorization reservation survives replay reauth and delete", func(t *testing.T) {
		testProviderAuthorizationReservation(t, ctx, repository)
	})
	t.Run("config overlay published history and rollback", func(t *testing.T) { testConfigOverlayHistory(t, ctx, repository) })
	t.Run("effective capabilities use current exact authority", func(t *testing.T) { testEffectiveCapabilities(t, ctx, repository) })
	t.Run("effective capability readiness survives public redaction", func(t *testing.T) { testEffectiveCapabilityReadinessRedaction(t, ctx, repository) })
	t.Run("file binding target authority and tombstone cleanup", func(t *testing.T) { testFileBindingTargets(t, ctx, repository) })
	t.Run("prompt context preview before launch", func(t *testing.T) { testPromptContextPreview(t, ctx, repository) })
	t.Run("STT catalog requires organization management before configuration", func(t *testing.T) { testSTTCatalogAuthority(t, ctx, repository) })
	t.Run("authority proof revision keeps platform cursor stable", func(t *testing.T) {
		var platformBefore, proofBefore int64
		if err := pool.QueryRow(ctx, bootstrapComponentSequenceReadbackQuery).Scan(&platformBefore, &proofBefore); err != nil {
			t.Fatalf("read sequences before authority proof: %v", err)
		}
		revision, err := repository.NextAuthorityProofRevision(ctx)
		if err != nil {
			t.Fatalf("issue authority proof revision: %v", err)
		}
		var platformAfter, proofAfter int64
		if err := pool.QueryRow(ctx, bootstrapComponentSequenceReadbackQuery).Scan(&platformAfter, &proofAfter); err != nil {
			t.Fatalf("read sequences after authority proof: %v", err)
		}
		if platformAfter != platformBefore || proofAfter != proofBefore+1 || revision != uint64(proofAfter) {
			t.Fatalf("authority proof changed platform cursor: platform=%d->%d proof=%d->%d revision=%d", platformBefore, platformAfter, proofBefore, proofAfter, revision)
		}
	})
	t.Run("memory records owner lifecycle", func(t *testing.T) {
		testMemoryRecords(t, ctx, repository)
	})
	t.Run("email receipt reconciliation is fresh exact and non retrying", func(t *testing.T) {
		testEmailReceiptReconciliation(t, ctx, repository, pool)
	})
	t.Run("email worker watermark rejects rollback", func(t *testing.T) {
		testEmailWorkerWatermark(t, ctx, repository)
	})
	t.Run("email configuration is immutable and revokes old readers", func(t *testing.T) {
		testEmailConfiguration(t, ctx, repository)
	})
	t.Run("email credentials are immutable owner bound and replayable", func(t *testing.T) {
		testEmailCredentials(t, ctx, repository)
	})
	t.Run("skill bundle draft owner lifecycle", func(t *testing.T) {
		testSkillBundleDraft(t, ctx, repository)
	})
	t.Run("provider credential identity rebind creates an immutable next revision", func(t *testing.T) {
		testProviderCredentialIdentityRebind(t, ctx, repository, pool)
		t.Run("historical bootstrap preserves forward current", func(t *testing.T) {
			testProviderBootstrapHistory(t, ctx, repository, pool)
		})
		seedObservedCatalogFixture(t, ctx, repository)
	})
	t.Run("provider credential refresh is fenced idempotent and capacity bounded", func(t *testing.T) {
		testProviderCredentialRefreshAndCapacity(t, ctx, repository, pool)
	})
	t.Run("provider account actions follow exact application access", func(t *testing.T) {
		testProviderAccountApplicationAccess(t, ctx, repository)
	})
	t.Run("OIDC candidate receives project membership without internal identifiers", func(t *testing.T) {
		testProjectMembershipCandidate(t, ctx, repository)
	})
	t.Run("instruction draft save replaces the mutable draft", func(t *testing.T) {
		testInstructionDraftSave(t, ctx, repository)
	})
	t.Run("prompt prepublication applies selected exact bindings", func(t *testing.T) { testPromptImpactLifecycle(t, ctx, repository) })
	t.Run("system assistant proposes and applies typed plan", func(t *testing.T) {
		prepareObservedWarmFixture(t, ctx, repository)
		testSystemAssistantTypedPlan(t, ctx, repository)
	})
	t.Run("assistant history search archive and actor cursor", func(t *testing.T) { testAssistantHistoryArchive(t, ctx, repository) })
	t.Run("assistant conversation moves to an existing project with exact owner and version", func(t *testing.T) { testAssistantConversationProjectMove(t, ctx, repository) })
	t.Run("assistant context uses fresh exact read authority", func(t *testing.T) { testAssistantContextAuthority(t, ctx, repository) })
	t.Run("direct run continuation cancel and retry", func(t *testing.T) {
		testDirectRunLifecycle(t, ctx, repository)
	})
	t.Run("project trash cancels run graph", func(t *testing.T) {
		prepareObservedWarmFixture(t, ctx, repository)
		testProjectTrashCancelsRuns(t, ctx, repository, pool)
	})
	t.Run("session archive snapshot restore and GC", func(t *testing.T) {
		testSessionArchiveLifecycle(t, ctx, repository, pool)
	})
	t.Run("provider neutral nested delegation", func(t *testing.T) {
		testNestedDelegation(t, ctx, repository)
	})
	t.Run("human gate resolves once and completes root", func(t *testing.T) {
		testHumanGateLifecycle(t, ctx, repository, pool, nil)
	})
	t.Run("idempotency occ and concurrent run creation", func(t *testing.T) {
		testIdempotencyOCCAndConcurrentRuns(t, ctx, repository)
	})
	t.Run("run cancellation follows runtime node lock order", func(t *testing.T) {
		testRunCancellationLockOrder(t, ctx, repository, pool)
	})
	t.Run("schedule readback hydrates current revision and continuation session", func(t *testing.T) {
		testScheduleContractReadback(t, ctx, repository)
	})
	t.Run("durable schedule materializes immutable occurrence", func(t *testing.T) {
		testScheduleLifecycle(t, ctx, repository)
	})
	t.Run("schedule race retry prompt snapshot and expiry", func(t *testing.T) {
		testAutomationScheduler(t, ctx, repository)
	})
	t.Run("integration configuration and grants", func(t *testing.T) {
		testIntegrationConfigurationAndGrants(t, ctx, repository, pool)
	})
	t.Run("integration read and Human Gate decisions preserve effect cardinality", func(t *testing.T) {
		testIntegrationEffectLifecycle(t, ctx, repository, pool)
	})
	t.Run("interaction health checks are isolated from generic worker", func(t *testing.T) {
		testInteractionHealthRouting(t, ctx, repository, pool)
	})
	t.Run("enterprise access restricts exact agent and project", func(t *testing.T) {
		testEnterpriseAccessRestriction(t, ctx, repository)
	})
	t.Run("role image lifecycle uses canonical application access", func(t *testing.T) {
		testRoleImageApplicationAccess(t, ctx, repository)
	})
	t.Run("ineligible runtime candidate does not poison healthy claims", func(t *testing.T) {
		testRuntimeCandidateIsolation(t, ctx, repository)
	})
	t.Run("role image admission closes stale policy claims", func(t *testing.T) {
		testRoleImageAdmissionPolicyRotation(t, ctx, repository)
	})
	t.Run("role image promotion binds exact admitted artifact and receipt", func(t *testing.T) {
		testRoleImagePromotionLifecycle(t, ctx, repository)
	})
	t.Run("runtime environment lifecycle returns a complete terminal snapshot", func(t *testing.T) {
		testRuntimeEnvironmentLifecycle(t, ctx, repository, pool)
	})
	t.Run("runtime environment draft publication is validated and version pinned", func(t *testing.T) {
		testEnvironmentDraft(t, ctx, repository, pool)
	})
	t.Run("catalog SQL eligibility matches authoritative evaluator", func(t *testing.T) {
		testCatalogSQLParity(t, ctx, repository, pool)
	})
	t.Run("managed configuration lifecycle is immutable and selectively rebound", func(t *testing.T) {
		testManagedConfigurationLifecycle(t, ctx, repository, pool)
	})
	t.Run("managed draft save and discard preserve immutable history", func(t *testing.T) {
		testManagedDraftLifecycle(t, ctx, repository)
	})
	t.Run("OpenAPI import publishes and binds a bounded origin", func(t *testing.T) {
		testOpenAPIImportLifecycle(t, ctx, repository)
	})
	t.Run("runtime environment create rejects a missing exact image", func(t *testing.T) {
		testRuntimeEnvironmentRejectsMissingImage(t, ctx, repository)
	})
	t.Run("runtime environment privileged admission requires fresh authentication and permission", func(t *testing.T) {
		testRuntimeEnvironmentPrivilegedAdmission(t, ctx, repository)
	})
	t.Run("stale role runtime contract rejects launch before durable state", func(t *testing.T) {
		testStaleRoleRuntimeContractRejectsLaunch(t, ctx, repository, pool)
	})
	t.Run("new project advances bootstrap runner without replacing published environments", func(t *testing.T) {
		testBootstrapRunnerAdvancesForNewAgent(t, ctx, repository)
	})
	t.Run("runtime configuration publish validates canonical provider accounts", func(t *testing.T) {
		testRuntimeConfigurationPublish(t, ctx, repository)
	})
	t.Run("session provider affinity survives policy mutation and fails closed on revoke", func(t *testing.T) {
		testSessionProviderAffinityAfterPolicyMutation(t, ctx, repository, pool)
	})
	t.Run("runtime secret lifecycle is crash consistent", func(t *testing.T) {
		testRuntimeSecretCrashConsistency(t, ctx, repository)
	})
	t.Run("runtime secret drafts preserve staged lifecycle and cleanup fences", func(t *testing.T) {
		testRuntimeSecretDraftLifecycle(t, ctx, repository)
	})
	t.Run("provider auth rejection requires exact credential reauthorization", func(t *testing.T) {
		testProviderAuthRejectionLifecycle(t, ctx, repository, pool)
	})
	t.Run("system assistant runtime image creates an immutable environment revision", func(t *testing.T) {
		testSystemAssistantRuntimeEnvironmentReconciliation(t, ctx, repository, pool)
	})
	t.Run("organization runtime images reject cross scope and retain custom configuration", func(t *testing.T) {
		testOrganizationRuntimeImageScope(t, ctx, repository, pool)
	})
	t.Run("system assistant warm runtime fails over through provider policy", func(t *testing.T) {
		testSystemAssistantWarmRuntimeProviderFailover(t, ctx, repository, pool)
	})
	t.Run("system assistant core prompt upgrades forward only", func(t *testing.T) {
		testSystemAssistantCorePromptUpgrade(t, ctx, repository, pool)
	})
	t.Run("provider credential cleanup is durable fenced and exact", func(t *testing.T) {
		// Claim обслуживает глобальную очередь; собственная БД не смешивает задачи с прежними subtests.
		isolated := newIsolatedAssistantComponentPool(t, ctx)
		defer isolated.Close()
		isolatedRepository := newSyntheticRuntimeComponentRepository(t, ctx, isolated)
		testProviderCredentialCleanupLifecycle(t, ctx, isolatedRepository, isolated)
	})
	t.Run("interaction identity is owner bound scoped and revocable", func(t *testing.T) { testInteractionIdentity(t, ctx, repository, pool) })
	t.Run("integration connection tests bind exact workload before replay", func(t *testing.T) { testIntegrationTestAuthority(t, ctx, repository) })
	t.Run("secret revision impact selected rebind and retention", func(t *testing.T) { testSecretImpact(t, ctx, repository, pool) })
	t.Run("STT system roles advance immutably", func(t *testing.T) { testSTTRoleMigration(t, ctx, pool) })
	t.Run("managed binding global CAS rejects stale absence and pins", func(t *testing.T) {
		testManagedBindingCAS(t, ctx, repository)
	})
	t.Run("integration definition binding read is authoritative and permission scoped", func(t *testing.T) {
		testIntegrationDefinitionBindingRead(t, ctx, repository)
	})
	// Последний сценарий намеренно отключает выбранный аккаунт; последующих runtime fixtures нет.
	t.Run("account selection rechecks disabled account after lock wait", func(t *testing.T) {
		testProviderSelectionAfterLockWait(t, ctx, repository)
	})
}

// testManagedConfigurationLifecycle builds its own catalog/project/agent fixtures and exercises
// prompt draft replay, OCC, validation, immutable publication and selective consumer rebind. It
// also checks search/VFS/catalog/history pagination and delegates metadata redaction, Git
// ownership, impact and CFG scenarios. The STT branch pins published configuration and credential
// generation across broker/trusted-cluster reads, rejects changed or ineligible accounts, and
// restores its revoked account fixture. Role-image branches check project/version/snapshot
// boundaries, replacement-build fencing and rejection of unpromoted effective images; integration
// reads require the pinned kind and authority. Git copy/detach preserves lineage and published
// rows reject UPDATE/DELETE. Direct SQL only arranges/observes component state; no STT, image
// build or integration is executed.
// testManagedConfigurationLifecycle создаёт собственные catalog/project/agent fixtures и проверяет
// повтор draft, OCC, валидацию, неизменяемую публикацию prompt и выборочную перепривязку consumer.
// Проверяет pagination поиска/VFS/catalog/history и делегирует сценарии metadata redaction, Git
// ownership, impact и CFG. Ветка STT связывает опубликованную конфигурацию с credential generation
// в broker/trusted-cluster reads, отклоняет изменённые или недопустимые accounts и восстанавливает
// отозванный тестовый account. Ветки role image проверяют project/version/snapshot boundaries,
// отмену заменённой сборки и запрет effective image без promotion; integration reads требуют
// закреплённый kind и полномочия. Git copy/detach сохраняет lineage, опубликованные строки
// запрещают UPDATE/DELETE. Прямой SQL только подготавливает и наблюдает компонентное состояние;
// STT, image build и integration не исполняются.
func testManagedConfigurationLifecycle(t *testing.T, ctx context.Context, repository *Repository, pool *pgxpool.Pool) {
	// Адресный запуск сам завершает owner catalog tasks, не зависит от соседних сценариев.
	seedObservedCatalogFixture(t, ctx, repository)
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		ExternalDisplayName: "Managed configuration owner", CallerWorkload: "control-api-gateway",
		Operation: "platform.command.projects.create",
	}, "control-api-gateway")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct managed configuration service: %v", err)
	}
	projectResult, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-configuration-project"},
		Payload:  command.ProjectInput{Name: "Managed configuration project", Language: "ru"}})
	if err != nil || projectResult.Project == nil {
		t.Fatalf("create managed configuration project: project=%#v err=%v", projectResult.Project, err)
	}
	agent := createLifecycleAgent(t, ctx, service, owner, projectResult.Project.Ref,
		"managed-configuration-agent", "Managed configuration agent")
	payload := command.ManagedConfigurationInput{ProjectRef: projectResult.Project.Ref,
		Name: "Customer support prompt", ContentFormat: "TEXT", Content: "Проект {{ .project.ref }}, задача {{ .task }}."}
	createCommand := command.Command{Kind: command.CreatePromptTemplateDraft, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-prompt-create"}, Payload: payload}
	created, err := service.Execute(ctx, createCommand)
	if err != nil || created.ManagedConfiguration == nil || created.ManagedRevision == nil || created.ManagedRevision.State != "DRAFT" {
		t.Fatalf("create managed prompt draft: result=%#v err=%v", created, err)
	}
	replayed, err := service.Execute(ctx, createCommand)
	if err != nil || replayed.ManagedRevision == nil || replayed.ManagedRevision.Ref != created.ManagedRevision.Ref {
		t.Fatalf("replay managed prompt draft: result=%#v err=%v", replayed, err)
	}
	staleVersion := created.ManagedConfiguration.Version + 1
	if _, err := service.Execute(ctx, command.Command{Kind: command.ValidatePromptTemplateDraft, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-prompt-stale", ExpectedVersion: &staleVersion},
		Payload:  command.ManagedConfigurationInput{ConfigurationRef: created.ManagedConfiguration.Ref, RevisionRef: created.ManagedRevision.Ref}}); !errors.Is(err, domainerrs.ErrVersionMismatch) {
		t.Fatalf("stale managed prompt validation was not rejected: %v", err)
	}
	version := created.ManagedConfiguration.Version
	validated, err := service.Execute(ctx, command.Command{Kind: command.ValidatePromptTemplateDraft, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-prompt-validate", ExpectedVersion: &version},
		Payload:  command.ManagedConfigurationInput{ConfigurationRef: created.ManagedConfiguration.Ref, RevisionRef: created.ManagedRevision.Ref}})
	if err != nil || validated.ManagedRevision == nil || validated.ManagedRevision.State != "VALID" {
		t.Fatalf("validate managed prompt: result=%#v err=%v", validated, err)
	}
	version = validated.ManagedConfiguration.Version
	published, err := executePromptPublicationFixture(t, ctx, service, command.Command{Kind: command.PublishPromptTemplateDraft, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-prompt-publish", ExpectedVersion: &version},
		Payload:  command.ManagedConfigurationInput{ConfigurationRef: created.ManagedConfiguration.Ref, RevisionRef: created.ManagedRevision.Ref}})
	if err != nil || published.ManagedRevision == nil || published.ManagedRevision.State != "PUBLISHED" {
		t.Fatalf("publish managed prompt: result=%#v err=%v", published, err)
	}
	impact, err := service.GetManagedConfigurationImpact(ctx, owner, created.ManagedConfiguration.Ref, created.ManagedRevision.Ref, query.Filter{})
	if err != nil || impact.Digest == "" || len(impact.Consumers) != 0 {
		t.Fatalf("preview managed prompt impact: impact=%#v err=%v", impact, err)
	}
	version = published.ManagedConfiguration.Version
	rebound, err := service.Execute(ctx, command.Command{Kind: command.RebindPromptTemplate, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-prompt-rebind", ExpectedVersion: &version},
		Payload: command.ManagedConfigurationInput{ConfigurationRef: created.ManagedConfiguration.Ref,
			RevisionRef: created.ManagedRevision.Ref, ImpactDigest: impact.Digest,
			Consumers: []entity.ManagedConfigurationConsumer{{Kind: "AGENT", Ref: agent.Ref, ExpectedAbsent: true}}}})
	if err != nil || rebound.ManagedConfiguration == nil || rebound.ManagedConfiguration.Version != version+1 {
		t.Fatalf("rebind managed prompt: result=%#v err=%v", rebound, err)
	}
	version = rebound.ManagedConfiguration.Version
	if _, err := service.Execute(ctx, command.Command{Kind: command.CreatePromptTemplateDraft, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-prompt-create-stale"},
		Payload: command.ManagedConfigurationInput{ConfigurationRef: created.ManagedConfiguration.Ref,
			Name: payload.Name, ContentFormat: "TEXT", Content: "Неизвестная {{ .missing.variable }}."}}); !errors.Is(err, domainerrs.ErrVersionMismatch) {
		t.Fatalf("managed prompt draft without expected version was not rejected: %v", err)
	}
	invalidDraft, err := service.Execute(ctx, command.Command{Kind: command.CreatePromptTemplateDraft, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-prompt-create-invalid", ExpectedVersion: &version},
		Payload: command.ManagedConfigurationInput{ConfigurationRef: created.ManagedConfiguration.Ref,
			Name: payload.Name, ContentFormat: "TEXT", Content: "Неизвестная {{ .missing.variable }}."}})
	if err != nil || invalidDraft.ManagedRevision == nil || invalidDraft.ManagedRevision.State != "DRAFT" {
		t.Fatalf("create invalid managed prompt draft: result=%#v err=%v", invalidDraft, err)
	}
	version = invalidDraft.ManagedConfiguration.Version
	invalidDraft, err = service.Execute(ctx, command.Command{Kind: command.ValidatePromptTemplateDraft, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-prompt-validate-invalid", ExpectedVersion: &version},
		Payload: command.ManagedConfigurationInput{ConfigurationRef: created.ManagedConfiguration.Ref,
			RevisionRef: invalidDraft.ManagedRevision.Ref}})
	if err != nil || invalidDraft.ManagedRevision == nil || invalidDraft.ManagedRevision.State != "INVALID" {
		t.Fatalf("validate invalid managed prompt draft: result=%#v err=%v", invalidDraft, err)
	}
	version = invalidDraft.ManagedConfiguration.Version
	correctedDraft, err := service.Execute(ctx, command.Command{Kind: command.CreatePromptTemplateDraft, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-prompt-create-corrected", ExpectedVersion: &version},
		Payload: command.ManagedConfigurationInput{ConfigurationRef: created.ManagedConfiguration.Ref,
			Name: payload.Name, ContentFormat: "TEXT", Content: "Исправлено для {{ .project.ref }}."}})
	if err != nil || correctedDraft.ManagedRevision == nil || correctedDraft.ManagedRevision.State != "DRAFT" {
		t.Fatalf("create corrected managed prompt draft: result=%#v err=%v", correctedDraft, err)
	}
	resolvedOwner, err := repository.ResolvePrincipal(ctx, owner)
	if err != nil {
		t.Fatalf("resolve managed configuration owner: %v", err)
	}
	ownerScope, err := repository.resolveScope(ctx, resolvedOwner)
	if err != nil {
		t.Fatalf("resolve managed configuration owner scope: %v", err)
	}
	effective, err := repository.GetEffectivePromptTemplate(ctx, resolvedOwner, agent.Ref)
	if err != nil || effective.Ref != created.ManagedRevision.Ref || effective.Content != payload.Content {
		t.Fatalf("read effective managed prompt: prompt=%#v err=%v", effective, err)
	}
	correctedVersion := correctedDraft.ManagedConfiguration.Version
	correctedValidated, err := service.Execute(ctx, command.Command{Kind: command.ValidatePromptTemplateDraft, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-prompt-validate-corrected", ExpectedVersion: &correctedVersion},
		Payload: command.ManagedConfigurationInput{ConfigurationRef: created.ManagedConfiguration.Ref,
			RevisionRef: correctedDraft.ManagedRevision.Ref}})
	if err != nil || correctedValidated.ManagedRevision == nil || correctedValidated.ManagedRevision.State != "VALID" {
		t.Fatalf("validate corrected managed prompt: result=%#v err=%v", correctedValidated, err)
	}
	correctedVersion = correctedValidated.ManagedConfiguration.Version
	correctedPublished, err := executePromptPublicationFixture(t, ctx, service, command.Command{Kind: command.PublishPromptTemplateDraft, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-prompt-publish-corrected", ExpectedVersion: &correctedVersion},
		Payload: command.ManagedConfigurationInput{ConfigurationRef: created.ManagedConfiguration.Ref,
			RevisionRef: correctedDraft.ManagedRevision.Ref}})
	if err != nil || correctedPublished.ManagedRevision == nil || correctedPublished.ManagedRevision.State != "PUBLISHED" {
		t.Fatalf("publish corrected managed prompt: result=%#v err=%v", correctedPublished, err)
	}
	effective, err = repository.GetEffectivePromptTemplate(ctx, resolvedOwner, agent.Ref)
	if err != nil || effective.Ref != created.ManagedRevision.Ref || effective.Content != payload.Content {
		t.Fatalf("publish changed consumer before selective rebind: prompt=%#v err=%v", effective, err)
	}
	correctedImpact, err := service.GetManagedConfigurationImpact(ctx, owner, created.ManagedConfiguration.Ref, correctedDraft.ManagedRevision.Ref, query.Filter{})
	if err != nil || len(correctedImpact.Consumers) != 1 || correctedImpact.Consumers[0].RevisionRef != created.ManagedRevision.Ref {
		t.Fatalf("corrected managed prompt impact: impact=%#v err=%v", correctedImpact, err)
	}
	correctedVersion = correctedPublished.ManagedConfiguration.Version
	correctedRebound, err := service.Execute(ctx, command.Command{Kind: command.RebindPromptTemplate, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-prompt-rebind-corrected", ExpectedVersion: &correctedVersion},
		Payload: command.ManagedConfigurationInput{ConfigurationRef: created.ManagedConfiguration.Ref,
			RevisionRef: correctedDraft.ManagedRevision.Ref, ImpactDigest: correctedImpact.Digest,
			Consumers: correctedImpact.Consumers}})
	if err != nil || correctedRebound.ManagedConfiguration == nil {
		t.Fatalf("selectively rebind corrected managed prompt: result=%#v err=%v", correctedRebound, err)
	}
	effective, err = repository.GetEffectivePromptTemplate(ctx, resolvedOwner, agent.Ref)
	if err != nil || effective.Ref != correctedDraft.ManagedRevision.Ref || effective.Content != "Исправлено для {{ .project.ref }}." {
		t.Fatalf("read selectively rebound managed prompt: prompt=%#v err=%v", effective, err)
	}
	search, total, nextPageToken, err := service.Search(ctx, owner, query.Filter{
		ProjectRef: projectResult.Project.Ref, Query: "Managed", Page: query.Page{Size: 1},
	})
	if err != nil || len(search) != 1 || total < 2 || nextPageToken == "" {
		t.Fatalf("search first page: items=%#v total=%d next=%q err=%v", search, total, nextPageToken, err)
	}
	for _, statement := range []string{
		`UPDATE control_plane.agents SET updated_at = clock_timestamp() WHERE ref = $1`,
		`UPDATE control_plane.workflows SET updated_at = clock_timestamp() WHERE ref = $1`,
		`UPDATE control_plane.projects SET updated_at = clock_timestamp() WHERE ref = $1`,
		`UPDATE control_plane.runs SET updated_at = clock_timestamp() WHERE ref = $1`,
	} {
		if _, err := pool.Exec(ctx, statement, search[0].Ref); err != nil {
			t.Fatalf("mutate search display timestamp between pages: %v", err)
		}
	}
	secondPage, secondTotal, _, err := service.Search(ctx, owner, query.Filter{
		ProjectRef: projectResult.Project.Ref, Query: "Managed", Page: query.Page{Size: 1, Token: nextPageToken},
	})
	if err != nil || len(secondPage) != 1 || secondTotal != total || secondPage[0].Ref == search[0].Ref {
		t.Fatalf("search second page: items=%#v total=%d err=%v", secondPage, secondTotal, err)
	}
	if _, _, _, err := service.Search(ctx, owner, query.Filter{
		ProjectRef: projectResult.Project.Ref, Query: "configuration", Page: query.Page{Size: 1, Token: nextPageToken},
	}); !errors.Is(err, domainerrs.ErrInvalid) {
		t.Fatalf("search accepted a cursor from another filter: %v", err)
	}
	rootNodes, rootTotal, _, err := service.ListVFSNodes(ctx, owner, query.Filter{
		ProjectRef: projectResult.Project.Ref, ResourceRef: "/projects", Page: query.Page{Size: 20},
	})
	if err != nil || rootTotal != 1 || len(rootNodes) != 1 || rootNodes[0].EntityRef != projectResult.Project.Ref {
		t.Fatalf("list VFS project root: nodes=%#v total=%d err=%v", rootNodes, rootTotal, err)
	}
	globalRoot, globalRootTotal, _, err := service.ListVFSNodes(ctx, owner, query.Filter{
		ResourceRef: "/projects", Page: query.Page{Size: 100},
	})
	if err != nil || globalRootTotal < 1 || len(globalRoot) < 1 {
		t.Fatalf("list global VFS project root: nodes=%#v total=%d err=%v", globalRoot, globalRootTotal, err)
	}
	foundProject := false
	for _, node := range globalRoot {
		if node.Kind != "PROJECT" {
			t.Fatalf("global VFS root returned a descendant: node=%#v", node)
		}
		foundProject = foundProject || node.EntityRef == projectResult.Project.Ref
	}
	if !foundProject {
		t.Fatalf("global VFS root lost project %q: nodes=%#v", projectResult.Project.Ref, globalRoot)
	}
	missingNodes, missingTotal, _, err := service.ListVFSNodes(ctx, owner, query.Filter{
		ResourceRef: "/projects/not-existing-safe-ref", Page: query.Page{Size: 20},
	})
	if err != nil || missingTotal != 0 || len(missingNodes) != 0 {
		t.Fatalf("list missing VFS project: nodes=%#v total=%d err=%v", missingNodes, missingTotal, err)
	}
	agentNodes, agentTotal, _, err := service.ListVFSNodes(ctx, owner, query.Filter{
		ProjectRef:  projectResult.Project.Ref,
		ResourceRef: "/projects/" + projectResult.Project.Ref + "/agents", Page: query.Page{Size: 20},
	})
	if err != nil || agentTotal != 1 || len(agentNodes) != 1 || agentNodes[0].EntityRef != agent.Ref {
		t.Fatalf("list VFS agents: nodes=%#v total=%d err=%v", agentNodes, agentTotal, err)
	}
	foundNodes, foundTotal, _, err := service.SearchVFS(ctx, owner, query.Filter{
		ProjectRef: projectResult.Project.Ref, Query: "Managed configuration agent", Page: query.Page{Size: 20},
	})
	if err != nil || foundTotal != 1 || len(foundNodes) != 1 || foundNodes[0].EntityRef != agent.Ref {
		t.Fatalf("search VFS agents: nodes=%#v total=%d err=%v", foundNodes, foundTotal, err)
	}
	globalFound, globalFoundTotal, _, err := service.SearchVFS(ctx, owner, query.Filter{
		Query: "Managed configuration agent", Page: query.Page{Size: 20},
	})
	if err != nil || globalFoundTotal != 1 || len(globalFound) != 1 || globalFound[0].EntityRef != agent.Ref {
		t.Fatalf("search global VFS agents: nodes=%#v total=%d err=%v", globalFound, globalFoundTotal, err)
	}
	models, modelTotal, modelNext, err := service.ListModelCapabilities(ctx, owner, "opencode-synthetic", "", query.Filter{Page: query.Page{Size: 2}})
	if err != nil || len(models) != 2 || modelTotal != 3 || modelNext == "" || models[0].ID != bootstrapCatalogPagingModel ||
		!models[0].Available || models[1].ID != "gpt-5" || !models[1].Available || models[1].DefaultReasoningEffort != "high" {
		t.Fatalf("list effective model capabilities: items=%d total=%d cursor=%t error=%v", len(models), modelTotal, modelNext != "", err)
	}
	secondModels, secondTotal, secondNext, err := service.ListModelCapabilities(ctx, owner, "opencode-synthetic", "", query.Filter{Page: query.Page{Size: 2, Token: modelNext}})
	if err != nil || len(secondModels) != 1 || secondTotal != modelTotal || secondNext != "" || secondModels[0].ID != "non-reasoning" || !secondModels[0].Available {
		t.Fatalf("continue effective model capabilities: items=%d total=%d cursor=%t error=%v", len(secondModels), secondTotal, secondNext != "", err)
	}
	if _, _, _, err := service.ListModelCapabilities(ctx, owner, "opencode-synthetic", "", query.Filter{Query: "gpt", Page: query.Page{Size: 2, Token: modelNext}}); !errors.Is(err, domainerrs.ErrInvalid) {
		t.Fatalf("model catalog accepted a cursor from another filter: %v", err)
	}
	configuration, history, historyTotal, next, err := service.ListManagedConfigurationHistory(ctx, owner, created.ManagedConfiguration.Ref, query.Page{Size: 2})
	if err != nil || configuration.Ref != created.ManagedConfiguration.Ref || len(history) != 2 || historyTotal != 3 || next == "" {
		t.Fatalf("read managed prompt history: configuration=%#v history=%#v total=%d next=%q err=%v", configuration, history, historyTotal, next, err)
	}
	for _, revision := range history {
		if revision.Content == "" {
			t.Fatalf("owner managed prompt history was unexpectedly redacted: %#v", revision)
		}
	}
	if configuration.CurrentRevision == nil || configuration.CurrentRevision.State != "PUBLISHED" || configuration.CurrentRevision.Content == "" {
		t.Fatal("owner prompt history is missing the readable published revision")
	}
	remainingConfiguration, remainingHistory, remainingTotal, remainingNext, err := service.ListManagedConfigurationHistory(ctx, owner, created.ManagedConfiguration.Ref, query.Page{Size: 2, Token: next})
	if err != nil || len(remainingHistory) != 1 || remainingTotal != historyTotal || remainingNext != "" {
		t.Fatalf("continue managed prompt history: history=%#v total=%d next=%q err=%v", remainingHistory, remainingTotal, remainingNext, err)
	}
	if remainingConfiguration.CurrentRevision == nil || remainingConfiguration.CurrentRevision.Ref != configuration.CurrentRevision.Ref || remainingConfiguration.CurrentRevision.Digest != configuration.CurrentRevision.Digest {
		t.Fatal("later prompt history page lost the exact published revision")
	}
	testManagedPromptHistoryRedaction(t, ctx, repository, service, owner, projectResult.Project.Ref, created.ManagedConfiguration.Ref)
	testManagedGitOwnership(t, ctx, service, pool, owner, *correctedRebound.ManagedConfiguration, effective.Ref)
	sttProviderAccountRef := createSTTProviderFixture(t, ctx, repository, ownerScope.organizationID, owner.ActorID)
	sttContent := fmt.Sprintf(`{"name":"System STT","stt":{"enabled":true,"providerAccountRef":%q,"model":"gpt-transcribe","language":"ru","permissionKey":"platform.stt.use","parameters":{"keywords":["Kodex"],"prompt":"Names","temperature":0.2,"chunkingStrategy":"auto"}}}`, sttProviderAccountRef)
	sttCreated, err := service.Execute(ctx, command.Command{Kind: command.CreateSystemSTTDraft, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-system-stt-create"},
		Payload:  command.ManagedConfigurationInput{Name: "System STT", ContentFormat: "JSON", Content: sttContent}})
	if err != nil || sttCreated.ManagedConfiguration == nil || sttCreated.ManagedRevision == nil {
		t.Fatalf("create system STT draft: result=%#v err=%v", sttCreated, err)
	}
	sttVersion := sttCreated.ManagedConfiguration.Version
	sttValidated, err := service.Execute(ctx, command.Command{Kind: command.ValidateSystemSTTDraft, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-system-stt-validate", ExpectedVersion: &sttVersion},
		Payload:  command.ManagedConfigurationInput{ConfigurationRef: sttCreated.ManagedConfiguration.Ref, RevisionRef: sttCreated.ManagedRevision.Ref}})
	if err != nil || sttValidated.ManagedRevision == nil || sttValidated.ManagedRevision.State != "VALID" {
		t.Fatalf("validate system STT draft: result=%#v err=%v", sttValidated, err)
	}
	sttVersion = sttValidated.ManagedConfiguration.Version
	sttPublished, err := service.Execute(ctx, command.Command{Kind: command.PublishSystemSTTDraft, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-system-stt-publish", ExpectedVersion: &sttVersion},
		Payload:  command.ManagedConfigurationInput{ConfigurationRef: sttCreated.ManagedConfiguration.Ref, RevisionRef: sttCreated.ManagedRevision.Ref}})
	if err != nil || sttPublished.ManagedRevision == nil || sttPublished.ManagedRevision.State != "PUBLISHED" {
		t.Fatalf("publish system STT draft: result=%#v err=%v", sttPublished, err)
	}
	sttHistory, _, _, _, err := service.ListManagedConfigurationHistory(ctx, owner, sttCreated.ManagedConfiguration.Ref, query.Page{Size: 1})
	if err != nil || sttHistory.CurrentRevision == nil || sttHistory.CurrentRevision.Ref != sttPublished.ManagedRevision.Ref || sttHistory.CurrentRevision.Digest != sttPublished.ManagedRevision.Digest {
		t.Fatalf("system STT history lost the published revision: %v", err)
	}
	sttImpact, err := service.GetManagedConfigurationImpact(ctx, owner, sttCreated.ManagedConfiguration.Ref, sttCreated.ManagedRevision.Ref, query.Filter{})
	if err != nil || sttImpact.Digest == "" {
		t.Fatalf("preview system STT impact: impact=%#v err=%v", sttImpact, err)
	}
	sttVersion = sttPublished.ManagedConfiguration.Version
	sttRebound, err := service.Execute(ctx, command.Command{Kind: command.RebindSystemSTT, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-system-stt-rebind", ExpectedVersion: &sttVersion},
		Payload: command.ManagedConfigurationInput{ConfigurationRef: sttCreated.ManagedConfiguration.Ref,
			RevisionRef: sttCreated.ManagedRevision.Ref, ImpactDigest: sttImpact.Digest,
			Consumers: []entity.ManagedConfigurationConsumer{{Kind: "STT_SERVICE", Ref: "stt-tts-service", ExpectedAbsent: true}}}})
	if err != nil || sttRebound.ManagedConfiguration == nil || sttRebound.ManagedConfiguration.Version != sttVersion+1 {
		t.Fatalf("rebind system STT consumer: result=%#v err=%v", sttRebound, err)
	}
	if _, err := pool.Exec(ctx, `
INSERT INTO control_plane.provider_authorization_attempts
    (ref, organization_id, provider_account_id, method, state, created_by)
SELECT 'pauth_component_stt_api_key', $1::uuid, account.id, 'API_KEY', 'AUTHORIZED', $2::uuid
FROM control_plane.provider_accounts account
WHERE account.organization_id = $1::uuid AND account.ref = $3
`, ownerScope.organizationID, owner.ActorID, sttProviderAccountRef); err != nil {
		t.Fatalf("materialize system STT API key authorization fixture: %v", err)
	}
	sttConfiguration, err := service.GetSystemSTTConfiguration(ctx, owner)
	if err != nil || !sttConfiguration.Ready || sttConfiguration.RevisionRef != sttCreated.ManagedRevision.Ref ||
		sttConfiguration.ProviderAccountRef != sttProviderAccountRef || sttConfiguration.ProviderCredentialGeneration == 0 {
		t.Fatalf("read system STT configuration: configuration=%#v err=%v", sttConfiguration, err)
	}
	if !sttConfiguration.Enabled || sttConfiguration.MaximumAudioBytes != 10<<20 || sttConfiguration.MaximumAudioDurationMilliseconds != 120000 ||
		len(sttConfiguration.Parameters.Keywords) != 1 || sttConfiguration.Parameters.Keywords[0] != "Kodex" || sttConfiguration.Parameters.Prompt != "Names" ||
		sttConfiguration.Parameters.Temperature != 0.2 || sttConfiguration.Parameters.ChunkingStrategy != "auto" {
		t.Fatal("immutable STT parameters or recommended limits were lost")
	}
	var sttProjectID string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM control_plane.projects WHERE ref = $1`, projectResult.Project.Ref).Scan(&sttProjectID); err != nil {
		t.Fatalf("read system STT project identity: %v", err)
	}
	broker := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "secret-broker", Operation: "platform.credential-projections.stt.resolve",
	}, "secret-broker")
	projectionInput := platformrepo.TranscriptionCredentialProjectionInput{
		Authority: platformrepo.CredentialProjectionAuthority{
			ActorID: owner.ActorID, TenantID: ownerScope.organizationID, ProjectID: sttProjectID,
			SourceRevision: 9, SourceDigestSHA256: strings.Repeat("a", 64), ProofJTI: "9671137c-0288-4446-803e-f3c2d13dcbe8",
			CallerWorkloadID: "stt-tts-service", CallerFullMethod: sttProjectionMethod,
			CallerCredentialRevision: 3, ExpiresAt: time.Now().UTC().Add(30 * time.Second),
		},
		ProviderAccountRef: sttProviderAccountRef, ProviderCredentialGeneration: sttConfiguration.ProviderCredentialGeneration,
		ConfigRevision: uint64(sttConfiguration.Revision), ConfigDigestSHA256: sttConfiguration.Digest,
	}
	credentialProjection, err := service.ResolveTranscriptionCredentialProjection(ctx, broker, projectionInput)
	if err != nil || credentialProjection.ProviderCredential.AccountRef != sttProviderAccountRef ||
		uint64(credentialProjection.ProviderCredential.CredentialRevision) != sttConfiguration.ProviderCredentialGeneration {
		t.Fatalf("resolve exact system STT credential: projection=%#v err=%v", credentialProjection, err)
	}
	organizationProjection := projectionInput
	organizationProjection.Authority.ProjectID = ""
	if _, err := service.ResolveTranscriptionCredentialProjection(ctx, broker, organizationProjection); err != nil {
		t.Fatalf("resolve organization scoped STT credential: %v", err)
	}
	trustedRepository := *repository
	trustedRepository.trustedCluster = true
	trustedService, err := platformservice.New(&trustedRepository)
	if err != nil {
		t.Fatal(err)
	}
	trustedPrincipal := owner
	trustedPrincipal.CallerWorkload, trustedPrincipal.Permission = "secret-broker", platformrepo.TrustedSTTCredentialOperation
	trustedPrincipal.AuthorityTenant, trustedPrincipal.ProjectRef, trustedPrincipal.CredentialRevision = ownerScope.organizationID, "", 9
	trustedProjection := organizationProjection
	trustedProjection.Authority.RPCProfile, trustedProjection.Authority.ProofJTI = "trusted-cluster", ""
	trustedProjection.Authority.CallerCredentialRevision = trustedPrincipal.CredentialRevision
	if projected, err := trustedService.ResolveTranscriptionCredentialProjection(ctx, trustedPrincipal, trustedProjection); err != nil ||
		projected.ProviderCredential != credentialProjection.ProviderCredential {
		t.Fatalf("trusted projection did not preserve exact credential descriptor: %v", err)
	}
	for _, mutate := range []func(*platformrepo.TranscriptionCredentialProjectionInput){
		func(i *platformrepo.TranscriptionCredentialProjectionInput) {
			i.ConfigDigestSHA256 = strings.Repeat("f", 64)
		},
		func(i *platformrepo.TranscriptionCredentialProjectionInput) { i.ConfigRevision++ },
		func(i *platformrepo.TranscriptionCredentialProjectionInput) { i.ProviderCredentialGeneration++ },
		func(i *platformrepo.TranscriptionCredentialProjectionInput) { i.ProviderAccountRef = "pacc_unrelated" },
	} {
		candidate := trustedProjection
		mutate(&candidate)
		if _, err := trustedService.ResolveTranscriptionCredentialProjection(ctx, trustedPrincipal, candidate); !errors.Is(err, domainerrs.ErrNotFound) {
			t.Fatalf("trusted projection accepted changed configuration/account: %v", err)
		}
	}
	changedConfig := projectionInput
	changedConfig.ConfigDigestSHA256 = strings.Repeat("f", 64)
	if _, err := service.ResolveTranscriptionCredentialProjection(ctx, broker, changedConfig); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("changed system STT config was accepted: %v", err)
	}
	if _, err := pool.Exec(ctx, queryProviderSTTDeleting, sttProviderAccountRef); err != nil {
		t.Fatal(err)
	}
	deletingSTT, err := service.GetSystemSTTConfiguration(ctx, owner)
	if err != nil || deletingSTT.Ready || deletingSTT.RevisionRef != sttConfiguration.RevisionRef || !contains(deletingSTT.ReadinessBlockers, "STT_PROVIDER_ACCOUNT_INELIGIBLE") {
		t.Fatalf("deleting account left speech ready or rewrote config: %v", err)
	}
	if _, err := service.ResolveTranscriptionCredentialProjection(ctx, broker, projectionInput); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("deleting account granted new speech credential: %v", err)
	}
	if _, err := trustedService.ResolveTranscriptionCredentialProjection(ctx, trustedPrincipal, trustedProjection); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("trusted projection accepted deleting account: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE control_plane.provider_accounts SET enabled = false, state = 'REVOKED', current_credential_revision_id = NULL WHERE ref = $1`, sttProviderAccountRef); err != nil {
		t.Fatalf("revoke system STT account fixture: %v", err)
	}
	if _, err := service.ResolveTranscriptionCredentialProjection(ctx, broker, projectionInput); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("revoked system STT account was accepted: %v", err)
	}
	if _, err := trustedService.ResolveTranscriptionCredentialProjection(ctx, trustedPrincipal, trustedProjection); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("trusted projection accepted revoked account: %v", err)
	}
	if _, err := pool.Exec(ctx, `
UPDATE control_plane.provider_accounts account
SET enabled = true,
    state = 'AUTHORIZED',
    current_credential_revision_id = credential.id
FROM control_plane.provider_credential_revisions credential
WHERE account.ref = $1
  AND credential.ref = $2
  AND credential.provider_account_id = account.id`, sttProviderAccountRef, credentialProjection.ProviderCredential.CredentialRevisionRef); err != nil {
		t.Fatalf("restore system STT account fixture: %v", err)
	}
	// Consumer принадлежит этому сценарию, а не окружению соседнего lifecycle-теста.
	consumerConfiguration, err := service.GetAgentRuntimeConfiguration(ctx, owner, agent.Ref)
	if err != nil || consumerConfiguration.Environment.Ref == "" || consumerConfiguration.Environment.ProjectRef != projectResult.Project.Ref {
		t.Fatalf("read runtime environment consumer fixture: %v", err)
	}
	environmentRef, environmentProjectRef := consumerConfiguration.Environment.Ref, projectResult.Project.Ref
	roleCatalog, _ := promotionComponentCatalog(t)
	repository.ConfigureRoleImageCatalog(roleCatalog)
	roleAgent := createLifecycleAgent(t, ctx, service, owner, environmentProjectRef, "managed-role-image-agent", "Managed image role")
	roleTemplate, err := roleCatalog.Resolve(entity.RoleEnvironmentSelection{EnvironmentKey: "promotion"})
	if err != nil {
		t.Fatalf("resolve assistant image environment: %v", err)
	}
	assistantRecipeInput := command.AssistantRoleImageRecipeInput{ProjectRef: environmentProjectRef,
		AgentRef: roleAgent.Ref, AgentVersion: roleAgent.Version, Name: "Assistant-managed image",
		Environment: entity.RoleEnvironmentSelection{EnvironmentKey: "promotion", Dockerfile: roleTemplate.Dockerfile + "\n# assistant create\n"}}
	staleRecipeInput := assistantRecipeInput
	staleRecipeInput.AgentVersion++
	if _, err := service.Execute(ctx, command.Command{Kind: command.CreateAssistantRoleImageRecipe, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "assistant-role-image-stale"}, Payload: staleRecipeInput}); !errors.Is(err, domainerrs.ErrVersionMismatch) {
		t.Fatalf("assistant image accepted stale employee role: %v", err)
	}
	foreignRecipeInput := assistantRecipeInput
	foreignRecipeInput.ProjectRef = "prj_unknown"
	if _, err := service.Execute(ctx, command.Command{Kind: command.CreateAssistantRoleImageRecipe, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "assistant-role-image-cross-project"}, Payload: foreignRecipeInput}); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("assistant image crossed project boundary: %v", err)
	}
	assistantRecipe, err := service.Execute(ctx, command.Command{Kind: command.CreateAssistantRoleImageRecipe, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "assistant-role-image-create"}, Payload: assistantRecipeInput})
	if err != nil || len(assistantRecipe.RuntimeItems) != 1 || assistantRecipe.RuntimeItems[0]["imageBuildRef"] == "" {
		t.Fatalf("assistant image did not queue a build: result=%#v err=%v", assistantRecipe.RuntimeItems, err)
	}
	var assistantConfigurationRef, assistantRevisionRef, assistantState, assistantContent, assistantBuildRef string
	var assistantGeneration uint64
	if err := pool.QueryRow(ctx, queryRoleImageManagedReadback, assistantRecipe.CreatedRefs[0],
		assistantRecipe.RuntimeItems[0]["imageBuildRef"]).Scan(&assistantConfigurationRef, &assistantRevisionRef,
		&assistantState, &assistantContent, &assistantGeneration, &assistantBuildRef); err != nil ||
		assistantConfigurationRef == "" || assistantRevisionRef == "" || assistantState != "PUBLISHED" || assistantBuildRef == "" {
		t.Fatalf("assistant image managed build readback: state=%q err=%v", assistantState, err)
	}
	var imageVersion int64
	if err := pool.QueryRow(ctx, `SELECT version FROM control_plane.role_image_recipes WHERE ref=$1`,
		assistantRecipe.CreatedRefs[0]).Scan(&imageVersion); err != nil {
		t.Fatalf("read assistant image version: %v", err)
	}
	imageUpdate := command.AssistantRoleImageUpdateInput{ProjectRef: environmentProjectRef,
		RecipeRef: assistantRecipe.CreatedRefs[0], Name: "Assistant-managed image updated",
		Environment: entity.RoleEnvironmentSelection{EnvironmentKey: "promotion", Dockerfile: roleTemplate.Dockerfile + "\n# assistant update\n"}}
	imageUpdateRecipe, err := roleCatalog.Resolve(imageUpdate.Environment)
	if err != nil {
		t.Fatalf("resolve confirmed assistant image update: %v", err)
	}
	imageUpdate.SpecSHA256 = roleImageDigest(imageUpdateRecipe)
	imageTx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		t.Fatalf("open assistant image plan snapshot: %v", err)
	}
	imageOperation, err := repository.hydrateAssistantRoleImageUpdate(ctx, imageTx, ownerScope, environmentProjectRef,
		entity.AssistantPlanOperation{Type: "UPDATE_ROLE_IMAGE_RECIPE", Key: "image-update", Title: "Update image",
			Summary: "Update image", Parameters: map[string]any{"recipeRef": assistantRecipe.CreatedRefs[0], "name": imageUpdate.Name}})
	if err != nil || imageOperation.Target.Ref != assistantRecipe.CreatedRefs[0] || imageOperation.ExpectedVersion == nil ||
		*imageOperation.ExpectedVersion != imageVersion || assistantRoleImageDockerfile(imageOperation.Before) != assistantRecipeInput.Environment.Dockerfile {
		_ = imageTx.Rollback(ctx)
		t.Fatalf("hydrate assistant image update plan: operation=%#v err=%v", imageOperation, err)
	}
	imageOperation, err = normalizeAssistantOperation(imageOperation)
	if err != nil {
		_ = imageTx.Rollback(ctx)
		t.Fatalf("normalize assistant image update: %v", err)
	}
	matching, err := repository.assistantRoleImageUpdateSnapshotMatches(ctx, imageTx, ownerScope, imageOperation)
	if err != nil || !matching {
		_ = imageTx.Rollback(ctx)
		t.Fatalf("assistant image plan snapshot mismatch: matching=%t err=%v", matching, err)
	}
	if err := imageTx.Rollback(ctx); err != nil {
		t.Fatalf("close assistant image plan snapshot: %v", err)
	}
	foreignImageUpdate := imageUpdate
	foreignImageUpdate.ProjectRef = "prj_unknown"
	if _, err := service.Execute(ctx, command.Command{Kind: command.UpdateAssistantRoleImageRecipe, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "assistant-role-image-update-cross-project", ExpectedVersion: &imageVersion},
		Payload:  foreignImageUpdate}); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("assistant image update crossed project boundary: %v", err)
	}
	staleImageVersion := imageVersion + 1
	if _, err := service.Execute(ctx, command.Command{Kind: command.UpdateAssistantRoleImageRecipe, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "assistant-role-image-update-stale", ExpectedVersion: &staleImageVersion},
		Payload:  imageUpdate}); !errors.Is(err, domainerrs.ErrVersionMismatch) {
		t.Fatalf("assistant image update accepted stale recipe version: %v", err)
	}
	updatedImage, err := service.Execute(ctx, command.Command{Kind: command.UpdateAssistantRoleImageRecipe, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "assistant-role-image-update", ExpectedVersion: &imageVersion},
		Payload:  imageUpdate})
	if err != nil || len(updatedImage.RuntimeItems) != 1 || updatedImage.RuntimeItems[0]["imageBuildRef"] == "" ||
		updatedImage.RuntimeItems[0]["imageBuildRef"] == assistantRecipe.RuntimeItems[0]["imageBuildRef"] {
		t.Fatalf("assistant image update did not queue a new build: result=%#v err=%v", updatedImage.RuntimeItems, err)
	}
	var updatedImageName, originalBuildStage string
	if err := pool.QueryRow(ctx, `SELECT name FROM control_plane.role_image_recipes WHERE ref=$1`,
		assistantRecipe.CreatedRefs[0]).Scan(&updatedImageName); err != nil || updatedImageName != imageUpdate.Name {
		t.Fatalf("assistant image update did not persist the name: name=%q err=%v", updatedImageName, err)
	}
	if err := pool.QueryRow(ctx, `SELECT stage FROM control_plane.image_builds WHERE ref=$1`,
		assistantRecipe.RuntimeItems[0]["imageBuildRef"]).Scan(&originalBuildStage); err != nil || originalBuildStage != "CANCELLED" {
		t.Fatalf("assistant image update did not fence previous build: stage=%q err=%v", originalBuildStage, err)
	}
	imageTx, err = pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		t.Fatalf("open stale assistant image snapshot: %v", err)
	}
	matching, err = repository.assistantRoleImageUpdateSnapshotMatches(ctx, imageTx, ownerScope, imageOperation)
	if err != nil || matching {
		_ = imageTx.Rollback(ctx)
		t.Fatalf("stale assistant image plan remained valid: matching=%t err=%v", matching, err)
	}
	if err := imageTx.Rollback(ctx); err != nil {
		t.Fatalf("close stale assistant image snapshot: %v", err)
	}
	roleContent := string(asJSON(map[string]any{"name": "Runtime role image", "roleImage": map[string]any{"roleDefinitionRef": roleAgent.RoleDefinitionRef, "environment": map[string]any{"environmentKey": "promotion"}}}))
	roleImage := publishAndRebindManagedConfiguration(t, ctx, service, owner,
		"managed-role-image", command.CreateRoleImageRevisionDraft, command.ValidateRoleImageRevision,
		command.PublishRoleImageRevision, command.RebindRoleImage,
		command.ManagedConfigurationInput{ProjectRef: environmentProjectRef, Name: "Runtime role image",
			ContentFormat: "JSON", Content: roleContent},
		entity.ManagedConfigurationConsumer{Kind: "RUNTIME_ENVIRONMENT", Ref: environmentRef})
	runtimeReader := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "runtime-controller", Operation: "platform.runtime.role-image-configuration.get",
	}, "runtime-controller")
	roleImageBinding, err := service.GetEffectiveManagedConfiguration(ctx, runtimeReader, "ROLE_IMAGE", "RUNTIME_ENVIRONMENT", environmentRef)
	if err == nil || roleImageBinding.Ref != "" || roleImage.ManagedRevision.State != "PUBLISHED" {
		t.Fatalf("unpromoted recipe became an effective image binding: binding=%#v err=%v", roleImageBinding, err)
	}
	foreignRuntimeReader := runtimeReader
	foreignRuntimeReader.AuthorityTenant = "ffffffff-ffff-4fff-8fff-ffffffffffff"
	if foreign, foreignErr := service.GetEffectiveManagedConfiguration(ctx, foreignRuntimeReader, "ROLE_IMAGE", "RUNTIME_ENVIRONMENT", environmentRef); foreignErr == nil || foreign.Ref != "" {
		t.Fatalf("foreign tenant read role image binding: binding=%#v err=%v", foreign, foreignErr)
	}

	connection, err := service.Execute(ctx, command.Command{Kind: command.CreateConnection, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-definition-connection-create"},
		Payload: command.ConnectionInput{DefinitionKey: "synthetic", Name: "Managed definition consumer",
			PublicConfiguration: map[string]any{"journal": "managed-definition"}}})
	if err != nil || connection.Connection == nil {
		t.Fatalf("create managed definition connection consumer: connection=%#v err=%v", connection.Connection, err)
	}
	integrationDefinition := publishAndRebindManagedConfiguration(t, ctx, service, owner,
		"managed-integration-definition", command.CreateIntegrationDefinition, command.ValidateIntegrationDefinition,
		command.PublishIntegrationDefinition, command.RebindIntegrationDefinition,
		command.ManagedConfigurationInput{Name: "Synthetic managed definition",
			ContentFormat: "JSON", Content: narrowedSyntheticPackageFixture(t, repository)},
		entity.ManagedConfigurationConsumer{Kind: "INTEGRATION_CONNECTION", Ref: connection.Connection.Ref})
	testIntegrationDefinitionRebindAuthority(t, ctx, repository, service, owner, integrationDefinition, *connection.Connection)
	integrationReader := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "integration-gateway", Operation: "platform.runtime.integration-definition.get",
	}, "integration-gateway")
	integrationBinding, err := service.GetEffectiveManagedConfiguration(ctx, integrationReader, "INTEGRATION_DEFINITION", "INTEGRATION_CONNECTION", connection.Connection.Ref)
	if err != nil || integrationBinding.Revision.Ref != integrationDefinition.ManagedRevision.Ref ||
		integrationBinding.Configuration.Ref != integrationDefinition.ManagedConfiguration.Ref || integrationBinding.ConsumerRef != connection.Connection.Ref {
		t.Fatalf("read pinned integration definition: binding=%#v err=%v", integrationBinding, err)
	}
	if _, err := service.GetEffectiveManagedConfiguration(ctx, integrationReader, "PROMPT_TEMPLATE", "INTEGRATION_CONNECTION", connection.Connection.Ref); !errors.Is(err, domainerrs.ErrInvalid) {
		t.Fatalf("generic managed configuration kind escalation was accepted: %v", err)
	}
	testManagedIntegrationPackageExecution(t, ctx, repository, service, owner, connection.Connection.Ref, integrationDefinition)
	testConfigurationSourceLifecycle(t, ctx, repository, service, owner)
	gitContent := "Git-owned prompt for {{ .project.ref }}."
	gitDigest := sha256.Sum256([]byte(gitContent))
	var gitConfigurationID, gitRevisionID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO control_plane.managed_configuration_sets
		    (ref, organization_id, project_id, kind, name, managed_by, source, source_revision, created_by)
		SELECT 'mcfg_gitprompt01', $1::uuid, project.id, 'PROMPT_TEMPLATE', 'Git prompt', 'GIT',
		       'git://configuration/prompts/git-prompt', '0123456789abcdef', $2::uuid
		FROM control_plane.projects project
		WHERE project.organization_id = $1::uuid AND project.ref = $3
		RETURNING id::text
	`, ownerScope.organizationID, ownerScope.actorID, projectResult.Project.Ref).Scan(&gitConfigurationID); err != nil {
		t.Fatalf("create Git-owned configuration fixture: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO control_plane.managed_configuration_revisions
		    (ref, organization_id, configuration_set_id, revision, state, content_format, content, digest, created_by, validated_at, published_at)
		VALUES ('mrev_gitprompt01', $1::uuid, $2::uuid, 1, 'PUBLISHED', 'TEXT', $3, $4, $5::uuid, clock_timestamp(), clock_timestamp())
		RETURNING id::text
	`, ownerScope.organizationID, gitConfigurationID, gitContent, hex.EncodeToString(gitDigest[:]), ownerScope.actorID).Scan(&gitRevisionID); err != nil {
		t.Fatalf("create Git-owned revision fixture: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE control_plane.managed_configuration_sets SET current_revision_id = $1::uuid WHERE id = $2::uuid`, gitRevisionID, gitConfigurationID); err != nil {
		t.Fatalf("bind Git-owned revision fixture: %v", err)
	}
	gitVersion := int64(1)
	copied, err := service.Execute(ctx, command.Command{Kind: command.CopyGitManagedConfiguration, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-git-copy", ExpectedVersion: &gitVersion},
		Payload:  command.ManagedConfigurationInput{ConfigurationRef: "mcfg_gitprompt01", Name: "Copied Git prompt"}})
	if err != nil || copied.ManagedConfiguration == nil || copied.ManagedConfiguration.ManagedBy != "UI" || copied.ManagedRevision == nil ||
		copied.ManagedRevision.State != "DRAFT" || copied.ManagedRevision.ParentRevisionRef != "mrev_gitprompt01" {
		t.Fatalf("copy Git-owned configuration: result=%#v err=%v", copied, err)
	}
	detached, err := service.Execute(ctx, command.Command{Kind: command.DetachGitManagedConfiguration, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-git-detach", ExpectedVersion: &gitVersion},
		Payload:  command.ManagedConfigurationInput{ConfigurationRef: "mcfg_gitprompt01"}})
	if err != nil || detached.ManagedConfiguration == nil || detached.ManagedConfiguration.ManagedBy != "UI" || detached.ManagedConfiguration.Version != 2 {
		t.Fatalf("detach Git-owned configuration: result=%#v err=%v", detached, err)
	}
	detachedVersion := detached.ManagedConfiguration.Version
	detachedValidated, err := service.Execute(ctx, command.Command{Kind: command.ValidatePromptTemplateDraft, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-detached-validate", ExpectedVersion: &detachedVersion},
		Payload:  command.ManagedConfigurationInput{ConfigurationRef: "mcfg_gitprompt01", RevisionRef: detached.ManagedRevision.Ref}})
	if err != nil || detachedValidated.ManagedRevision == nil || detachedValidated.ManagedRevision.State != "VALID" {
		t.Fatalf("validate detached configuration: %v", err)
	}
	detachedVersion = detachedValidated.ManagedConfiguration.Version
	detachedPublished, err := executePromptPublicationFixture(t, ctx, service, command.Command{Kind: command.PublishPromptTemplateDraft, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-detached-publish", ExpectedVersion: &detachedVersion},
		Payload:  command.ManagedConfigurationInput{ConfigurationRef: "mcfg_gitprompt01", RevisionRef: detached.ManagedRevision.Ref}})
	if err != nil || detachedPublished.ManagedRevision == nil || detachedPublished.ManagedRevision.State != "PUBLISHED" {
		t.Fatalf("publish detached configuration: %v", err)
	}
	detachedVersion = detachedPublished.ManagedConfiguration.Version
	detachedDraft, err := service.Execute(ctx, command.Command{Kind: command.CreatePromptTemplateDraft, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-detached-draft", ExpectedVersion: &detachedVersion},
		Payload: command.ManagedConfigurationInput{ConfigurationRef: "mcfg_gitprompt01", Name: "Git prompt",
			ContentFormat: "TEXT", Content: "Detached prompt for {{ .project.ref }}."}})
	if err != nil || detachedDraft.ManagedRevision == nil || detachedDraft.ManagedRevision.State != "DRAFT" || detachedDraft.ManagedRevision.ParentRevisionRef != detached.ManagedRevision.Ref {
		t.Fatalf("edit detached configuration: result=%#v err=%v", detachedDraft, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE control_plane.managed_configuration_revisions SET content = 'mutated' WHERE ref = $1`, created.ManagedRevision.Ref); err == nil {
		t.Fatal("published managed prompt was mutable")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM control_plane.managed_configuration_revisions WHERE ref = $1`, created.ManagedRevision.Ref); err == nil {
		t.Fatal("published managed prompt was deletable")
	}
	testManagedImpactPagination(t, ctx, service, owner, projectResult.Project.Ref, correctedRebound)
	testCFGLifecycle(t, ctx, repository, service, owner, integrationReader, projectResult.Project.Ref, connection.Connection.Ref, integrationDefinition)
}

// testManagedPromptHistoryRedaction proves that an initially unbound subject is forbidden, then
// grants only project.view in one project and reads its managed prompt metadata. Paginated catalog
// reads must stay in that project, suppress content, avoid duplicate rows and reject a cursor
// under a changed filter. History retains the published pointer while redacting current and
// historical content without prompt.full.view; the fixture creates a role/binding but grants no
// content-read permission.
// testManagedPromptHistoryRedaction проверяет запрет для изначально непривязанного subject, затем
// выдаёт только project.view в одном проекте и читает метаданные managed prompt. Страницы каталога
// должны оставаться в этом проекте, скрывать content, не повторять строки и отклонять cursor с
// изменённым filter. История сохраняет published pointer, скрывая текущее и историческое
// содержимое без prompt.full.view; оснастка создаёт role/binding без права чтения content.
func testManagedPromptHistoryRedaction(
	t *testing.T,
	ctx context.Context,
	repository *Repository,
	service *platformservice.Service,
	owner value.Principal,
	projectRef, configurationRef string,
) {
	t.Helper()
	input := platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000009994", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		ExternalDisplayName: "Prompt history reader", CallerWorkload: "control-api-gateway",
		Operation: "platform.query.managed-configurations.history.list", ProjectRef: projectRef,
	}
	if _, err := repository.ResolveProofAuthority(ctx, input); !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("unbound prompt history reader received authority: %v", err)
	}
	subjects, _, err := service.ListAccessSubjects(ctx, owner, query.Filter{
		Query: input.ExternalDisplayName, Page: query.Page{Size: 20},
	}, "USER")
	if err != nil || len(subjects) != 1 {
		t.Fatalf("resolve prompt history reader subject: subjects=%#v err=%v", subjects, err)
	}
	role, err := service.Execute(ctx, command.Command{Kind: command.CreateAccessRole, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-history-reader-role"}, Payload: command.AccessRoleInput{
			Name: "Prompt metadata reader", PermissionKeys: []string{"project.view"},
			AllowedScopes: []string{"PROJECT"}, ChangeComment: "component prompt history redaction",
		}})
	if err != nil || role.AccessRole == nil {
		t.Fatalf("create prompt history role: role=%#v err=%v", role.AccessRole, err)
	}
	binding, err := service.Execute(ctx, command.Command{Kind: command.CreateAccessBinding, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "managed-history-reader-binding"}, Payload: command.AccessBindingInput{
			SubjectKind: "USER", SubjectRef: subjects[0].Ref, RoleVersionRef: role.AccessRole.CurrentVersion.Ref,
			Scope: entity.AccessScope{Kind: "PROJECT", ProjectRef: projectRef},
		}})
	if err != nil || binding.AccessBinding == nil {
		t.Fatalf("bind prompt history reader: binding=%#v err=%v", binding.AccessBinding, err)
	}
	reader := resolvedTestPrincipal(t, ctx, repository, input, "control-api-gateway")
	filter := query.Filter{Category: "PROMPT_TEMPLATE", Page: query.Page{Size: 1}}
	seenConfigurations := map[string]bool{}
	var catalogTotal int64
	for {
		items, count, next, err := service.ListManagedConfigurations(ctx, reader, filter)
		if err != nil || count < 1 {
			t.Fatalf("managed catalog read: total=%d err=%v", count, err)
		}
		catalogTotal = count
		for _, item := range items {
			if item.ProjectRef != projectRef || seenConfigurations[item.Ref] || item.CurrentRevision != nil && item.CurrentRevision.Content != "" {
				t.Fatal("managed catalog leaked content, another project, or repeated a row")
			}
			seenConfigurations[item.Ref] = true
		}
		if next == "" {
			break
		}
		if next == filter.Page.Token {
			t.Fatal("managed catalog cursor did not advance")
		}
		changed := filter
		changed.ProjectRef, changed.Page.Token = projectRef, next
		if _, _, _, err := service.ListManagedConfigurations(ctx, reader, changed); !errors.Is(err, domainerrs.ErrInvalid) {
			t.Fatalf("managed cursor accepted another filter: %v", err)
		}
		filter.Page.Token = next
	}
	if int64(len(seenConfigurations)) != catalogTotal || !seenConfigurations[configurationRef] {
		t.Fatal("managed catalog total or visibility mismatch")
	}
	configuration, history, total, _, err := service.ListManagedConfigurationHistory(ctx, reader, configurationRef, query.Page{Size: 20})
	if err != nil || total < 1 || len(history) < 1 {
		t.Fatalf("read redacted prompt history: history=%#v total=%d err=%v", history, total, err)
	}
	if configuration.CurrentRevision == nil || configuration.CurrentRevision.State != "PUBLISHED" || configuration.CurrentRevision.Content != "" {
		t.Fatal("metadata-only prompt history lost the published pointer or leaked its content")
	}
	for _, revision := range history {
		if revision.Content != "" {
			t.Fatalf("prompt history content leaked without prompt.full.view: %#v", revision)
		}
	}
}

// testIntegrationDefinitionRebindAuthority creates an organization-scoped manager with
// organization.manage/project.manage but no exact integration.manage permission, after checking
// that the unbound subject is forbidden. Even with an owner-computed impact digest and current
// configuration version, its connection rebind must return NotFound. The component assertion keeps
// broad management authority separate from the specialized integration command.
// testIntegrationDefinitionRebindAuthority создаёт manager с organization scope и
// organization.manage/project.manage, но без точного integration.manage, предварительно проверив
// запрет для непривязанного subject. Даже с impact digest от владельца и текущей version
// конфигурации перепривязка connection должна вернуть NotFound. Компонентная проверка отделяет
// общие управленческие полномочия от специализированной integration command.
func testIntegrationDefinitionRebindAuthority(
	t *testing.T,
	ctx context.Context,
	repository *Repository,
	service *platformservice.Service,
	owner value.Principal,
	definition command.Result,
	connection entity.IntegrationConnection,
) {
	t.Helper()
	input := platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000009995", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		ExternalDisplayName: "Definition scope manager", CallerWorkload: "control-api-gateway",
		Operation: "platform.command.integration-definitions.rebind",
	}
	if _, err := repository.ResolveProofAuthority(ctx, input); !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("unbound definition manager received authority: %v", err)
	}
	subjects, _, err := service.ListAccessSubjects(ctx, owner, query.Filter{
		Query: input.ExternalDisplayName, Page: query.Page{Size: 20},
	}, "USER")
	if err != nil || len(subjects) != 1 {
		t.Fatalf("resolve definition manager subject: subjects=%#v err=%v", subjects, err)
	}
	role, err := service.Execute(ctx, command.Command{Kind: command.CreateAccessRole, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "definition-scope-manager-role"}, Payload: command.AccessRoleInput{
			Name: "Definition scope manager", PermissionKeys: []string{"organization.manage", "project.manage"},
			AllowedScopes: []string{"ORGANIZATION"}, ChangeComment: "component definition rebind authority",
		}})
	if err != nil || role.AccessRole == nil {
		t.Fatalf("create definition scope manager role: role=%#v err=%v", role.AccessRole, err)
	}
	binding, err := service.Execute(ctx, command.Command{Kind: command.CreateAccessBinding, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "definition-scope-manager-binding"}, Payload: command.AccessBindingInput{
			SubjectKind: "USER", SubjectRef: subjects[0].Ref, RoleVersionRef: role.AccessRole.CurrentVersion.Ref,
			Scope: entity.AccessScope{Kind: "ORGANIZATION"},
		}})
	if err != nil || binding.AccessBinding == nil {
		t.Fatalf("bind definition scope manager: binding=%#v err=%v", binding.AccessBinding, err)
	}
	manager := resolvedTestPrincipal(t, ctx, repository, input, "control-api-gateway")
	impact, err := service.GetManagedConfigurationImpact(ctx, owner, definition.ManagedConfiguration.Ref, definition.ManagedRevision.Ref, query.Filter{})
	if err != nil {
		t.Fatalf("read definition impact for authority test: %v", err)
	}
	version := definition.ManagedConfiguration.Version
	_, err = service.Execute(ctx, command.Command{Kind: command.RebindIntegrationDefinition, Principal: manager,
		Mutation: value.Mutation{IdempotencyKey: "definition-scope-manager-rebind", ExpectedVersion: &version},
		Payload: command.ManagedConfigurationInput{ConfigurationRef: definition.ManagedConfiguration.Ref,
			RevisionRef: definition.ManagedRevision.Ref, ImpactDigest: impact.Digest,
			Consumers: []entity.ManagedConfigurationConsumer{{Kind: "INTEGRATION_CONNECTION", Ref: connection.Ref, ExpectedAbsent: true}}},
	})
	if !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("definition rebind without exact integration.manage error = %v", err)
	}
}

// publishAndRebindManagedConfiguration runs caller-selected create/validate/publish commands with
// derived idempotency keys and each returned configuration version, requiring DRAFT, VALID and
// PUBLISHED. For role images it instead asserts legacy rebind rejection and unpromoted-plan
// Conflict and returns the published result. Other kinds use a fresh impact digest and a consumer
// copy initially marked absent; an existing integration binding supplies its exact
// revision/version. The helper returns the rebind result or fails the test, without bypassing
// service authority or promoting an image.
// publishAndRebindManagedConfiguration выполняет выбранные вызывающим create/validate/publish
// commands с производными idempotency keys и каждой полученной version конфигурации, требуя DRAFT,
// VALID и PUBLISHED. Для role images вместо перепривязки проверяет запрет legacy rebind и Conflict
// плана без promotion и возвращает published result. Прочие kinds используют свежий impact digest
// и копию consumer с начальным признаком отсутствия; существующая integration binding задаёт
// точные revision/version. Helper возвращает rebind result либо завершает тест, не обходя
// сервисные полномочия и не выполняя promotion image.
func publishAndRebindManagedConfiguration(
	t *testing.T,
	ctx context.Context,
	service *platformservice.Service,
	principal value.Principal,
	key string,
	createKind, validateKind, publishKind, rebindKind command.Kind,
	input command.ManagedConfigurationInput,
	consumer entity.ManagedConfigurationConsumer,
) command.Result {
	t.Helper()
	consumer.ExpectedAbsent = true
	created, err := service.Execute(ctx, command.Command{Kind: createKind, Principal: principal,
		Mutation: value.Mutation{IdempotencyKey: key + "-create"}, Payload: input})
	if err != nil || created.ManagedConfiguration == nil || created.ManagedRevision == nil || created.ManagedRevision.State != "DRAFT" {
		t.Fatalf("create %s draft: result=%#v err=%v", key, created, err)
	}
	version := created.ManagedConfiguration.Version
	validated, err := service.Execute(ctx, command.Command{Kind: validateKind, Principal: principal,
		Mutation: value.Mutation{IdempotencyKey: key + "-validate", ExpectedVersion: &version},
		Payload: command.ManagedConfigurationInput{ConfigurationRef: created.ManagedConfiguration.Ref,
			RevisionRef: created.ManagedRevision.Ref}})
	if err != nil || validated.ManagedRevision == nil || validated.ManagedRevision.State != "VALID" {
		t.Fatalf("validate %s draft: result=%#v err=%v", key, validated, err)
	}
	version = validated.ManagedConfiguration.Version
	published, err := service.Execute(ctx, command.Command{Kind: publishKind, Principal: principal,
		Mutation: value.Mutation{IdempotencyKey: key + "-publish", ExpectedVersion: &version},
		Payload: command.ManagedConfigurationInput{ConfigurationRef: created.ManagedConfiguration.Ref,
			RevisionRef: created.ManagedRevision.Ref}})
	if err != nil || published.ManagedRevision == nil || published.ManagedRevision.State != "PUBLISHED" {
		t.Fatalf("publish %s draft: result=%#v err=%v", key, published, err)
	}
	if rebindKind == command.RebindRoleImage {
		version = published.ManagedConfiguration.Version
		if _, err = service.Execute(ctx, command.Command{Kind: rebindKind, Principal: principal, Mutation: value.Mutation{IdempotencyKey: key + "-legacy-rebind", ExpectedVersion: &version}, Payload: command.ManagedConfigurationInput{ConfigurationRef: created.ManagedConfiguration.Ref, RevisionRef: created.ManagedRevision.Ref, Consumers: []entity.ManagedConfigurationConsumer{consumer}}}); err == nil {
			t.Fatal("metadata-only role image rebind accepted")
		}
		if _, err = service.Execute(ctx, command.Command{Kind: command.PrepareRoleImageImpactPlan, Principal: principal, Mutation: value.Mutation{IdempotencyKey: key + "-unpromoted-plan", ExpectedVersion: &version}, Payload: command.ManagedConfigurationInput{ConfigurationRef: created.ManagedConfiguration.Ref, RevisionRef: created.ManagedRevision.Ref}}); !errors.Is(err, domainerrs.ErrConflict) {
			t.Fatalf("unpromoted role image plan: %v", err)
		}
		return published
	}
	impact, err := service.GetManagedConfigurationImpact(ctx, principal, created.ManagedConfiguration.Ref, created.ManagedRevision.Ref, query.Filter{})
	if err != nil || impact.Digest == "" {
		t.Fatalf("read %s impact: impact=%#v err=%v", key, impact, err)
	}
	version = published.ManagedConfiguration.Version
	if consumer.Kind == "INTEGRATION_CONNECTION" {
		previous, readErr := service.GetEffectiveManagedConfiguration(ctx, principal, "INTEGRATION_DEFINITION", consumer.Kind, consumer.Ref)
		if readErr == nil {
			consumer.ExpectedAbsent = false
			consumer.RevisionRef = previous.Revision.Ref
			consumer.Version = previous.Version
		} else if !errors.Is(readErr, domainerrs.ErrNotFound) {
			t.Fatal(readErr)
		}
	}
	rebound, err := service.Execute(ctx, command.Command{Kind: rebindKind, Principal: principal,
		Mutation: value.Mutation{IdempotencyKey: key + "-rebind", ExpectedVersion: &version},
		Payload: command.ManagedConfigurationInput{ConfigurationRef: created.ManagedConfiguration.Ref,
			RevisionRef: created.ManagedRevision.Ref, ImpactDigest: impact.Digest,
			Consumers: []entity.ManagedConfigurationConsumer{consumer}}})
	if err != nil || rebound.ManagedConfiguration == nil || rebound.ManagedRevision == nil {
		t.Fatalf("rebind %s consumer: result=%#v err=%v", key, rebound, err)
	}
	return rebound
}

// testStaleRoleRuntimeContractRejectsLaunch creates a project/agent, launches and cancels a
// baseline run, then snapshots durable session/run counts. It temporarily advances the configured
// runtime-contract revision and digest and requires another launch to fail with Conflict without
// increasing either count. A deferred restore reinstates the original role-image configuration;
// successful command creation is not evidence of running a workload.
// testStaleRoleRuntimeContractRejectsLaunch создаёт project/agent, запускает и отменяет baseline
// run, затем сохраняет счётчики sessions/runs. Временно повышает настроенные revision и digest
// runtime contract и требует Conflict при новом launch без увеличения обоих счётчиков. Отложенное
// восстановление возвращает исходную role-image configuration; успешное создание команды не
// доказывает исполнение workload.
func testStaleRoleRuntimeContractRejectsLaunch(
	t *testing.T,
	ctx context.Context,
	repository *Repository,
	pool *pgxpool.Pool,
) {
	t.Helper()
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		ExternalDisplayName: "Runtime contract owner", CallerWorkload: "control-api-gateway",
		Operation: "platform.command.projects.create",
	}, "control-api-gateway")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct runtime contract service: %v", err)
	}
	project, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-contract-project"}, Payload: command.ProjectInput{
			Name: "Runtime contract boundary", Purpose: "Verify stale runtime contract launch rejection", Language: "en",
		}})
	if err != nil || project.Project == nil {
		t.Fatalf("create runtime contract project: project=%#v err=%v", project.Project, err)
	}
	agent := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref, "runtime-contract-agent", "Runtime contract agent")
	baseline, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-contract-current-launch"}, Payload: command.LaunchRunInput{
			ProjectRef: project.Project.Ref, Task: "Verify launch with the current runtime contract.",
			Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref},
		}})
	if err != nil || baseline.Run == nil {
		t.Fatalf("launch with current runtime contract: run=%#v err=%v", baseline.Run, err)
	}
	baselineVersion := baseline.Run.Version
	cancelled, err := service.Execute(ctx, command.Command{Kind: command.CancelRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-contract-current-cancel", ExpectedVersion: &baselineVersion},
		Payload:  command.RunCommandInput{RunRef: baseline.Run.Ref, Reason: "Component fixture cleanup"},
	})
	if err != nil || cancelled.Run == nil || cancelled.Run.State != "CANCELLED" {
		t.Fatalf("cancel current runtime contract fixture: run=%#v err=%v", cancelled.Run, err)
	}
	var sessionsBefore, runsBefore int64
	if err := pool.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM control_plane.sessions session WHERE session.project_id = project.id),
		       (SELECT count(*) FROM control_plane.runs run WHERE run.project_id = project.id)
		FROM control_plane.projects project
		WHERE project.ref = $1
	`, project.Project.Ref).Scan(&sessionsBefore, &runsBefore); err != nil {
		t.Fatalf("read durable launch state before contract upgrade: %v", err)
	}
	original := repository.roleImages
	upgraded := original
	upgraded.RoleRuntimeContractRevision++
	upgraded.RoleRuntimeContractSHA256 = strings.Repeat("e", 64)
	if err := repository.ConfigureRoleImages(upgraded); err != nil {
		t.Fatalf("configure upgraded runtime contract: %v", err)
	}
	defer func() {
		if restoreErr := repository.ConfigureRoleImages(original); restoreErr != nil {
			t.Errorf("restore runtime contract configuration: %v", restoreErr)
		}
	}()
	if _, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-contract-stale-launch"}, Payload: command.LaunchRunInput{
			ProjectRef: project.Project.Ref, Task: "This run must be rejected before durable state is created.",
			Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref},
		}}); !errors.Is(err, domainerrs.ErrConflict) {
		t.Fatalf("stale runtime contract launch error = %v, want conflict", err)
	}
	var sessionsAfter, runsAfter int64
	if err := pool.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM control_plane.sessions session WHERE session.project_id = project.id),
		       (SELECT count(*) FROM control_plane.runs run WHERE run.project_id = project.id)
		FROM control_plane.projects project
		WHERE project.ref = $1
	`, project.Project.Ref).Scan(&sessionsAfter, &runsAfter); err != nil {
		t.Fatalf("read durable launch state after rejected launch: %v", err)
	}
	if sessionsAfter != sessionsBefore || runsAfter != runsBefore {
		t.Fatalf("rejected launch changed durable state: sessions=%d->%d runs=%d->%d",
			sessionsBefore, sessionsAfter, runsBefore, runsAfter)
	}
}

// testSystemAssistantWarmRuntimeProviderFailover arranges a rejected default account and alternate
// catalog-backed provider and proves that broad agent permissions cannot read or publish system
// runtime configuration. Reconcile must atomically close the old session, create one active
// fallback, clear warm evidence and append one exact provider-policy version; two Bootstrap calls
// must preserve rejected credential metadata. READY reports and lifecycle heartbeats keep
// specification identity stable, while dependency changes and content reversion each create a
// fresh revision and reject stale reports. The final conversation must follow eligible provider
// policy. Deferred cleanup restores the configured credential descriptor and default account
// eligibility; SQL/service readbacks and reported READY are component evidence, not a running
// provider or workload.
// testSystemAssistantWarmRuntimeProviderFailover подготавливает rejected default account и
// альтернативный provider с catalog и проверяет, что общие agent permissions не разрешают чтение
// или публикацию system runtime configuration. Reconcile должен атомарно закрыть старую session,
// создать одну активную fallback session, очистить warm evidence и добавить одну точную
// provider-policy version; два Bootstrap должны сохранить метаданные rejected credential. READY
// reports и lifecycle heartbeats сохраняют identity спецификации, а изменение зависимости и
// возврат содержимого каждый создают свежую revision и отклоняют устаревшие reports. Итоговая
// conversation должна следовать допустимой provider policy. Deferred cleanup восстанавливает
// настроенный credential descriptor и eligibility default account; SQL/service readbacks и
// переданный READY являются компонентными наблюдениями без доказательства работы provider или
// workload.
func testSystemAssistantWarmRuntimeProviderFailover(
	t *testing.T,
	ctx context.Context,
	repository *Repository,
	pool *pgxpool.Pool,
) {
	t.Helper()
	originalProviderCredential := repository.providerCredential
	defer func() {
		if restoreErr := repository.ConfigureProviderCredential(originalProviderCredential); restoreErr != nil {
			t.Errorf("restore configured provider credential: %v", restoreErr)
		}
	}()
	if _, err := pool.Exec(ctx, bootstrapComponentInsertWarmFailoverProviderQuery); err != nil {
		t.Fatalf("insert warm failover provider account: %v", err)
	}
	seedObservedCatalogFixture(t, ctx, repository)
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		ExternalDisplayName: "Warm failover owner", CallerWorkload: "control-api-gateway", Operation: "platform.command.projects.create",
	}, "control-api-gateway")
	reconcileWorker := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "runtime-controller", Operation: "platform.runtime.warm.reconcile",
	}, "runtime-controller")
	reportWorker := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "runtime-controller", Operation: "platform.runtime.warm.report",
	}, "runtime-controller")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct warm failover service: %v", err)
	}
	assistant, err := service.GetSystemAssistant(ctx, owner)
	if err != nil {
		t.Fatalf("read system assistant before failover: %v", err)
	}
	configuration, err := service.GetAgentRuntimeConfiguration(ctx, owner, assistant.Ref)
	if err != nil {
		t.Fatalf("read system assistant runtime configuration: %v", err)
	}
	outsiderInput := platformrepo.ProofPrincipalInput{ExternalActorID: "20000000-0000-4000-8000-000000000092", ExternalTenantID: "20000000-0000-4000-8000-000000000002", ExternalDisplayName: "Runtime configuration outsider", CallerWorkload: "control-api-gateway", Operation: "platform.query.agents.runtime-configuration.get"}
	if _, outsiderErr := repository.ResolveProofAuthority(ctx, outsiderInput); !errors.Is(outsiderErr, domainerrs.ErrForbidden) {
		t.Fatalf("outsider runtime authority: %v", outsiderErr)
	}
	subjects, _, err := service.ListAccessSubjects(ctx, owner, query.Filter{Query: outsiderInput.ExternalDisplayName, Page: query.Page{Size: 20}}, "USER")
	if err != nil || len(subjects) != 1 {
		t.Fatalf("outsider subject: %v", err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := repository.resolveAccessSubject(ctx, tx, owner.AuthorityTenant, subjects[0].Ref)
	_ = tx.Rollback(ctx)
	if err != nil {
		t.Fatal(err)
	}
	outsider := owner
	outsider.ActorID = resolved.id
	if _, err := service.GetAgentRuntimeConfiguration(ctx, outsider, assistant.Ref); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("outsider read system configuration: %v", err)
	}
	agentRole, err := service.Execute(ctx, command.Command{Kind: command.CreateAccessRole, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "warm-agent-manager-role"}, Payload: command.AccessRoleInput{
			Name: "Warm agent manager", PermissionKeys: []string{"agent.view", "agent.manage"}, AllowedScopes: []string{"RESOURCE_KIND"}, ChangeComment: "System runtime boundary regression",
		}})
	if err != nil || agentRole.AccessRole == nil {
		t.Fatalf("agent role: %v", err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.CreateAccessBinding, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "warm-agent-manager-binding"}, Payload: command.AccessBindingInput{
			SubjectKind: "USER", SubjectRef: subjects[0].Ref, RoleVersionRef: agentRole.AccessRole.CurrentVersion.Ref,
			Scope: entity.AccessScope{Kind: "RESOURCE_KIND", ResourceKind: "AGENT"},
		}}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.GetAgentRuntimeConfiguration(ctx, outsider, assistant.Ref); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("agent wildcard granted system runtime read: %v", err)
	}
	if _, _, _, err := service.ListConfigOverlayRevisions(ctx, outsider, query.Filter{ResourceRef: assistant.Ref}); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("agent wildcard granted system overlay history: %v", err)
	}
	if _, err := service.GetConfigOverlayRevision(ctx, outsider, assistant.Ref, configuration.PublishedOverlay.Ref); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("agent wildcard granted system overlay preview: %v", err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.PublishAgentRuntimeConfig, Principal: outsider,
		Mutation: value.Mutation{IdempotencyKey: "warm-agent-manager-publish", ExpectedVersion: &configuration.AgentVersion},
		Payload:  command.AgentRuntimeConfigurationInput{AgentRef: assistant.Ref},
	}); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("agent wildcard granted system runtime publication: %v", err)
	}
	initialConfigurationVersion := configuration.Configuration.Version
	var initialConfigurationCount int64
	if err := pool.QueryRow(ctx, `
		SELECT count(*)::bigint
		FROM control_plane.agent_runtime_config_versions config
		JOIN control_plane.agents agent ON agent.id = config.agent_id
		WHERE agent.ref = $1
	`, assistant.Ref).Scan(&initialConfigurationCount); err != nil {
		t.Fatalf("count system assistant runtime configuration revisions: %v", err)
	}
	var currentSessionID, currentSessionRef, currentAccountID, currentAccountRef, fallbackAccountID string
	var configuredProviderCredential ProviderCredentialConfig
	if err := pool.QueryRow(ctx, `
		SELECT session.id::text, session.ref, account.id::text, account.ref,
		       fallback.id::text, credential.secret_name, credential.secret_uid::text,
		       credential.secret_resource_version, credential.content_sha256
		FROM control_plane.assistant_runtime runtime
		JOIN control_plane.sessions session ON session.ref = runtime.system_session_ref
		JOIN control_plane.provider_accounts account ON account.id = session.provider_account_id
		JOIN control_plane.provider_credential_revisions credential
		  ON credential.id = account.current_credential_revision_id
		JOIN control_plane.provider_accounts fallback
		  ON fallback.organization_id = runtime.organization_id
		 AND fallback.ref = 'pacc_component_warm_failover'
		WHERE runtime.organization_id = session.organization_id
		  AND account.stable_key = 'default-opencode-synthetic'
	`).Scan(
		&currentSessionID,
		&currentSessionRef,
		&currentAccountID,
		&currentAccountRef,
		&fallbackAccountID,
		&configuredProviderCredential.SecretName,
		&configuredProviderCredential.SecretUID,
		&configuredProviderCredential.SecretResourceVersion,
		&configuredProviderCredential.ContentSHA256,
	); err != nil {
		t.Fatalf("read initial warm session binding: %v", err)
	}
	if err := repository.ConfigureProviderCredential(configuredProviderCredential); err != nil {
		t.Fatalf("configure current default provider credential: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE control_plane.provider_accounts
		SET state = 'REAUTHORIZATION_REQUIRED', version = version + 1, updated_at = clock_timestamp()
		WHERE id = $1::uuid
	`, currentAccountID); err != nil {
		t.Fatalf("reject current warm provider account: %v", err)
	}
	defer func() {
		if _, restoreErr := pool.Exec(context.WithoutCancel(ctx), `
			UPDATE control_plane.provider_accounts
			SET state = 'AUTHORIZED', enabled = true, version = version + 1, updated_at = clock_timestamp()
			WHERE id = $1::uuid
		`, currentAccountID); restoreErr != nil {
			t.Errorf("restore current warm provider account: %v", restoreErr)
		}
	}()

	const workloadInstance = "runtime-warm-failover"
	failedOver, desired, required, err := service.ReconcileWarmRuntime(ctx, reconcileWorker, workloadInstance)
	if err != nil || !required {
		t.Fatalf("reconcile rejected warm provider: stage=%s required=%v err=%v", domainerrs.WarmRuntimeStage(err), required, err)
	}
	selectedFallback := stringMap(desired, "providerAccountRef")
	if runtimeRevisionMapInt64(desired, "promptRuntimeContractVersion") != 1 {
		t.Fatal("warm prompt provenance missing")
	}
	if _, err := runtimecontract.DecodePromptService(runtimecontract.RunnerInput{
		Instructions: stringMap(desired, "instructions"), PromptServiceTemplateRevision: stringMap(desired, "promptServiceTemplateRevision"),
		PromptServiceTemplateDigest: stringMap(desired, "promptServiceTemplateDigest"), PromptTargetKind: stringMap(desired, "promptTargetKind"),
	}); err != nil {
		t.Fatal("warm producer prompt rejected by runtime consumer")
	}
	if failedOver.WarmSessionRef == currentSessionRef || failedOver.RuntimeState != "RECOVERING" ||
		failedOver.LastHeartbeatAt != nil || selectedFallback == "" || selectedFallback == currentAccountRef || stringMap(desired, "reasoningMode") != "SUPPORTED" || stringMap(desired, "effectiveReasoningEffort") == "" {
		t.Fatalf("warm provider failover readback mismatch: assistant=%#v desired=%#v", failedOver, desired)
	}
	if err := pool.QueryRow(ctx, queryCatalogFixtureAccountID, owner.AuthorityTenant, selectedFallback).Scan(&fallbackAccountID); err != nil {
		t.Fatal(err)
	}
	var reconciledConfigurationVersion, reconciledConfigurationCount int64
	var reconciledPolicyMode string
	var reconciledCandidates []entity.ProviderAccountCandidate
	var rawReconciledCandidates []byte
	if err := pool.QueryRow(ctx, `
		SELECT config.version_number,
		       count(all_config.id)::bigint,
		       policy.mode,
		       policy.account_candidates
		FROM control_plane.agents agent
		JOIN control_plane.agent_runtime_config_versions config ON config.id = agent.current_runtime_config_id
		JOIN control_plane.provider_account_policy_versions policy ON policy.id = config.provider_account_policy_id
		JOIN control_plane.agent_runtime_config_versions all_config ON all_config.agent_id = agent.id
		WHERE agent.ref = $1
		GROUP BY config.version_number, policy.mode, policy.account_candidates
	`, assistant.Ref).Scan(
		&reconciledConfigurationVersion,
		&reconciledConfigurationCount,
		&reconciledPolicyMode,
		&rawReconciledCandidates,
	); err != nil {
		t.Fatalf("read reconciled system assistant provider policy: %v", err)
	}
	if err := decodeStrict(rawReconciledCandidates, &reconciledCandidates); err != nil {
		t.Fatalf("decode reconciled system assistant provider policy: %v", err)
	}
	expectedCandidates := make([]entity.ProviderAccountCandidate, 0, len(reconciledCandidates))
	rows, err := pool.Query(ctx, `
		WITH target AS (
			SELECT runtime.organization_id, config.provider
			FROM control_plane.assistant_runtime runtime
			JOIN control_plane.agents agent ON agent.id = runtime.agent_id
			JOIN control_plane.agent_runtime_config_versions config ON config.id = agent.current_runtime_config_id
			WHERE agent.ref = $1
		), eligible AS (
			SELECT account.ref, COALESCE(auth_attempt.method, 'API_KEY') AS authorization_method
			FROM target
			JOIN control_plane.provider_accounts account
			  ON account.organization_id = target.organization_id
			 AND account.definition_key = target.provider
			LEFT JOIN LATERAL (
				SELECT attempt.method
				FROM control_plane.provider_authorization_attempts attempt
				WHERE attempt.organization_id = account.organization_id
				  AND attempt.provider_account_id = account.id
				  AND attempt.state = 'AUTHORIZED'
				  AND attempt.preparation_state = 'APPLIED'
				ORDER BY attempt.updated_at DESC, attempt.id DESC
				LIMIT 1
			) auth_attempt ON true
			WHERE account.current_credential_revision_id IS NOT NULL
			  AND account.enabled AND account.state = 'AUTHORIZED'
		)
		SELECT candidate.ref
		FROM eligible candidate
		WHERE candidate.authorization_method = 'API_KEY'
		ORDER BY candidate.ref
	`, assistant.Ref)
	if err != nil {
		t.Fatalf("list expected system assistant provider accounts: %v", err)
	}
	for rows.Next() {
		var accountRef string
		if err := rows.Scan(&accountRef); err != nil {
			rows.Close()
			t.Fatalf("scan expected system assistant provider account: %v", err)
		}
		expectedCandidates = append(expectedCandidates, entity.ProviderAccountCandidate{AccountRef: accountRef, Weight: 1})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatalf("read expected system assistant provider accounts: %v", err)
	}
	for index := range expectedCandidates {
		catalog, readErr := service.ListModelCatalog(ctx, owner, "opencode-synthetic", expectedCandidates[index].AccountRef, query.Filter{})
		if readErr != nil {
			t.Fatal(readErr)
		}
		expectedCandidates[index].ProviderDefinitionKey = "opencode-synthetic"
		expectedCandidates[index].CatalogRevision, expectedCandidates[index].CatalogDigest = catalog.Revision, catalog.Digest
		for _, model := range catalog.Models {
			if model.ID == configuration.Configuration.Model {
				expectedCandidates[index].DefaultReasoningEffort = model.DefaultReasoningEffort
				expectedCandidates[index].ModelCapabilityDigest = modelcatalog.CapabilityDigest(
					"opencode-synthetic", expectedCandidates[index].AccountRef, model.ID,
					model.ReasoningEfforts, model.DefaultReasoningEffort, model.IsDefault,
				)
			}
		}
	}
	expectedMode := "LEAST_USED"
	if len(expectedCandidates) == 1 {
		expectedMode = "FIXED"
	}
	if reconciledConfigurationVersion != initialConfigurationVersion+1 ||
		reconciledConfigurationCount != initialConfigurationCount+1 ||
		reconciledPolicyMode != expectedMode ||
		!providerCandidatesEqual(reconciledCandidates, expectedCandidates) {
		t.Fatalf("system assistant provider policy was not reconciled: version=%d count=%d mode=%s candidates=%#v",
			reconciledConfigurationVersion, reconciledConfigurationCount, reconciledPolicyMode, reconciledCandidates)
	}
	var oldState, oldProviderID, currentState, currentProviderID string
	var currentWarmInstance *string
	var currentHeartbeat *time.Time
	var activeSessions int
	if err := pool.QueryRow(ctx, `
		SELECT old_session.state, old_session.provider_account_id::text,
		       current_session.state, current_session.provider_account_id::text,
		       runtime.warm_instance_ref, runtime.last_heartbeat_at,
		       count(*) FILTER (WHERE all_sessions.state = 'ACTIVE')::int
		FROM control_plane.assistant_runtime runtime
		JOIN control_plane.sessions old_session ON old_session.id = $1::uuid
		JOIN control_plane.sessions current_session ON current_session.ref = runtime.system_session_ref
		JOIN control_plane.sessions all_sessions
		  ON all_sessions.organization_id = runtime.organization_id
		 AND all_sessions.ref IN (old_session.ref, current_session.ref)
		WHERE runtime.organization_id = current_session.organization_id
		GROUP BY old_session.state, old_session.provider_account_id,
		         current_session.state, current_session.provider_account_id,
		         runtime.warm_instance_ref, runtime.last_heartbeat_at
	`, currentSessionID).Scan(&oldState, &oldProviderID, &currentState, &currentProviderID,
		&currentWarmInstance, &currentHeartbeat, &activeSessions); err != nil {
		t.Fatalf("read warm provider failover state: %v", err)
	}
	if oldState != "CLOSED" || oldProviderID != currentAccountID || currentState != "ACTIVE" ||
		currentProviderID != fallbackAccountID || currentWarmInstance != nil || currentHeartbeat != nil || activeSessions != 1 {
		t.Fatalf("warm provider failover is not atomic: old=%s/%s current=%s/%s instance=%v heartbeat=%v active=%d",
			oldState, oldProviderID, currentState, currentProviderID, currentWarmInstance, currentHeartbeat, activeSessions)
	}
	rejected, err := readBootstrapProviderRestartState(ctx, pool, currentAccountID)
	if err != nil {
		t.Fatalf("read rejected default provider before bootstrap restart: %v", err)
	}
	if rejected.state != "REAUTHORIZATION_REQUIRED" {
		t.Fatalf("default provider state before bootstrap restart = %q", rejected.state)
	}
	for attempt := 1; attempt <= 2; attempt++ {
		if err := repository.Bootstrap(ctx); err != nil {
			t.Fatalf("bootstrap after warm provider failover attempt %d: %v", attempt, err)
		}
	}
	restarted, err := readBootstrapProviderRestartState(ctx, pool, currentAccountID)
	if err != nil {
		t.Fatalf("read rejected default provider after bootstrap restart: %v", err)
	}
	if restarted.state != rejected.state || restarted.credentialRevisionID != rejected.credentialRevisionID ||
		restarted.accountVersion != rejected.accountVersion || restarted.credentialRevisionCount != rejected.credentialRevisionCount {
		t.Fatalf("bootstrap restart changed rejected default provider: state=%s->%s credential=%s->%s version=%d->%d revisions=%d->%d",
			rejected.state, restarted.state, rejected.credentialRevisionID, restarted.credentialRevisionID,
			rejected.accountVersion, restarted.accountVersion, rejected.credentialRevisionCount, restarted.credentialRevisionCount)
	}
	reported, err := service.ReportWarmRuntime(ctx, reportWorker, command.WarmRuntimeInput{
		WorkloadInstance: workloadInstance, RuntimeRevision: failedOver.DesiredRuntimeRevision, State: "READY",
	})
	if err != nil {
		t.Fatalf("report failed-over warm runtime ready: %v", err)
	}
	stable, stableDesired, stableRequired, err := service.ReconcileWarmRuntime(ctx, reconcileWorker, workloadInstance)
	if err != nil || stableRequired {
		t.Fatalf("reconcile stable warm runtime: assistant=%#v desired=%#v required=%v err=%v",
			stable, stableDesired, stableRequired, err)
	}
	if stable.WarmSessionRef != failedOver.WarmSessionRef || stable.Version != reported.Version {
		t.Fatalf("stable reconcile repeated session migration: failed_over=%#v reported=%#v stable=%#v",
			failedOver, reported, stable)
	}
	// Статус и heartbeat не являются новой immutable спецификацией.
	for _, state := range []string{"STARTING", "RECOVERING", "READY", "BUSY", "READY", "READY"} {
		if _, err := service.ReportWarmRuntime(ctx, reportWorker, command.WarmRuntimeInput{WorkloadInstance: workloadInstance, RuntimeRevision: stable.DesiredRuntimeRevision, State: state}); err != nil {
			t.Fatalf("report stable specification: %v", err)
		}
		_, next, _, err := service.ReconcileWarmRuntime(ctx, reconcileWorker, workloadInstance)
		if err != nil || next["runtimeRevisionRef"] != stableDesired["runtimeRevisionRef"] || next["runtimeRevisionVersion"] != stableDesired["runtimeRevisionVersion"] || next["revisionDigest"] != stableDesired["revisionDigest"] {
			t.Fatal("lifecycle metadata changed warm specification")
		}
	}
	// Изменение зависимости и возврат к прежнему содержимому получают новые refs.
	previous := stableDesired
	for index, instructions := range []string{"synthetic warm specification update", stable.OwnerInstructions} {
		current, err := service.GetSystemAssistant(ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := service.Execute(ctx, command.Command{Kind: command.UpdateAssistantInstructions, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: fmt.Sprintf("warm-specification-%d", index), ExpectedVersion: &current.Version},
			Payload:  command.AssistantInstructionsInput{Instructions: instructions}}); err != nil {
			t.Fatalf("update warm dependency: %v", err)
		}
		changed, next, required, err := service.ReconcileWarmRuntime(ctx, reconcileWorker, workloadInstance)
		if err != nil || !required || next["runtimeRevisionRef"] == previous["runtimeRevisionRef"] || next["runtimeRevisionVersion"].(int64) != previous["runtimeRevisionVersion"].(int64)+1 || next["revisionDigest"] == previous["revisionDigest"] {
			t.Fatal("dependency change retained warm identity")
		}
		if _, err := service.ReportWarmRuntime(ctx, reportWorker, command.WarmRuntimeInput{WorkloadInstance: workloadInstance, RuntimeRevision: stable.DesiredRuntimeRevision, State: "READY"}); !errors.Is(err, domainerrs.ErrConflict) {
			t.Fatal("stale specification report accepted")
		}
		if _, err := service.ReportWarmRuntime(ctx, reportWorker, command.WarmRuntimeInput{WorkloadInstance: workloadInstance, RuntimeRevision: changed.DesiredRuntimeRevision, State: "READY"}); err != nil {
			t.Fatal(err)
		}
		previous = next
	}
	var stableConfigurationCount int64
	if err := pool.QueryRow(ctx, `
		SELECT count(*)::bigint
		FROM control_plane.agent_runtime_config_versions config
		JOIN control_plane.agents agent ON agent.id = config.agent_id
		WHERE agent.ref = $1
	`, assistant.Ref).Scan(&stableConfigurationCount); err != nil {
		t.Fatalf("count stable system assistant runtime configuration revisions: %v", err)
	}
	if stableConfigurationCount != reconciledConfigurationCount {
		t.Fatalf("stable reconcile created a duplicate provider policy revision: before=%d after=%d",
			reconciledConfigurationCount, stableConfigurationCount)
	}
	var systemSessionCount, activeSystemSessionCount int
	if err := pool.QueryRow(ctx, `
		SELECT count(*)::int, count(*) FILTER (WHERE state = 'ACTIVE')::int
		FROM control_plane.sessions
		WHERE ref IN ($1, $2)
	`, currentSessionRef, failedOver.WarmSessionRef).Scan(&systemSessionCount, &activeSystemSessionCount); err != nil {
		t.Fatalf("count system assistant sessions after stable reconcile: %v", err)
	}
	if systemSessionCount != 2 || activeSystemSessionCount != 1 {
		t.Fatalf("stable reconcile changed session cardinality: total=%d active=%d", systemSessionCount, activeSystemSessionCount)
	}
	created, err := service.Execute(ctx, command.Command{Kind: command.CreateAssistantConversation, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "warm-failover-conversation-create"},
		Payload:  command.AssistantConversationInput{AssistantScope: "SYSTEM"}})
	if err != nil || created.Conversation == nil {
		t.Fatalf("create assistant conversation after provider failover: conversation=%#v err=%v", created.Conversation, err)
	}
	var conversationProviderID, conversationProviderRef string
	if err := pool.QueryRow(ctx, `
		SELECT session.provider_account_id::text, account.ref
		FROM control_plane.assistant_conversations conversation
		JOIN control_plane.sessions session ON session.id = conversation.session_id
		JOIN control_plane.provider_accounts account ON account.id = session.provider_account_id
		WHERE conversation.ref = $1
	`, created.Conversation.Ref).Scan(&conversationProviderID, &conversationProviderRef); err != nil {
		t.Fatalf("read assistant conversation provider binding: %v", err)
	}
	conversationProviderAllowed := false
	for _, candidate := range expectedCandidates {
		if candidate.AccountRef == conversationProviderRef {
			conversationProviderAllowed = true
			break
		}
	}
	if !conversationProviderAllowed || conversationProviderID == currentAccountID {
		t.Fatalf("assistant conversation bypassed provider policy: provider_account_id=%s provider_account_ref=%s",
			conversationProviderID, conversationProviderRef)
	}
}

// bootstrapProviderRestartState holds the four comparable metadata observations used to detect
// bootstrap changes to a rejected provider: state, current credential revision identity, account
// version and total revision count. It is a test readback value, not an authorization grant or
// external secret snapshot.
// bootstrapProviderRestartState хранит четыре сравнимых наблюдения метаданных для обнаружения
// изменений rejected provider после bootstrap: state, identity текущей credential revision,
// version account и общее число ревизий. Это тестовое значение readback, а не grant полномочий или
// snapshot внешнего секрета.
type bootstrapProviderRestartState struct {
	state                   string
	credentialRevisionID    string
	accountVersion          int64
	credentialRevisionCount int64
}

// readBootstrapProviderRestartState reads the exact account UUID with the shared component query
// and scans state, current credential UUID, account version and revision count in their original
// order. It returns the possibly partial value and unchanged query/scan error; callers retain
// phase-specific test failures. The supplied context/pool are used directly with no transaction,
// retry, mutation or secret access.
// readBootstrapProviderRestartState читает точный UUID account общим компонентным запросом и
// сканирует state, UUID текущего credential, version account и число ревизий в прежнем порядке.
// Возвращает возможно частичное значение и неизменённую ошибку query/scan; вызывающие сохраняют
// сообщения теста для своей фазы. Переданные context/pool используются напрямую без транзакции,
// retry, записи или чтения секрета.
func readBootstrapProviderRestartState(ctx context.Context, pool *pgxpool.Pool, accountID string) (bootstrapProviderRestartState, error) {
	var observed bootstrapProviderRestartState
	err := pool.QueryRow(ctx, bootstrapComponentProviderRestartReadbackQuery, accountID).Scan(
		&observed.state, &observed.credentialRevisionID, &observed.accountVersion, &observed.credentialRevisionCount,
	)
	return observed, err
}

// testSystemAssistantRuntimeEnvironmentReconciliation leaves a new default system image configured
// and reconciles it twice in explicitly committed transactions with deferred rollback cleanup. It
// resolves the exact persisted image, recomputes environment digests with the default policy and
// requires version two with a parent, exactly two versions, RECOVERING, the digest-derived desired
// revision and cleared warm-instance/heartbeat fields after both calls. These assertions prove
// persisted idempotent reconciliation, not image execution or readiness.
// testSystemAssistantRuntimeEnvironmentReconciliation оставляет настроенным новый default system
// image и дважды выполняет reconciliation в явно фиксируемых транзакциях с отложенным rollback
// cleanup. Разрешает точный сохранённый image, пересчитывает environment digests с default policy
// и после обоих вызовов требует version two с parent, ровно две версии, RECOVERING, desired
// revision из digest и очищенные warm-instance/heartbeat fields. Проверяет сохранённую
// идемпотентную reconciliation без доказательства исполнения image или готовности.
func testSystemAssistantRuntimeEnvironmentReconciliation(t *testing.T, ctx context.Context, repository *Repository, pool *pgxpool.Pool) {
	t.Helper()
	config := repository.roleImages
	config.DefaultImageReference = "registry.invalid/kodex/roles/system@sha256:" + strings.Repeat("e", 64)
	if err := repository.ConfigureRoleImages(config); err != nil {
		t.Fatalf("configure next system runtime image: %v", err)
	}
	reconcile := func() {
		t.Helper()
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatalf("begin system runtime reconciliation: %v", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if err := repository.reconcileSystemAssistantRuntimeEnvironment(ctx, tx); err != nil {
			t.Fatalf("reconcile next system runtime image: %v", err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("commit system runtime reconciliation: %v", err)
		}
	}
	reconcile()
	var image entity.RuntimeEnvironmentImage
	if err := pool.QueryRow(ctx, `
		SELECT artifact.ref, recipe.ref, artifact.recipe_generation,
		       artifact.promoted_reference, artifact.manifest_digest
		FROM control_plane.assistant_runtime runtime
		JOIN control_plane.agent_runtime_environment_bindings binding ON binding.agent_id = runtime.agent_id
		JOIN control_plane.runtime_environment_sets environment ON environment.id = binding.environment_set_id
		JOIN control_plane.runtime_environment_versions version ON version.id = environment.current_version_id
		JOIN control_plane.image_artifacts artifact ON artifact.id = version.role_image_artifact_id
		JOIN control_plane.role_image_recipes recipe ON recipe.id = artifact.recipe_id
		WHERE runtime.stable_key = 'system-assistant'
	`).Scan(&image.ArtifactRef, &image.RecipeRef, &image.RecipeGeneration, &image.Reference, &image.Digest); err != nil {
		t.Fatalf("read exact system runtime image: %v", err)
	}
	policy := runtimecontract.DefaultRuntimeEnvironmentPolicy()
	expectedCoreDigest, expectedDigest, err := runtimeEnvironmentConfigurationDigests(nil, nil, image, nil, policy)
	if err != nil {
		t.Fatalf("compute expected system runtime digest: %v", err)
	}
	assertReadback := func(expectedVersions int) {
		t.Helper()
		var version, versionCount int
		var coreDigest, digest, state, desiredRevision string
		var parentBound, warmInstanceCleared, heartbeatCleared bool
		if err := pool.QueryRow(ctx, bootstrapComponentRuntimeEnvironmentReconcileReadbackQuery).Scan(
			&version, &coreDigest, &digest, &parentBound, &versionCount,
			&state, &desiredRevision, &warmInstanceCleared, &heartbeatCleared,
		); err != nil {
			t.Fatalf("read reconciled system runtime environment: %v", err)
		}
		if version != 2 || coreDigest != expectedCoreDigest || digest != expectedDigest || !parentBound ||
			versionCount != expectedVersions || state != "RECOVERING" ||
			desiredRevision != "system-assistant-runtime-"+expectedDigest || !warmInstanceCleared || !heartbeatCleared {
			t.Fatalf("unexpected reconciled system runtime: version=%d core=%s digest=%s parent=%t versions=%d state=%s desired=%s warmCleared=%t heartbeatCleared=%t",
				version, coreDigest, digest, parentBound, versionCount, state, desiredRevision, warmInstanceCleared, heartbeatCleared)
		}
	}
	assertReadback(2)
	reconcile()
	assertReadback(2)
}

// testProviderAccountApplicationAccess checks owner collection/create/revoke action visibility,
// creates a pending-authorization account and resolves allowed account-view access. An initially
// unbound second subject is forbidden; after a resource-kind provider.account.view binding it sees
// the same collection and OPEN-only actions in list/detail, with no collection creation action.
// This fixture checks read/action projections and owner creation, not an attempted unauthorized
// mutation or provider authentication.
// testProviderAccountApplicationAccess проверяет видимость owner collection/create/revoke actions,
// создаёт account в ожидании авторизации и разрешает account-view access. Второй изначально
// непривязанный subject получает запрет; после binding provider.account.view по resource kind
// видит ту же коллекцию и только OPEN в list/detail без действия создания в коллекции. Оснастка
// проверяет чтение, проекции действий и создание владельцем, но не попытку запрещённой записи или
// аутентификацию provider.
func testProviderAccountApplicationAccess(t *testing.T, ctx context.Context, repository *Repository) {
	t.Helper()
	ownerInput := platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		ExternalDisplayName: "Provider account owner", CallerWorkload: "control-api-gateway",
		Operation: "platform.query.provider-accounts.list",
	}
	owner := resolvedTestPrincipal(t, ctx, repository, ownerInput, "control-api-gateway")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct provider account access service: %v", err)
	}
	ownerItems, _, ownerActions, err := service.ListProviderAccounts(ctx, owner, query.Filter{Page: query.Page{Size: 20}})
	if err != nil || len(ownerItems) == 0 || !reflect.DeepEqual(ownerActions, []string{"CREATE_CONNECTION"}) ||
		!contains(ownerItems[0].NextActions, "REVOKE") {
		t.Fatalf("owner provider account actions: items=%#v actions=%v err=%v", ownerItems, ownerActions, err)
	}
	created, err := service.Execute(ctx, command.Command{
		Kind: command.CreateProviderAccount, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "provider-account-owner-create"},
		Payload: command.ProviderAccountInput{
			DefinitionKey: "opencode-synthetic", Name: "Provider account owner API key",
		},
	})
	if err != nil || created.ProviderAccount == nil || created.ProviderAccount.State != "PENDING_AUTHORIZATION" {
		t.Fatalf("owner create provider account: account=%#v err=%v", created.ProviderAccount, err)
	}
	ownerItems, _, _, err = service.ListProviderAccounts(ctx, owner, query.Filter{Page: query.Page{Size: 20}})
	if err != nil {
		t.Fatalf("list provider accounts after owner create: %v", err)
	}
	providerAccess, err := service.QueryEffectiveAccess(ctx, owner, "", entity.AccessScope{
		Kind: "RESOURCE_INSTANCE", ResourceKind: "PROVIDER_ACCOUNT", ResourceRef: ownerItems[0].Ref,
	}, []string{"provider.account.view"}, time.Time{})
	if err != nil || len(providerAccess.Decisions) != 1 || !providerAccess.Decisions[0].Allowed {
		t.Fatalf("resolve provider account effective access: access=%#v err=%v", providerAccess, err)
	}

	candidateInput := platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000009993", ExternalTenantID: ownerInput.ExternalTenantID,
		ExternalDisplayName: "Provider account viewer", CallerWorkload: "control-api-gateway",
		Operation: "platform.query.provider-accounts.list",
	}
	if _, resolveErr := repository.ResolveProofAuthority(ctx, candidateInput); !errors.Is(resolveErr, domainerrs.ErrForbidden) {
		t.Fatalf("unbound provider account viewer received authority: %v", resolveErr)
	}
	subjects, _, err := service.ListAccessSubjects(ctx, owner, query.Filter{
		Query: candidateInput.ExternalDisplayName, Page: query.Page{Size: 20},
	}, "USER")
	if err != nil || len(subjects) != 1 {
		t.Fatalf("list provider account viewer subject: subjects=%#v err=%v", subjects, err)
	}
	roleResult, err := service.Execute(ctx, command.Command{Kind: command.CreateAccessRole, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "provider-account-viewer-role"}, Payload: command.AccessRoleInput{
			Name: "Provider account viewer", PermissionKeys: []string{"provider.account.view"},
			AllowedScopes: []string{"RESOURCE_KIND"}, ChangeComment: "component provider account RBAC scenario",
		}})
	if err != nil || roleResult.AccessRole == nil {
		t.Fatalf("create provider account viewer role: role=%#v err=%v", roleResult.AccessRole, err)
	}
	bindingResult, err := service.Execute(ctx, command.Command{Kind: command.CreateAccessBinding, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "provider-account-viewer-binding"}, Payload: command.AccessBindingInput{
			SubjectKind: "USER", SubjectRef: subjects[0].Ref, RoleVersionRef: roleResult.AccessRole.CurrentVersion.Ref,
			Scope: entity.AccessScope{Kind: "RESOURCE_KIND", ResourceKind: "PROVIDER_ACCOUNT"},
		}})
	if err != nil || bindingResult.AccessBinding == nil {
		t.Fatalf("bind provider account viewer: binding=%#v err=%v", bindingResult.AccessBinding, err)
	}
	viewer := resolvedTestPrincipal(t, ctx, repository, candidateInput, "control-api-gateway")
	viewerItems, _, viewerActions, err := service.ListProviderAccounts(ctx, viewer, query.Filter{Page: query.Page{Size: 20}})
	if err != nil || len(viewerItems) != len(ownerItems) || len(viewerActions) != 0 {
		t.Fatalf("viewer provider account collection: items=%#v actions=%v err=%v", viewerItems, viewerActions, err)
	}
	for _, item := range viewerItems {
		if !reflect.DeepEqual(item.NextActions, []string{"OPEN"}) {
			t.Fatalf("viewer provider account %q actions=%v, want [OPEN]", item.Ref, item.NextActions)
		}
	}
	viewerItem, err := service.GetProviderAccount(ctx, viewer, viewerItems[0].Ref)
	if err != nil || !reflect.DeepEqual(viewerItem.NextActions, []string{"OPEN"}) {
		t.Fatalf("viewer provider account detail: item=%#v err=%v", viewerItem, err)
	}
}

// testRuntimeConfigurationPublish seeds a secondary provider/catalog and checks that a new agent
// uses the active promoted SHIPPED base with exact readonly provenance and rejects recipe mutation
// actions. It validates the two-account policy, rejects missing/forged/provider-mismatched catalog
// inputs and stale pins with their distinct errors, then publishes valid candidates with
// configuration/agent version increments. An unsupported reasoning-effort overlay must produce one
// versioned safe location diagnostic, remain INVALID and fail publication with Conflict. All
// effects are component metadata; no provider, build or runtime is contacted.
// testRuntimeConfigurationPublish подготавливает secondary provider/catalog и проверяет у нового
// агента активную promoted SHIPPED base с точным readonly provenance и запретом recipe mutation
// actions. Проверяет policy двух accounts, отклоняет отсутствующие, самоназначенные, чужие
// provider catalog inputs и устаревшие pins с разными ошибками, затем публикует допустимые
// candidates с увеличением configuration/agent versions. Overlay с неподдерживаемым reasoning
// effort должен дать одну безопасную versioned diagnostic с позицией, остаться INVALID и получить
// Conflict при публикации. Эффекты ограничены компонентными метаданными; обращений к provider,
// build или runtime нет.
func testRuntimeConfigurationPublish(t *testing.T, ctx context.Context, repository *Repository) {
	t.Helper()
	if _, err := repository.pool.Exec(ctx, bootstrapComponentInsertSecondaryProviderQuery); err != nil {
		t.Fatalf("insert secondary provider account: %v", err)
	}
	seedObservedCatalogFixture(t, ctx, repository)
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		ExternalDisplayName: "Runtime configuration owner", CallerWorkload: "control-api-gateway", Operation: "platform.command.projects.create",
	}, "control-api-gateway")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct runtime configuration service: %v", err)
	}
	createdProject, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-configuration-project-create"},
		Payload:  command.ProjectInput{Name: "Runtime configuration project", Language: "en"}})
	if err != nil || createdProject.Project == nil {
		t.Fatalf("create runtime configuration project: project=%#v err=%v", createdProject.Project, err)
	}
	agent := createLifecycleAgent(t, ctx, service, owner, createdProject.Project.Ref,
		"runtime-configuration-agent-create", "Runtime configuration specialist")
	roleImagePrincipal, err := repository.ResolvePrincipal(ctx, owner)
	if err != nil {
		t.Fatalf("resolve role image principal: %v", err)
	}
	recipes, _, total, err := repository.List(ctx, roleImagePrincipal, roleimagerepo.Filter{
		ProjectRef: createdProject.Project.Ref,
		Page:       query.Page{Size: 20},
	})
	if err != nil || total != 1 || len(recipes) != 1 || recipes[0].ActiveImageArtifactRef == "" ||
		recipes[0].PromotedImageReference != repository.roleImages.DefaultImageReference {
		t.Fatalf("bootstrap role image is not active and promoted: recipes=%#v err=%v", recipes, err)
	}
	if recipes[0].ManagedLineage == nil || recipes[0].ManagedLineage.ManagedBy != "SHIPPED" || recipes[0].ManagedLineage.SourceRevision != repository.roleImages.DefaultImageDigest || !sameStrings(recipes[0].NextActions, []string{"OPEN", "COPY"}) {
		t.Fatal("system base did not expose exact readonly shipped provenance")
	}
	for _, action := range []string{"UPDATE", "ARCHIVE", "RESTORE", "REQUEST_BUILD"} {
		version := int64(recipes[0].Version)
		_, err := repository.Manage(ctx, roleimagerepo.ManageInput{Principal: roleImagePrincipal, Action: action, RecipeRef: recipes[0].Ref, ProjectRef: recipes[0].ProjectRef, Name: recipes[0].Name, Recipe: recipes[0].Input,
			Mutation: roleImageTestMutation("bootstrap-shipped-deny-"+action, action, &version)})
		if !errors.Is(err, domainerrs.ErrConflict) {
			t.Fatalf("shipped recipe mutation %s was accepted: %v", action, err)
		}
	}
	current, err := service.GetAgentRuntimeConfiguration(ctx, owner, agent.Ref)
	if err != nil {
		t.Fatalf("read initial runtime configuration: %v", err)
	}
	if current.Configuration.ProviderPolicy.Mode != "LEAST_USED" ||
		len(current.Configuration.ProviderPolicy.AccountCandidates) != 2 {
		t.Fatalf("bootstrap runtime policy does not contain the authorized provider pool: %#v",
			current.Configuration.ProviderPolicy)
	}
	expectedVersion := current.AgentVersion
	inputCandidates := append([]entity.ProviderAccountCandidate{}, current.Configuration.ProviderPolicy.AccountCandidates...)
	for index := range inputCandidates {
		inputCandidates[index].DefaultReasoningEffort = ""
		inputCandidates[index].ModelCapabilityDigest = ""
	}
	for name, mutate := range map[string]func(*entity.ProviderAccountCandidate){
		"missing-pin": func(candidate *entity.ProviderAccountCandidate) {
			candidate.CatalogRevision = ""
			candidate.CatalogDigest = ""
		},
		"stale-pin": func(candidate *entity.ProviderAccountCandidate) {
			candidate.CatalogDigest = strings.Repeat("f", 64)
			candidate.CatalogRevision = "mcat_" + candidate.CatalogDigest
		},
		"self-issued-default": func(candidate *entity.ProviderAccountCandidate) { candidate.DefaultReasoningEffort = "high" },
		"other-provider":      func(candidate *entity.ProviderAccountCandidate) { candidate.ProviderDefinitionKey = "other-provider" },
	} {
		candidates := append([]entity.ProviderAccountCandidate{}, inputCandidates...)
		mutate(&candidates[0])
		_, failure := service.Execute(ctx, command.Command{Kind: command.PublishAgentRuntimeConfig, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: "runtime-configuration-" + name, ExpectedVersion: &expectedVersion},
			Payload:  command.AgentRuntimeConfigurationInput{AgentRef: agent.Ref, RuntimeProfileRef: current.Configuration.RuntimeProfileRef, Model: current.Configuration.Model, ProviderPolicyMode: current.Configuration.ProviderPolicy.Mode, ProviderAccounts: candidates},
		})
		if name == "stale-pin" && !errors.Is(failure, domainerrs.ErrVersionMismatch) || name != "stale-pin" && !errors.Is(failure, domainerrs.ErrInvalid) {
			t.Fatalf("catalog mutation %s: %v", name, failure)
		}
	}
	result, err := service.Execute(ctx, command.Command{Kind: command.PublishAgentRuntimeConfig, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-configuration-publish", ExpectedVersion: &expectedVersion},
		Payload: command.AgentRuntimeConfigurationInput{
			AgentRef: agent.Ref, RuntimeProfileRef: current.Configuration.RuntimeProfileRef,
			Model: current.Configuration.Model, ProviderPolicyMode: current.Configuration.ProviderPolicy.Mode,
			ProviderAccounts: inputCandidates,
		}})
	if err != nil || result.RuntimeConfiguration == nil {
		t.Fatalf("publish runtime configuration: configuration=%#v err=%v", result.RuntimeConfiguration, err)
	}
	if result.RuntimeConfiguration.Configuration.Version != current.Configuration.Version+1 ||
		result.RuntimeConfiguration.AgentVersion != current.AgentVersion+1 ||
		result.RuntimeConfiguration.Configuration.Provider != current.Configuration.Provider {
		t.Fatalf("published runtime configuration readback mismatch: before=%#v after=%#v",
			current, *result.RuntimeConfiguration)
	}
	expectedVersion = result.RuntimeConfiguration.AgentVersion
	draft, err := service.Execute(ctx, command.Command{Kind: command.CreateConfigOverlayDraft, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-overlay-unsupported-effort", ExpectedVersion: &expectedVersion},
		Payload:  command.ConfigOverlayInput{AgentRef: agent.Ref, Content: "model_reasoning_effort = \"adaptive\"\n"},
	})
	if err != nil || draft.RuntimeConfiguration == nil || draft.RuntimeConfiguration.DraftOverlay == nil {
		t.Fatalf("create overlay: %v", err)
	}
	expectedVersion = draft.RuntimeConfiguration.AgentVersion
	validated, err := service.Execute(ctx, command.Command{Kind: command.ValidateConfigOverlayDraft, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-overlay-validate-unsupported", ExpectedVersion: &expectedVersion},
		Payload:  command.ConfigOverlayInput{AgentRef: agent.Ref},
	})
	if err != nil || validated.RuntimeConfiguration == nil || validated.RuntimeConfiguration.DraftOverlay == nil {
		t.Fatalf("validate overlay: %v", err)
	}
	invalid := validated.RuntimeConfiguration.DraftOverlay
	if invalid.State != "INVALID" || len(invalid.Diagnostics) != 1 || invalid.Diagnostics[0].Code != "CONFIG_OVERLAY_EFFORT_UNSUPPORTED" || invalid.Diagnostics[0].Key != "model_reasoning_effort" || invalid.Diagnostics[0].Line != 1 || invalid.Diagnostics[0].Column < 1 || invalid.SchemaRevision == "" || invalid.SchemaDigest == "" {
		t.Fatalf("safe versioned diagnostic missing: %+v", invalid)
	}
	expectedVersion = validated.RuntimeConfiguration.AgentVersion
	if _, err := service.Execute(ctx, command.Command{Kind: command.PublishConfigOverlayDraft, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-overlay-publish-unsupported", ExpectedVersion: &expectedVersion},
		Payload:  command.ConfigOverlayInput{AgentRef: agent.Ref},
	}); !errors.Is(err, domainerrs.ErrConflict) {
		t.Fatalf("unsupported overlay published: %v", err)
	}
}

// testSessionProviderAffinityAfterPolicyMutation pins a launched session to its primary account,
// changes current policy to a secondary account and requires claims/runtime revisions to retain
// the session account. It checks server-owned effort, instruction/materialization provenance,
// workspace policy, exact run/session previews and revision predecessors, delegating related
// resumability/proof checks. Credential refresh requires a fresh observed catalog; revocation
// yields no fallback claim, restoration without observation closes the continuation, and retry
// after observation retains affinity. Changed model defaults require explicit republication,
// non-reasoning models get no invented effort and a secondary-only model cannot switch the session
// account. Fixture cleanup restores account eligibility and final policy/catalog; no real provider
// execution occurs.
// testSessionProviderAffinityAfterPolicyMutation закрепляет запущенную session за primary account,
// меняет текущую policy на secondary account и требует сохранить session account в claims/runtime
// revisions. Проверяет серверный effort, происхождение instructions/materialization, workspace
// policy, точные run/session previews и предшествующие revisions, делегируя связанные проверки
// resumability/proof. Credential refresh требует свежего observed catalog; отзыв не даёт fallback
// claim, восстановление без observation закрывает continuation, а retry после observation
// сохраняет привязку. Изменённые model defaults требуют явной перепубликации, non-reasoning model
// не получает выдуманный effort, secondary-only model не может переключить session account.
// Cleanup оснастки восстанавливает eligibility account и итоговые policy/catalog; реального
// исполнения provider нет.
func testSessionProviderAffinityAfterPolicyMutation(
	t *testing.T,
	ctx context.Context,
	repository *Repository,
	pool *pgxpool.Pool,
) {
	t.Helper()
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		ExternalDisplayName: "Provider affinity owner", CallerWorkload: "control-api-gateway", Operation: "platform.runs.launch",
	}, "control-api-gateway")
	owner.CredentialAuthenticatedAt = time.Now().UTC()
	owner.CredentialACR = "urn:kodex:acr:interactive"
	owner.CredentialAMR = []string{"pwd"}
	worker := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.claim",
	}, "runtime-controller")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct provider affinity service: %v", err)
	}

	var primaryAccountID, primaryAccountRef, primaryCredentialID, secondaryAccountRef string
	if err := pool.QueryRow(ctx, `
		SELECT primary_account.id::text, primary_account.ref,
		       primary_account.current_credential_revision_id::text, secondary_account.ref
		FROM control_plane.provider_accounts primary_account
		JOIN control_plane.provider_accounts secondary_account
		  ON secondary_account.organization_id = primary_account.organization_id
		 AND secondary_account.stable_key = 'component-secondary'
		WHERE primary_account.stable_key = 'default-opencode-synthetic'
	`).Scan(&primaryAccountID, &primaryAccountRef, &primaryCredentialID, &secondaryAccountRef); err != nil {
		t.Fatalf("read provider affinity accounts: %v", err)
	}

	project, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "provider-affinity-project"}, Payload: command.ProjectInput{
			Name: "Provider affinity", Purpose: "Verify immutable Session account affinity", Language: "en",
		}})
	if err != nil || project.Project == nil {
		t.Fatalf("create provider affinity project: project=%#v err=%v", project.Project, err)
	}
	agent := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref,
		"provider-affinity-agent", "Provider affinity specialist")

	publishFixedPolicy := func(key, accountRef string, selectedModel ...string) {
		t.Helper()
		current, readErr := service.GetAgentRuntimeConfiguration(ctx, owner, agent.Ref)
		if readErr != nil {
			t.Fatalf("read provider affinity runtime configuration: %v", readErr)
		}
		catalog, catalogErr := service.ListModelCatalog(ctx, owner, current.Configuration.Provider, accountRef, query.Filter{})
		if catalogErr != nil {
			t.Fatalf("read provider affinity catalog: %v", catalogErr)
		}
		expectedVersion := current.AgentVersion
		model := current.Configuration.Model
		if len(selectedModel) != 0 {
			model = selectedModel[0]
		}
		published, publishErr := service.Execute(ctx, command.Command{Kind: command.PublishAgentRuntimeConfig, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: key, ExpectedVersion: &expectedVersion},
			Payload: command.AgentRuntimeConfigurationInput{
				AgentRef: agent.Ref, RuntimeProfileRef: current.Configuration.RuntimeProfileRef,
				Model: model, ProviderPolicyMode: "FIXED",
				ProviderAccounts: []entity.ProviderAccountCandidate{{AccountRef: accountRef, Weight: 1, ProviderDefinitionKey: current.Configuration.Provider, CatalogRevision: catalog.Revision, CatalogDigest: catalog.Digest}},
			}})
		if publishErr != nil || published.RuntimeConfiguration == nil {
			t.Fatalf("publish fixed provider policy for %s: configuration=%#v err=%v",
				accountRef, published.RuntimeConfiguration, publishErr)
		}
	}

	publishFixedPolicy("provider-affinity-policy-primary", primaryAccountRef)
	launched, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "provider-affinity-launch"}, Payload: command.LaunchRunInput{
			ProjectRef: project.Project.Ref, Title: "Provider affinity run",
			Task: "Verify immutable provider account affinity.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref},
		}})
	if err != nil || launched.Run == nil {
		t.Fatalf("launch provider affinity run: run=%#v err=%v", launched.Run, err)
	}
	publishFixedPolicy("provider-affinity-policy-secondary", secondaryAccountRef)
	testResumableSessionCatalog(t, ctx, service, owner, *launched.Run, false)

	claimed, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "provider-affinity-claim"},
		Payload:  command.LeaseInput{WorkloadInstance: "runtime-provider-affinity", Limit: 1}})
	if err != nil || len(claimed.RuntimeItems) != 1 ||
		stringMap(claimed.RuntimeItems[0], "runRef") != launched.Run.Ref ||
		stringMap(claimed.RuntimeItems[0], "providerAccountRef") != primaryAccountRef {
		t.Fatalf("claim switched Session provider after policy mutation: claims=%#v err=%v", claimed.RuntimeItems, err)
	}
	lease := claimed.RuntimeItems[0]
	if stringMap(lease, "effectiveReasoningEffort") != "high" || stringMap(lease, "reasoningMode") != "SUPPORTED" {
		t.Fatal("materialization lost server-owned model effort")
	}
	resolvedInstructionsDigest := sha256.Sum256([]byte(stringMap(lease, "instructions")))
	var persistedInstructionDigest, sourceInstructionDigest string
	if err := pool.QueryRow(ctx, `
		SELECT revision.instruction_digest, instruction.digest
		FROM control_plane.runtime_revisions revision
		JOIN control_plane.instruction_versions instruction
		  ON instruction.ref = revision.instruction_ref
		WHERE revision.ref = $1
	`, stringMap(lease, "runtimeRevisionRef")).Scan(
		&persistedInstructionDigest, &sourceInstructionDigest,
	); err != nil {
		t.Fatalf("read runtime instruction provenance: %v", err)
	}
	if resolved := hex.EncodeToString(resolvedInstructionsDigest[:]); stringMap(lease, "instructionDigest") != resolved ||
		persistedInstructionDigest != resolved ||
		stringMap(lease, "promptTemplateDigest") != sourceInstructionDigest {
		t.Fatal("runtime instruction source or materialization digest diverged")
	}
	testClaimedRuntimeMaterializationProof(t, ctx, repository, lease, "runtime-provider-affinity", true)
	workspacePolicy, ok := lease["workspacePolicy"].(entity.RuntimeWorkspacePolicy)
	if !ok || !reflect.DeepEqual(workspacePolicy, runtimeWorkspacePolicy()) {
		t.Fatalf("claim does not carry a bounded workspace policy: %#v", lease["workspacePolicy"])
	}
	promptSnapshot, ok := lease["promptSnapshot"].(entity.PromptMaterializationSnapshot)
	if !ok || promptSnapshot.Variables["agent.name"] != agent.Name || promptSnapshot.Variables["project.name"] != project.Project.Name {
		t.Fatalf("claim does not carry server-owned contextual names: %#v", lease["promptSnapshot"])
	}
	testTemplateVariableContext(t, ctx, repository, service, owner, agent.ProjectRef, agent.Ref, stringMap(lease, "runtimeRevisionRef"))
	preview, err := service.PreviewPromptTemplate(ctx, owner, "", "RUN", launched.Run.Ref, true)
	if err != nil || preview.Digest != stringMap(lease, "promptMaterializationDigest") ||
		preview.Prompt != stringMap(lease, "instructions") || strings.Contains(preview.SafePrompt, "immutable provider account affinity") {
		t.Fatalf("run prompt preview diverged from pinned snapshot: preview=%#v err=%v", preview, err)
	}
	sessionPreview, err := service.PreviewPromptTemplate(ctx, owner, "", "SESSION", launched.Run.SessionRef, false)
	if err != nil || sessionPreview.Digest != preview.Digest || sessionPreview.Prompt != preview.Prompt {
		t.Fatalf("session prompt preview diverged from pinned snapshot: preview=%#v err=%v", sessionPreview, err)
	}
	var sessionAccountID, revisionAccountID string
	if err := pool.QueryRow(ctx, `
		SELECT session.provider_account_id::text, revision.provider_account_id::text
		FROM control_plane.runtime_revisions revision
		JOIN control_plane.sessions session ON session.id = revision.session_id
		WHERE revision.ref = $1
	`, stringMap(lease, "runtimeRevisionRef")).Scan(&sessionAccountID, &revisionAccountID); err != nil {
		t.Fatalf("read provider affinity RuntimeRevision: %v", err)
	}
	if sessionAccountID != primaryAccountID || revisionAccountID != primaryAccountID {
		t.Fatalf("RuntimeRevision account differs from Session: session=%s revision=%s want=%s",
			sessionAccountID, revisionAccountID, primaryAccountID)
	}
	refresh := command.ProviderCredentialRefreshInput{
		LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: lease["generation"].(int64),
		PreviousCredentialRevisionRef: stringMap(lease, "providerCredentialRevisionRef"), PreviousContentSHA256: stringMap(lease, "providerCredentialSHA256"),
		SecretName: "runtime-provider-affinity-refreshed", SecretUID: "50000000-0000-4000-8000-000000000091", SecretResourceVersion: "affinity-refresh-1", ContentSHA256: strings.Repeat("9", 64),
	}
	refreshed, err := service.Execute(ctx, command.Command{Kind: command.CommitProviderCredentialRefresh, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "provider-affinity-managed-refresh"}, Payload: refresh,
	})
	if err != nil || stringMap(refreshed.Runtime, "providerCredentialRevisionRef") == "" {
		t.Fatalf("managed refresh: %v", err)
	}
	if err := pool.QueryRow(ctx, queryCatalogFixtureCredentialID, stringMap(refreshed.Runtime, "providerCredentialRevisionRef")).Scan(&primaryCredentialID); err != nil {
		t.Fatal(err)
	}
	completed := completeClaimedExecution(t, ctx, service, worker, lease, "provider-affinity-first", false)
	testClaimedRuntimeMaterializationProof(t, ctx, repository, lease, "runtime-provider-affinity", false)
	if completed.Run == nil || completed.Run.State != "SUCCEEDED" {
		t.Fatalf("complete provider affinity run: run=%#v", completed.Run)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.AddSessionTurn, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "provider-affinity-refresh-without-observation"},
		Payload:  command.SessionTurnInput{SessionRef: launched.Run.SessionRef, RunRef: launched.Run.Ref, Task: "Continue after managed refresh."},
	}); !errors.Is(err, domainerrs.ErrConflict) {
		t.Fatalf("managed refresh reused stale observation: %v", err)
	}
	seedObservedCatalogFixture(t, ctx, repository)
	testResumableSessionCatalog(t, ctx, service, owner, *launched.Run, true)
	testResumableTargetChange(t, ctx, repository, service, owner, *launched.Run)
	resumableReader := testResumableSessionAuthority(t, ctx, repository, service, owner, *launched.Run)
	testResumableSessionPagination(t, ctx, repository, service, owner, worker, resumableReader, *launched.Run)

	continued, err := service.Execute(ctx, command.Command{Kind: command.AddSessionTurn, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "provider-affinity-continuation"}, Payload: command.SessionTurnInput{
			SessionRef: launched.Run.SessionRef, RunRef: launched.Run.Ref,
			Task: "Verify revoked Session account fails closed without provider fallback.",
		}})
	if err != nil || continued.Run == nil {
		t.Fatalf("continue provider affinity Session: run=%#v err=%v", continued.Run, err)
	}
	work, total, _, err := service.ListLogicalWorks(ctx, owner, query.Filter{ProjectRef: project.Project.Ref, ResourceRef: launched.Run.Ref})
	if err != nil || total != 1 || len(work) != 1 || work[0].LatestRunRef != continued.Run.Ref ||
		len(work[0].ExecutionRootRefs) != 2 || len(work[0].Sessions) != 1 || work[0].Sessions[0].SessionRef != launched.Run.SessionRef ||
		work[0].Sessions[0].RunRef != continued.Run.Ref {
		t.Fatalf("cross-root CONTINUES did not preserve logical work and session: total=%d err=%v", total, err)
	}
	_, totalBeforeRetry, _, err := service.ListLogicalWorks(ctx, owner, query.Filter{ProjectRef: project.Project.Ref})
	if err != nil {
		t.Fatal(err)
	}
	testResumableSessionCatalog(t, ctx, service, owner, *launched.Run, false)

	restored := false
	defer func() {
		if restored {
			return
		}
		if _, restoreErr := pool.Exec(context.WithoutCancel(ctx), `
			UPDATE control_plane.provider_accounts
			SET state = 'AUTHORIZED', enabled = true, current_credential_revision_id = $2::uuid,
			    version = version + 1, updated_at = clock_timestamp()
			WHERE id = $1::uuid
		`, primaryAccountID, primaryCredentialID); restoreErr != nil {
			t.Errorf("restore provider affinity account: %v", restoreErr)
		}
	}()
	if _, err := pool.Exec(ctx, `
		UPDATE control_plane.provider_accounts
		SET state = 'REVOKED', enabled = false, current_credential_revision_id = NULL,
		    version = version + 1, updated_at = clock_timestamp()
		WHERE id = $1::uuid
	`, primaryAccountID); err != nil {
		t.Fatalf("revoke provider affinity account: %v", err)
	}

	blocked, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "provider-affinity-claim-revoked"},
		Payload:  command.LeaseInput{WorkloadInstance: "runtime-provider-affinity-revoked", Limit: 1}})
	if err != nil || len(blocked.RuntimeItems) != 0 {
		t.Fatalf("revoked Session account switched to current policy fallback: claims=%#v err=%v", blocked.RuntimeItems, err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE control_plane.provider_accounts
		SET state = 'AUTHORIZED', enabled = true, current_credential_revision_id = $2::uuid,
		    version = version + 1, updated_at = clock_timestamp()
		WHERE id = $1::uuid
	`, primaryAccountID, primaryCredentialID); err != nil {
		t.Fatalf("restore provider affinity account: %v", err)
	}
	restored = true
	if _, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "provider-affinity-claim-before-observation"},
		Payload:  command.LeaseInput{WorkloadInstance: "runtime-provider-affinity-unobserved", Limit: 1},
	}); err != nil {
		t.Fatalf("restored account reused old observation: %v", err)
	}
	failedContinuation, err := service.GetRun(ctx, owner, continued.Run.Ref)
	if err != nil || failedContinuation.State != "FAILED" {
		t.Fatalf("unobserved credential did not close the continuation: %v", err)
	}
	seedObservedCatalogFixture(t, ctx, repository)
	continued, err = service.Execute(ctx, command.Command{Kind: command.RetryRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "provider-affinity-retry-observed", ExpectedVersion: &failedContinuation.Version},
		Payload:  command.RunCommandInput{RunRef: failedContinuation.Ref}})
	if err != nil || continued.Run == nil {
		t.Fatalf("retry continuation after fresh observation: %v", err)
	}
	work, total, _, err = service.ListLogicalWorks(ctx, owner, query.Filter{ProjectRef: project.Project.Ref, ResourceRef: continued.Run.Ref})
	if err != nil || total != 1 || len(work) != 1 || work[0].RootRunRef != launched.Run.Ref ||
		work[0].LatestRunRef != continued.Run.Ref || len(work[0].ExecutionRootRefs) != 3 {
		t.Fatalf("retry became a new logical work: total=%d err=%v", total, err)
	}
	if _, total, _, err := service.ListLogicalWorks(ctx, owner, query.Filter{ProjectRef: project.Project.Ref}); err != nil || total != totalBeforeRetry {
		t.Fatalf("retry changed the count of independent works: before=%d after=%d err=%v", totalBeforeRetry, total, err)
	}

	recovered, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "provider-affinity-claim-restored"},
		Payload:  command.LeaseInput{WorkloadInstance: "runtime-provider-affinity-restored", Limit: 1}})
	if err != nil || len(recovered.RuntimeItems) != 1 ||
		stringMap(recovered.RuntimeItems[0], "runRef") != continued.Run.Ref ||
		stringMap(recovered.RuntimeItems[0], "providerAccountRef") != primaryAccountRef {
		t.Fatalf("restored Session did not retain provider account: claims=%#v err=%v", recovered.RuntimeItems, err)
	}
	originalRunPreview, err := service.PreviewPromptTemplate(ctx, owner, "", "RUN", launched.Run.Ref, false)
	diff, diffErr := service.GetRuntimeRevisionDiff(ctx, owner, continued.Run.Ref, stringMap(recovered.RuntimeItems[0], "runtimeRevisionRef"))
	if diffErr != nil || diff.Previous == nil || diff.Previous.Ref != stringMap(lease, "runtimeRevisionRef") ||
		diff.Current.SessionRef != diff.Previous.SessionRef || diff.Current.RunRef != continued.Run.Ref {
		t.Fatalf("runtime revision diff lost exact session predecessor: diff=%+v err=%v", diff, diffErr)
	}
	if _, err := service.GetRuntimeRevisionDiff(ctx, owner, launched.Run.Ref, diff.Current.Ref); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("runtime revision diff accepted current revision of another run: %v", err)
	}
	firstDiff, firstDiffErr := service.GetRuntimeRevisionDiff(ctx, owner, launched.Run.Ref, "")
	if firstDiffErr != nil || firstDiff.Previous != nil || firstDiff.Current.Ref != stringMap(lease, "runtimeRevisionRef") {
		t.Fatalf("first runtime revision has unexpected predecessor: diff=%+v err=%v", firstDiff, firstDiffErr)
	}
	if err != nil || originalRunPreview.Digest != preview.Digest {
		t.Fatalf("exact original Run preview selected another root revision: preview=%#v err=%v", originalRunPreview, err)
	}
	continuedRunPreview, err := service.PreviewPromptTemplate(ctx, owner, "", "RUN", continued.Run.Ref, false)
	if err != nil || continuedRunPreview.Digest != stringMap(recovered.RuntimeItems[0], "promptMaterializationDigest") ||
		continuedRunPreview.Digest == originalRunPreview.Digest {
		t.Fatalf("exact continuation Run preview selected another root revision: preview=%#v err=%v", continuedRunPreview, err)
	}
	completeClaimedExecution(t, ctx, service, worker, recovered.RuntimeItems[0], "provider-affinity-restored", false)
	if _, err := pool.Exec(ctx, queryCatalogFixtureAdvanceAccount, owner.AuthorityTenant, primaryAccountRef); err != nil {
		t.Fatal(err)
	}
	seedObservedCatalogFixture(t, ctx, repository, func(observation *platformrepo.ProviderModelCatalogObservation) {
		observation.Models[0].DefaultReasoningEffort = "low"
	})
	if _, err := service.Execute(ctx, command.Command{Kind: command.AddSessionTurn, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "provider-affinity-changed-default-denied"},
		Payload:  command.SessionTurnInput{SessionRef: launched.Run.SessionRef, RunRef: continued.Run.Ref, Task: "Continue after changed default."},
	}); !errors.Is(err, domainerrs.ErrVersionMismatch) {
		t.Fatalf("changed capabilities reused Session pin: %v", err)
	}
	testResumableSessionCatalog(t, ctx, service, owner, *launched.Run, false)
	publishFixedPolicy("provider-affinity-republish-default", primaryAccountRef)
	next, err := service.Execute(ctx, command.Command{Kind: command.AddSessionTurn, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "provider-affinity-new-default-turn"},
		Payload:  command.SessionTurnInput{SessionRef: launched.Run.SessionRef, RunRef: continued.Run.Ref, Task: "Use explicitly republished model default."},
	})
	if err != nil || next.Run == nil {
		t.Fatalf("republished default turn: %v", err)
	}
	newDefault, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "provider-affinity-new-default-claim"},
		Payload:  command.LeaseInput{WorkloadInstance: "runtime-provider-affinity-default", Limit: 1},
	})
	if err != nil || len(newDefault.RuntimeItems) != 1 || stringMap(newDefault.RuntimeItems[0], "effectiveReasoningEffort") != "low" || stringMap(newDefault.RuntimeItems[0], "providerAccountRef") != primaryAccountRef {
		t.Fatalf("new server default not materialized: %+v %v", newDefault.RuntimeItems, err)
	}
	completeClaimedExecution(t, ctx, service, worker, newDefault.RuntimeItems[0], "provider-affinity-new-default", false)
	publishFixedPolicy("provider-affinity-non-reasoning-model", primaryAccountRef, "non-reasoning")
	if _, err := service.Execute(ctx, command.Command{Kind: command.AddSessionTurn, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "provider-affinity-model-change-blocked"},
		Payload:  command.SessionTurnInput{SessionRef: launched.Run.SessionRef, RunRef: next.Run.Ref, Task: "Reject incompatible native model continuation."}}); !errors.Is(err, domainerrs.ErrConflict) {
		t.Fatal("incompatible native model continuation was accepted", err)
	}
	next, err = service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "provider-affinity-non-reasoning-new-session"},
		Payload:  command.LaunchRunInput{ProjectRef: project.Project.Ref, Title: "Explicit new model session", Task: "Use a model without reasoning support in a new session.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}})
	if err != nil || next.Run == nil || next.Run.SessionRef == launched.Run.SessionRef {
		t.Fatal("explicit new model session failed", err)
	}
	unsupported, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "provider-affinity-non-reasoning-claim"},
		Payload:  command.LeaseInput{WorkloadInstance: "runtime-provider-affinity-non-reasoning", Limit: 1},
	})
	if err != nil || len(unsupported.RuntimeItems) != 1 || stringMap(unsupported.RuntimeItems[0], "effectiveReasoningEffort") != "" || stringMap(unsupported.RuntimeItems[0], "reasoningMode") != "UNSUPPORTED" {
		t.Fatalf("non-reasoning model received invented effort: %+v %v", unsupported.RuntimeItems, err)
	}
	completeClaimedExecution(t, ctx, service, worker, unsupported.RuntimeItems[0], "provider-affinity-non-reasoning", false)
	if _, err := pool.Exec(ctx, queryCatalogFixtureAdvanceAccount, owner.AuthorityTenant, secondaryAccountRef); err != nil {
		t.Fatal(err)
	}
	seedObservedCatalogFixture(t, ctx, repository, func(observation *platformrepo.ProviderModelCatalogObservation) {
		observation.Models = append(observation.Models, platformrepo.ProviderModelCatalogRecord{ID: "secondary-only"})
	})
	publishFixedPolicy("provider-affinity-secondary-only-model", secondaryAccountRef, "secondary-only")
	if _, err := service.Execute(ctx, command.Command{Kind: command.AddSessionTurn, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "provider-affinity-unsupported-new-model"},
		Payload:  command.SessionTurnInput{SessionRef: next.Run.SessionRef, RunRef: next.Run.Ref, Task: "Reject model absent from the selected Session account."},
	}); !errors.Is(err, domainerrs.ErrConflict) {
		t.Fatalf("unsupported model switched Session account: %v", err)
	}
	publishFixedPolicy("provider-affinity-restore-model", primaryAccountRef, "gpt-5")
	for _, ref := range []string{primaryAccountRef, secondaryAccountRef} {
		if _, err := pool.Exec(ctx, queryCatalogFixtureAdvanceAccount, owner.AuthorityTenant, ref); err != nil {
			t.Fatal(err)
		}
	}
	seedObservedCatalogFixture(t, ctx, repository)
}

// testRuntimeEnvironmentRejectsMissingImage creates an owner project and attempts to create an
// environment with values but no exact promoted image reference. It requires Invalid and a nil
// RuntimeEnvironment result; the assertion checks the command response without claiming a
// successful environment, image admission or workload launch.
// testRuntimeEnvironmentRejectsMissingImage создаёт проект владельца и пытается создать
// environment со значениями, но без точной ссылки на promoted image. Требует Invalid и nil
// RuntimeEnvironment result; проверяет ответ команды без заявления успешного создания environment,
// допуска image или запуска workload.
func testRuntimeEnvironmentRejectsMissingImage(t *testing.T, ctx context.Context, repository *Repository) {
	t.Helper()
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		ExternalDisplayName: "Runtime environment owner", CallerWorkload: "control-api-gateway", Operation: "platform.command.projects.create",
	}, "control-api-gateway")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct runtime environment service: %v", err)
	}
	createdProject, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-environment-project-create"},
		Payload:  command.ProjectInput{Name: "Runtime environment project", Language: "en"}})
	if err != nil || createdProject.Project == nil {
		t.Fatalf("create runtime environment project: project=%#v err=%v", createdProject.Project, err)
	}
	created, err := service.Execute(ctx, command.Command{Kind: command.CreateRuntimeEnvironment, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-environment-create"}, Payload: command.RuntimeEnvironmentInput{
			ProjectRef: createdProject.Project.Ref, Name: "Component environment", Description: "Runtime environment component readback",
			Values: []entity.RuntimeEnvironmentValue{{Name: "E2E_MODE", Value: "component"}},
		}})
	if !errors.Is(err, domainerrs.ErrInvalid) || created.RuntimeEnvironment != nil {
		t.Fatalf("environment without exact promoted image was accepted: environment=%#v err=%v", created.RuntimeEnvironment, err)
	}
}

// testRuntimeEnvironmentLifecycle uses the earlier accepted/promoted image fixture to create two
// ready environments and checks list/detail actions and exact version binding. Disable/enable
// preserves the immutable current version, stale OCC is rejected and a bound environment cannot be
// deleted. After rebinding the agent, deletion must return a stable terminal snapshot, replay
// exactly and respect revoked-authority/inexact-version masking. Deleted resources disappear from
// get/readiness/agent-list/catalog reads; SQL requires a DELETED tombstone with no bindings and
// exactly one matching audit/outbox event. Ready denotes stored component eligibility, not a
// running container.
// testRuntimeEnvironmentLifecycle использует ранее подготовленный accepted/promoted image для двух
// ready environments и проверяет list/detail actions и точную привязку version. Disable/enable
// сохраняет immutable current version, устаревший OCC отклоняется, bound environment нельзя
// удалить. После перепривязки агента удаление должно вернуть устойчивый terminal snapshot, точно
// повторяться и сохранять masking при отзыве полномочий или неточной version. Удалённый ресурс
// отсутствует в get/readiness/agent-list/catalog; SQL требует DELETED tombstone без bindings и
// ровно по одному подходящему audit/outbox event. Ready означает сохранённую компонентную
// eligibility, а не работающий контейнер.
func testRuntimeEnvironmentLifecycle(
	t *testing.T,
	ctx context.Context,
	repository *Repository,
	pool *pgxpool.Pool,
) {
	t.Helper()
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		ExternalDisplayName: "Runtime environment lifecycle owner", CallerWorkload: "control-api-gateway",
		Operation: "platform.command.runtime-environments.create",
	}, "control-api-gateway")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct runtime environment lifecycle service: %v", err)
	}
	var artifactRef, projectRef string
	if err := pool.QueryRow(ctx, `
SELECT artifact.ref, project.ref
FROM control_plane.image_artifacts artifact
JOIN control_plane.projects project ON project.id = artifact.project_id
JOIN control_plane.role_image_recipes recipe ON recipe.id = artifact.recipe_id
WHERE project.name = 'Role image promotion'
  AND recipe.name = 'Promotion image'
  AND recipe.active_image_artifact_id = artifact.id
  AND artifact.admission_state = 'ACCEPTED'
  AND artifact.promotion_state = 'PROMOTED'
  AND artifact.promoted_reference <> ''
ORDER BY artifact.promoted_at DESC, artifact.ref
LIMIT 1`).Scan(&artifactRef, &projectRef); err != nil {
		t.Fatalf("read promoted runtime image fixture: %v", err)
	}
	createEnvironment := func(key, name, mode string) entity.RuntimeEnvironmentSet {
		t.Helper()
		result, createErr := service.Execute(ctx, command.Command{
			Kind: command.CreateRuntimeEnvironment, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: key},
			Payload: command.RuntimeEnvironmentInput{
				ProjectRef: projectRef, Name: name, Description: "Runtime lifecycle component environment",
				ImageArtifactRef: artifactRef,
				Values:           []entity.RuntimeEnvironmentValue{{Name: "LIFECYCLE_MODE", Value: mode}},
				Policy:           runtimecontract.DefaultRuntimeEnvironmentPolicy(),
			},
		})
		if createErr != nil || result.RuntimeEnvironment == nil || result.RuntimeEnvironment.CurrentVersion.Ref == "" ||
			result.RuntimeEnvironment.CurrentVersion.Digest == "" || !result.RuntimeEnvironment.Ready ||
			len(result.RuntimeEnvironment.ReadinessBlockers) != 0 {
			t.Fatalf("create %s: environment=%#v err=%v", key, result.RuntimeEnvironment, createErr)
		}
		return *result.RuntimeEnvironment
	}
	first := createEnvironment("runtime-environment-lifecycle-first", "Runtime lifecycle first", "first")
	second := createEnvironment("runtime-environment-lifecycle-second", "Runtime lifecycle second", "second")
	environments, _, err := service.ListRuntimeEnvironments(ctx, owner, query.Filter{ProjectRef: projectRef})
	if err != nil {
		t.Fatalf("list ready runtime environments: %v", err)
	}
	for _, environment := range environments {
		if (environment.Ref == first.Ref || environment.Ref == second.Ref) &&
			(!environment.Ready || len(environment.ReadinessBlockers) != 0) {
			t.Fatalf("promoted runtime environment is not ready in list: %#v", environment)
		}
		if (environment.Ref == first.Ref || environment.Ref == second.Ref) &&
			!reflect.DeepEqual(environment.NextActions, []string{"OPEN", "UPDATE", "DISABLE"}) {
			t.Fatalf("runtime environment list actions are not authoritative: %#v", environment)
		}
	}
	firstDetail, err := service.GetRuntimeEnvironment(ctx, owner, first.Ref)
	if err != nil || !reflect.DeepEqual(firstDetail.NextActions, []string{"OPEN", "UPDATE", "DISABLE"}) {
		t.Fatalf("runtime environment detail actions are not authoritative: environment=%#v err=%v", firstDetail, err)
	}
	agent := createLifecycleAgent(t, ctx, service, owner, projectRef,
		"runtime-environment-lifecycle-agent", "Runtime lifecycle specialist")
	agentVersion := agent.Version
	boundFirst, err := service.Execute(ctx, command.Command{
		Kind: command.BindAgentRuntimeEnvironment, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-environment-bind-first", ExpectedVersion: &agentVersion},
		Payload:  command.RuntimeEnvironmentBindingInput{AgentRef: agent.Ref, EnvironmentRef: first.Ref},
	})
	if err != nil || boundFirst.RuntimeConfiguration == nil || boundFirst.RuntimeConfiguration.Environment.Ref != first.Ref ||
		!boundFirst.RuntimeConfiguration.Environment.Ready ||
		!reflect.DeepEqual(boundFirst.RuntimeConfiguration.Environment.CurrentVersion, first.CurrentVersion) {
		t.Fatalf("bind first runtime environment: configuration=%#v err=%v", boundFirst.RuntimeConfiguration, err)
	}
	firstVersion := first.Version
	disabled, err := service.Execute(ctx, command.Command{
		Kind: command.SetRuntimeEnvironmentEnabled, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-environment-disable-first", ExpectedVersion: &firstVersion},
		Payload:  command.RuntimeEnvironmentLifecycleInput{EnvironmentRef: first.Ref, Enabled: false},
	})
	if err != nil || disabled.RuntimeEnvironment == nil || disabled.RuntimeEnvironment.State != "DISABLED" ||
		disabled.RuntimeEnvironment.Version != firstVersion+1 ||
		!reflect.DeepEqual(disabled.RuntimeEnvironment.CurrentVersion, first.CurrentVersion) {
		t.Fatalf("disable runtime environment: environment=%#v err=%v", disabled.RuntimeEnvironment, err)
	}
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.SetRuntimeEnvironmentEnabled, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-environment-enable-stale", ExpectedVersion: &firstVersion},
		Payload:  command.RuntimeEnvironmentLifecycleInput{EnvironmentRef: first.Ref, Enabled: true},
	}); !errors.Is(err, domainerrs.ErrVersionMismatch) {
		t.Fatalf("stale runtime environment enable was accepted: %v", err)
	}
	disabledVersion := disabled.RuntimeEnvironment.Version
	enabled, err := service.Execute(ctx, command.Command{
		Kind: command.SetRuntimeEnvironmentEnabled, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-environment-enable-first", ExpectedVersion: &disabledVersion},
		Payload:  command.RuntimeEnvironmentLifecycleInput{EnvironmentRef: first.Ref, Enabled: true},
	})
	if err != nil || enabled.RuntimeEnvironment == nil || enabled.RuntimeEnvironment.State != "ACTIVE" ||
		!reflect.DeepEqual(enabled.RuntimeEnvironment.CurrentVersion, first.CurrentVersion) {
		t.Fatalf("enable runtime environment: environment=%#v err=%v", enabled.RuntimeEnvironment, err)
	}
	enabledVersion := enabled.RuntimeEnvironment.Version
	disabled, err = service.Execute(ctx, command.Command{
		Kind: command.SetRuntimeEnvironmentEnabled, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-environment-disable-for-delete", ExpectedVersion: &enabledVersion},
		Payload:  command.RuntimeEnvironmentLifecycleInput{EnvironmentRef: first.Ref, Enabled: false},
	})
	if err != nil || disabled.RuntimeEnvironment == nil || disabled.RuntimeEnvironment.State != "DISABLED" {
		t.Fatalf("disable runtime environment for delete: environment=%#v err=%v", disabled.RuntimeEnvironment, err)
	}
	deleteVersion := disabled.RuntimeEnvironment.Version
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.DeleteRuntimeEnvironment, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-environment-delete-bound", ExpectedVersion: &deleteVersion},
		Payload:  command.RuntimeEnvironmentLifecycleInput{EnvironmentRef: first.Ref},
	}); !errors.Is(err, domainerrs.ErrConflict) {
		t.Fatalf("bound runtime environment was deleted: %v", err)
	}
	boundVersion := boundFirst.RuntimeConfiguration.AgentVersion
	boundSecond, err := service.Execute(ctx, command.Command{
		Kind: command.BindAgentRuntimeEnvironment, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-environment-bind-second", ExpectedVersion: &boundVersion},
		Payload:  command.RuntimeEnvironmentBindingInput{AgentRef: agent.Ref, EnvironmentRef: second.Ref},
	})
	if err != nil || boundSecond.RuntimeConfiguration == nil || boundSecond.RuntimeConfiguration.Environment.Ref != second.Ref ||
		!boundSecond.RuntimeConfiguration.Environment.Ready ||
		!reflect.DeepEqual(boundSecond.RuntimeConfiguration.Environment.CurrentVersion, second.CurrentVersion) {
		t.Fatalf("rebind second runtime environment: configuration=%#v err=%v", boundSecond.RuntimeConfiguration, err)
	}
	readiness, err := service.GetRuntimeEnvironmentReadiness(ctx, owner, second.Ref)
	if err != nil || !readiness.Ready || readiness.EnvironmentRef != second.Ref ||
		readiness.EnvironmentVersion != second.Version || readiness.PublishedVersionRef != second.CurrentVersion.Ref ||
		readiness.PublishedVersionDigest != second.CurrentVersion.Digest || len(readiness.Blockers) != 0 {
		t.Fatalf("read runtime environment readiness: readiness=%#v err=%v", readiness, err)
	}
	boundAgents, next, err := service.ListRuntimeEnvironmentAgents(ctx, owner, query.Filter{
		ResourceRef: second.Ref, Page: query.Page{Size: 20},
	})
	if err != nil || next != "" || len(boundAgents) != 1 || boundAgents[0].Ref != agent.Ref {
		t.Fatalf("list runtime environment agents: agents=%#v next=%q err=%v", boundAgents, next, err)
	}
	deleteCommand := command.Command{
		Kind: command.DeleteRuntimeEnvironment, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-environment-delete", ExpectedVersion: &deleteVersion},
		Payload:  command.RuntimeEnvironmentLifecycleInput{EnvironmentRef: first.Ref},
	}
	assertRevokedDelete := prepareDeletedReceiptAuthorityFixture(t, ctx, repository, service, owner, &deleteCommand, "RUNTIME_ENVIRONMENT", first.Ref, first.ProjectRef, "runtime.environment.delete")
	deleted, err := service.Execute(ctx, deleteCommand)
	if err != nil || deleted.RuntimeEnvironment == nil || deleted.RuntimeEnvironment.State != "DELETED" ||
		deleted.RuntimeEnvironment.Version != deleteVersion+1 || deleted.RuntimeEnvironment.Ref != first.Ref ||
		deleted.RuntimeEnvironment.ProjectRef != disabled.RuntimeEnvironment.ProjectRef ||
		deleted.RuntimeEnvironment.Name != disabled.RuntimeEnvironment.Name ||
		deleted.RuntimeEnvironment.Description != disabled.RuntimeEnvironment.Description ||
		!reflect.DeepEqual(deleted.RuntimeEnvironment.CurrentVersion, disabled.RuntimeEnvironment.CurrentVersion) ||
		deleted.RuntimeEnvironment.UpdatedAt.Before(disabled.RuntimeEnvironment.UpdatedAt) || len(deleted.RuntimeEnvironment.NextActions) != 0 {
		t.Fatalf("delete runtime environment terminal snapshot: environment=%#v err=%v", deleted.RuntimeEnvironment, err)
	}
	replayedDelete, err := service.Execute(ctx, deleteCommand)
	if err != nil || !reflect.DeepEqual(replayedDelete.RuntimeEnvironment, deleted.RuntimeEnvironment) {
		t.Fatalf("replay runtime environment delete: replay=%#v deleted=%#v err=%v",
			replayedDelete.RuntimeEnvironment, deleted.RuntimeEnvironment, err)
	}
	wrongDeleteVersion := deleted.RuntimeEnvironment.Version
	assertRevokedDelete()
	wrongDelete := deleteCommand
	wrongDelete.Mutation.ExpectedVersion = &wrongDeleteVersion
	if replay, err := service.Execute(ctx, wrongDelete); !errors.Is(err, domainerrs.ErrNotFound) || replay.RuntimeEnvironment != nil {
		t.Fatalf("inexact runtime environment delete replay bypassed masking: replay=%#v err=%v", replay.RuntimeEnvironment, err)
	}
	if readback, err := service.GetRuntimeEnvironment(ctx, owner, first.Ref); !errors.Is(err, domainerrs.ErrNotFound) || readback.Ref != "" {
		t.Fatalf("deleted runtime environment remained get-eligible: environment=%#v err=%v", readback, err)
	}
	if readiness, err := service.GetRuntimeEnvironmentReadiness(ctx, owner, first.Ref); !errors.Is(err, domainerrs.ErrNotFound) || readiness.EnvironmentRef != "" {
		t.Fatalf("deleted runtime environment remained readiness-eligible: readiness=%#v err=%v", readiness, err)
	}
	if agents, next, err := service.ListRuntimeEnvironmentAgents(ctx, owner, query.Filter{
		ResourceRef: first.Ref, Page: query.Page{Size: 20},
	}); !errors.Is(err, domainerrs.ErrNotFound) || len(agents) != 0 || next != "" {
		t.Fatalf("deleted runtime environment remained agent-list eligible: agents=%#v next=%q err=%v", agents, next, err)
	}
	environments, _, err = service.ListRuntimeEnvironments(ctx, owner, query.Filter{ProjectRef: projectRef})
	if err != nil {
		t.Fatalf("list runtime environments after delete: %v", err)
	}
	for _, environment := range environments {
		if environment.Ref == first.Ref {
			t.Fatalf("deleted runtime environment remained list-eligible: %#v", environment)
		}
	}
	var state string
	var storedVersion, bindingCount, deleteAuditCount, deleteEventCount int64
	if err := pool.QueryRow(ctx, `
SELECT environment.state, environment.version,
       (SELECT count(*) FROM control_plane.agent_runtime_environment_bindings binding
        WHERE binding.environment_set_id = environment.id),
       (SELECT count(*) FROM control_plane.audit_events audit
        WHERE audit.resource_ref = environment.ref AND audit.action = 'controlplane.delete_runtime_environment'),
       (SELECT count(*) FROM control_plane.outbox_events event
        WHERE convert_from(event.payload, 'UTF8')::jsonb ->> 'eventName' = 'RUNTIME_ENVIRONMENT_CHANGED'
          AND convert_from(event.payload, 'UTF8')::jsonb ->> 'aggregateRef' = environment.ref
          AND (convert_from(event.payload, 'UTF8')::jsonb ->> 'aggregateVersion')::bigint = environment.version
          AND convert_from(event.payload, 'UTF8')::jsonb #>> '{data,state}' = 'DELETED'
          AND convert_from(event.payload, 'UTF8')::jsonb #>> '{data,safeSummary}' = 'i18n:RUNTIME_ENVIRONMENT_DELETED')
FROM control_plane.runtime_environment_sets environment
WHERE environment.ref = $1`, first.Ref).Scan(
		&state, &storedVersion, &bindingCount, &deleteAuditCount, &deleteEventCount,
	); err != nil || state != "DELETED" || storedVersion != deleted.RuntimeEnvironment.Version ||
		bindingCount != 0 || deleteAuditCount != 1 || deleteEventCount != 1 {
		t.Fatalf("runtime environment delete readback: state=%q version=%d bindings=%d audits=%d events=%d err=%v",
			state, storedVersion, bindingCount, deleteAuditCount, deleteEventCount, err)
	}
}

// testRuntimeEnvironmentPrivilegedAdmission checks privileged create/publication authentication
// ordering using missing, older-than-five-minute and more-than-thirty-second-future timestamps.
// Fresh owner authentication reaches missing-image Invalid rather than granting a usable
// environment. Unsupported Kubernetes access is rejected without changing the published
// environment. A project.manage-only principal reaches ordinary validation but receives NotFound
// for privileged policy with both fresh and stale authentication, preventing a reauthentication
// oracle before exact privileged permission. This fixture does not grant cluster access or start a
// runtime.
// testRuntimeEnvironmentPrivilegedAdmission проверяет порядок аутентификации privileged
// create/publication с отсутствующим timestamp, возрастом более пяти минут и временем более чем на
// тридцать секунд в будущем. Свежая аутентификация владельца достигает Invalid отсутствующего
// image, не создавая пригодное environment. Неподдерживаемый Kubernetes access отклоняется без
// изменения опубликованного environment. Principal только с project.manage достигает обычной
// валидации, но получает NotFound для privileged policy и со свежей, и с устаревшей
// аутентификацией, закрывая reauthentication oracle до точного privileged permission. Оснастка не
// выдаёт cluster access и не запускает runtime.
func testRuntimeEnvironmentPrivilegedAdmission(t *testing.T, ctx context.Context, repository *Repository) {
	t.Helper()
	now := time.Now().UTC()
	ownerInput := platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		ExternalDisplayName: "Runtime environment reauthentication owner", CallerWorkload: "control-api-gateway",
		Operation: "platform.command.runtime-environments.create",
	}
	owner := resolvedTestPrincipal(t, ctx, repository, ownerInput, "control-api-gateway")
	owner.CredentialAuthenticatedAt = now
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct runtime environment reauthentication service: %v", err)
	}
	createdProject, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-environment-reauth-project-create"},
		Payload:  command.ProjectInput{Name: "Runtime environment reauthentication", Language: "en"}})
	if err != nil || createdProject.Project == nil {
		t.Fatalf("create runtime environment reauthentication project: project=%#v err=%v", createdProject.Project, err)
	}
	project := *createdProject.Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref,
		"runtime-environment-reauth-agent-create", "Runtime environment reauthentication agent")
	configuration, err := service.GetAgentRuntimeConfiguration(ctx, owner, agent.Ref)
	if err != nil || configuration.Environment.Ref == "" {
		t.Fatalf("read bootstrap runtime environment: configuration=%#v err=%v", configuration, err)
	}
	privilegedPolicy := privilegedRuntimeEnvironmentPolicy(t)

	create := func(key string, principal value.Principal, policy runtimecontract.RuntimeEnvironmentPolicy) error {
		_, executeErr := service.Execute(ctx, command.Command{Kind: command.CreateRuntimeEnvironment, Principal: principal,
			Mutation: value.Mutation{IdempotencyKey: key}, Payload: command.RuntimeEnvironmentInput{
				ProjectRef: project.Ref, Name: "Privileged component environment", Description: "Fresh authentication component scenario",
				Policy: policy,
			}})
		return executeErr
	}

	for _, test := range []struct {
		name            string
		authenticatedAt time.Time
	}{
		{name: "zero", authenticatedAt: time.Time{}},
		{name: "stale", authenticatedAt: now.Add(-5*time.Minute - time.Second)},
		{name: "future", authenticatedAt: now.Add(31 * time.Second)},
	} {
		principal := owner
		principal.CredentialAuthenticatedAt = test.authenticatedAt
		if executeErr := create("runtime-environment-reauth-create-"+test.name, principal, privilegedPolicy); !errors.Is(executeErr, domainerrs.ErrFreshAuthenticationRequired) {
			t.Fatalf("%s create authentication error = %v, want fresh authentication required", test.name, executeErr)
		}
	}
	if executeErr := create("runtime-environment-reauth-create-fresh", owner, privilegedPolicy); !errors.Is(executeErr, domainerrs.ErrInvalid) {
		t.Fatalf("fresh privileged create did not reach image validation: %v", executeErr)
	}
	// Неизвестный профиль не допускается к сохранению или запуску.
	retiredPolicy := runtimecontract.DefaultRuntimeEnvironmentPolicyWithoutDigests()
	retiredPolicy.KubernetesAccess.Kind = "UNSUPPORTED"
	if executeErr := create("runtime-environment-retired-access-create", owner, retiredPolicy); !errors.Is(executeErr, domainerrs.ErrInvalid) {
		t.Fatalf("retired Kubernetes access create error = %v", executeErr)
	}
	retiredVersion := configuration.Environment.Version
	_, retiredErr := service.Execute(ctx, command.Command{Kind: command.PublishRuntimeEnvironment, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-environment-retired-access-publish", ExpectedVersion: &retiredVersion},
		Payload: command.RuntimeEnvironmentInput{Ref: configuration.Environment.Ref, Name: configuration.Environment.Name,
			Description: configuration.Environment.Description, Policy: retiredPolicy}})
	if !errors.Is(retiredErr, domainerrs.ErrInvalid) {
		t.Fatalf("retired Kubernetes access publish error = %v", retiredErr)
	}
	unchanged, readErr := service.GetAgentRuntimeConfiguration(ctx, owner, agent.Ref)
	if readErr != nil || unchanged.Environment.Version != retiredVersion ||
		unchanged.Environment.CurrentVersion.Policy.KubernetesAccess.Kind != runtimecontract.RuntimeKubernetesAccessNone {
		t.Fatalf("denied access changed the published environment: err=%v", readErr)
	}

	staleOwner := owner
	staleOwner.CredentialAuthenticatedAt = now.Add(-6 * time.Minute)
	expectedVersion := configuration.Environment.Version
	publish := func(key string, principal value.Principal) error {
		_, executeErr := service.Execute(ctx, command.Command{Kind: command.PublishRuntimeEnvironment, Principal: principal,
			Mutation: value.Mutation{IdempotencyKey: key, ExpectedVersion: &expectedVersion}, Payload: command.RuntimeEnvironmentInput{
				Ref: configuration.Environment.Ref, Name: configuration.Environment.Name, Description: configuration.Environment.Description,
				Policy: privilegedPolicy,
			}})
		return executeErr
	}
	if executeErr := publish("runtime-environment-reauth-publish-stale", staleOwner); !errors.Is(executeErr, domainerrs.ErrFreshAuthenticationRequired) {
		t.Fatalf("stale publish authentication error = %v, want fresh authentication required", executeErr)
	}
	if executeErr := publish("runtime-environment-reauth-publish-fresh", owner); !errors.Is(executeErr, domainerrs.ErrInvalid) {
		t.Fatalf("fresh privileged publish did not reach image validation: %v", executeErr)
	}

	candidateInput := platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000009992", ExternalTenantID: ownerInput.ExternalTenantID,
		ExternalDisplayName: "Runtime environment project manager", CallerWorkload: "control-api-gateway",
		Operation: "platform.command.runtime-environments.create",
	}
	if _, resolveErr := repository.ResolveProofAuthority(ctx, candidateInput); !errors.Is(resolveErr, domainerrs.ErrForbidden) {
		t.Fatalf("unbound runtime environment candidate received authority: %v", resolveErr)
	}
	subjects, _, err := service.ListAccessSubjects(ctx, owner, query.Filter{
		Query: candidateInput.ExternalDisplayName, Page: query.Page{Size: 20},
	}, "USER")
	if err != nil || len(subjects) != 1 {
		t.Fatalf("list runtime environment candidate: subjects=%#v err=%v", subjects, err)
	}
	roleResult, err := service.Execute(ctx, command.Command{Kind: command.CreateAccessRole, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-environment-project-manager-role"}, Payload: command.AccessRoleInput{
			Name: "Runtime environment project manager", PermissionKeys: []string{"project.manage"},
			AllowedScopes: []string{"PROJECT"}, ChangeComment: "component fresh authentication scenario",
		}})
	if err != nil || roleResult.AccessRole == nil {
		t.Fatalf("create runtime environment project manager role: role=%#v err=%v", roleResult.AccessRole, err)
	}
	bindingResult, err := service.Execute(ctx, command.Command{Kind: command.CreateAccessBinding, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "runtime-environment-project-manager-binding"}, Payload: command.AccessBindingInput{
			SubjectKind: "USER", SubjectRef: subjects[0].Ref, RoleVersionRef: roleResult.AccessRole.CurrentVersion.Ref,
			Scope: entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref},
		}})
	if err != nil || bindingResult.AccessBinding == nil {
		t.Fatalf("bind runtime environment project manager: binding=%#v err=%v", bindingResult.AccessBinding, err)
	}
	authority, err := repository.ResolveProofAuthority(ctx, candidateInput)
	if err != nil {
		t.Fatalf("resolve runtime environment project manager: %v", err)
	}
	candidate := value.Principal{
		ActorID: authority.ActorID, AuthorityTenant: authority.OrganizationID, Permission: candidateInput.Operation,
		CorrelationRef: "runtime-environment-project-manager", CallerWorkload: "control-api-gateway",
		CredentialRevision: 1, CredentialAuthenticatedAt: now,
	}
	if executeErr := create("runtime-environment-project-manager-default", candidate, runtimecontract.DefaultRuntimeEnvironmentPolicy()); !errors.Is(executeErr, domainerrs.ErrInvalid) {
		t.Fatalf("project manager did not reach ordinary image validation: %v", executeErr)
	}
	if executeErr := create("runtime-environment-project-manager-privileged", candidate, privilegedPolicy); !errors.Is(executeErr, domainerrs.ErrNotFound) {
		t.Fatalf("project manager without privileged permission received unexpected result: %v", executeErr)
	}
	staleCandidate := candidate
	staleCandidate.CredentialAuthenticatedAt = now.Add(-6 * time.Minute)
	if executeErr := create("runtime-environment-project-manager-stale", staleCandidate, privilegedPolicy); !errors.Is(executeErr, domainerrs.ErrNotFound) {
		t.Fatalf("project manager without privileged permission received a reauthentication oracle: %v", executeErr)
	}
}

// testEnterpriseAccessRestriction runs eight concurrent synthetic OIDC-group resolutions, requires
// one membership, checks the unchanged-group fast path against a held subject lock with a 750 ms
// budget and refreshes an aged group observation. It grants a candidate project view plus one
// exact agent launch and checks catalog/explain/launch/proof boundaries across another
// agent/project. Owner keyset cursors reject changed filters/actors, the membership presentation
// remains a view and exact launch grants must not flatten into project launch authority. The one
// allowed run is cancelled. These are database/service assertions over fixture identities, without
// contacting an identity provider or executing a workload.
// testEnterpriseAccessRestriction выполняет восемь параллельных разрешений синтетической OIDC
// group, требует одну membership, проверяет fast path неизменённой группы при удерживаемом subject
// lock с бюджетом750 ms и обновляет устаревшее наблюдение группы. Выдаёт candidate project view и
// launch одного точного агента, проверяя catalog/explain/launch/proof boundaries относительно
// другого агента/проекта. Owner keyset cursors отклоняют изменённые filters/actors, memberships
// остаётся view, точный launch grant не разворачивается в project launch authority. Единственный
// разрешённый run отменяется. Это assertions БД/сервиса над тестовыми identities без обращения к
// identity provider и исполнения workload.
func testEnterpriseAccessRestriction(t *testing.T, ctx context.Context, repository *Repository) {
	t.Helper()
	ownerInput := platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		ExternalDisplayName: "Enterprise owner", CallerWorkload: "control-api-gateway", Operation: "platform.command.projects.create",
	}
	owner := resolvedTestPrincipal(t, ctx, repository, ownerInput, "control-api-gateway")
	groupedOwner := ownerInput
	groupedOwner.ExternalIssuer = "https://identity.example.test/realms/kodex"
	groupedOwner.ExternalSessionRevision = 2
	groupedOwner.ExternalGroups = []string{"component-restricted-operators"}
	const concurrentResolutions = 8
	start := make(chan struct{})
	errorsByAttempt := make(chan error, concurrentResolutions)
	var resolutions sync.WaitGroup
	for range concurrentResolutions {
		resolutions.Add(1)
		go func() {
			defer resolutions.Done()
			<-start
			_, resolveErr := repository.ResolveProofAuthority(ctx, groupedOwner)
			errorsByAttempt <- resolveErr
		}()
	}
	close(start)
	resolutions.Wait()
	close(errorsByAttempt)
	for resolveErr := range errorsByAttempt {
		if resolveErr != nil {
			t.Fatalf("concurrent OIDC group synchronization failed: %v", resolveErr)
		}
	}
	var synchronizedMemberships int
	if err := repository.pool.QueryRow(ctx, `
		SELECT count(*)
		FROM control_plane.oidc_group_memberships membership
		JOIN control_plane.oidc_groups oidc_group ON oidc_group.id = membership.group_id
		JOIN control_plane.subjects subject ON subject.id = membership.subject_id
		WHERE subject.id = $1::uuid AND oidc_group.display_name = $2
		  AND membership.subject_session_revision = $3
	`, owner.ActorID, groupedOwner.ExternalGroups[0], groupedOwner.ExternalSessionRevision).Scan(&synchronizedMemberships); err != nil || synchronizedMemberships != 1 {
		t.Fatalf("concurrent OIDC group synchronization readback: memberships=%d err=%v", synchronizedMemberships, err)
	}
	blocker, err := repository.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin unchanged OIDC group blocker: %v", err)
	}
	if _, err := blocker.Exec(ctx, `
		UPDATE control_plane.subjects SET updated_at = updated_at WHERE id = $1::uuid
	`, owner.ActorID); err != nil {
		_ = blocker.Rollback(ctx)
		t.Fatalf("lock unchanged OIDC subject: %v", err)
	}
	fastPathContext, cancelFastPath := context.WithTimeout(ctx, 750*time.Millisecond)
	_, fastPathErr := repository.ResolveProofAuthority(fastPathContext, groupedOwner)
	cancelFastPath()
	if rollbackErr := blocker.Rollback(ctx); rollbackErr != nil {
		t.Fatalf("release unchanged OIDC group blocker: %v", rollbackErr)
	}
	if fastPathErr != nil {
		t.Fatalf("unchanged OIDC groups waited for subject lock: %v", fastPathErr)
	}
	if _, err := repository.pool.Exec(ctx, `
		UPDATE control_plane.oidc_groups
		SET last_seen_at = clock_timestamp() - interval '25 hours'
		WHERE organization_id = $1::uuid AND display_name = $2
	`, owner.AuthorityTenant, groupedOwner.ExternalGroups[0]); err != nil {
		t.Fatalf("age synchronized OIDC group: %v", err)
	}
	if _, err := repository.ResolveProofAuthority(ctx, groupedOwner); err != nil {
		t.Fatalf("refresh unchanged stale OIDC group: %v", err)
	}
	var refreshedGroups int
	if err := repository.pool.QueryRow(ctx, `
		SELECT count(*)
		FROM control_plane.oidc_groups oidc_group
		JOIN control_plane.oidc_group_memberships membership ON membership.group_id = oidc_group.id
		WHERE oidc_group.organization_id = $1::uuid
		  AND oidc_group.display_name = $2
		  AND oidc_group.state = 'ACTIVE'
		  AND oidc_group.last_seen_at >= clock_timestamp() - interval '1 minute'
		  AND membership.subject_id = $3::uuid
		  AND membership.subject_session_revision = $4
	`, owner.AuthorityTenant, groupedOwner.ExternalGroups[0], owner.ActorID, groupedOwner.ExternalSessionRevision).Scan(&refreshedGroups); err != nil || refreshedGroups != 1 {
		t.Fatalf("refreshed unchanged OIDC group readback: groups=%d err=%v", refreshedGroups, err)
	}
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct enterprise access service: %v", err)
	}
	createProject := func(key, name string) entity.Project {
		result, createErr := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: key}, Payload: command.ProjectInput{Name: name, Language: "en"}})
		if createErr != nil || result.Project == nil {
			t.Fatalf("create enterprise access project: result=%#v err=%v", result.Project, createErr)
		}
		return *result.Project
	}
	projectA := createProject("enterprise-project-a", "Enterprise project A")
	projectB := createProject("enterprise-project-b", "Enterprise project B")
	agentA := createLifecycleAgent(t, ctx, service, owner, projectA.Ref, "enterprise-agent-a", "Enterprise agent A")
	agentB := createLifecycleAgent(t, ctx, service, owner, projectA.Ref, "enterprise-agent-b", "Enterprise agent B")
	agentOtherProject := createLifecycleAgent(t, ctx, service, owner, projectB.Ref, "enterprise-agent-c", "Enterprise agent C")

	candidateInput := platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000009003", ExternalTenantID: ownerInput.ExternalTenantID,
		ExternalDisplayName: "Restricted operator", CallerWorkload: "control-api-gateway", Operation: "platform.access.effective.explain",
	}
	if _, err := repository.ResolveProofAuthority(ctx, candidateInput); !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("unbound OIDC identity received authority: %v", err)
	}
	subjects, _, err := service.ListAccessSubjects(ctx, owner, query.Filter{
		Query: candidateInput.ExternalDisplayName, Page: query.Page{Size: 20},
	}, "USER")
	if err != nil || len(subjects) != 1 {
		t.Fatalf("list synchronized restricted OIDC identity: subjects=%#v err=%v", subjects, err)
	}
	candidateRef := subjects[0].Ref

	createRole := func(key, name string, permissions, scopes []string) entity.AccessRole {
		result, createErr := service.Execute(ctx, command.Command{Kind: command.CreateAccessRole, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: key}, Payload: command.AccessRoleInput{
				Name: name, PermissionKeys: permissions, AllowedScopes: scopes, ChangeComment: "component scenario",
			}})
		if createErr != nil || result.AccessRole == nil {
			t.Fatalf("create enterprise access role: result=%#v err=%v", result.AccessRole, createErr)
		}
		return *result.AccessRole
	}
	projectViewer := createRole("enterprise-project-viewer", "Project viewer", []string{"project.view"}, []string{"PROJECT"})
	agentLauncher := createRole("enterprise-agent-launcher", "Exact agent launcher", []string{"agent.view", "agent.launch"}, []string{"RESOURCE_INSTANCE"})
	createBinding := func(key string, role entity.AccessRole, accessScope entity.AccessScope) {
		result, createErr := service.Execute(ctx, command.Command{Kind: command.CreateAccessBinding, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: key}, Payload: command.AccessBindingInput{
				SubjectKind: "USER", SubjectRef: candidateRef, RoleVersionRef: role.CurrentVersion.Ref, Scope: accessScope,
			}})
		if createErr != nil || result.AccessBinding == nil {
			t.Fatalf("create enterprise access binding: result=%#v err=%v", result.AccessBinding, createErr)
		}
	}
	createBinding("enterprise-bind-project-a", projectViewer, entity.AccessScope{Kind: "PROJECT", ProjectRef: projectA.Ref})
	createBinding("enterprise-bind-agent-a", agentLauncher, entity.AccessScope{Kind: "RESOURCE_INSTANCE", ProjectRef: projectA.Ref, ResourceKind: "AGENT", ResourceRef: agentA.Ref})
	authority, err := repository.ResolveProofAuthority(ctx, candidateInput)
	if err != nil {
		t.Fatalf("resolve restricted OIDC identity after binding: %v", err)
	}
	candidate := value.Principal{ActorID: authority.ActorID, AuthorityTenant: authority.OrganizationID,
		Permission: candidateInput.Operation, CorrelationRef: "enterprise-access-candidate", CallerWorkload: "control-api-gateway", CredentialRevision: 1}
	resolvedCandidate, err := repository.ResolvePrincipal(ctx, candidate)
	if err != nil {
		t.Fatalf("resolve restricted application principal: %v", err)
	}
	for _, projectRef := range []string{"", projectA.Ref, projectB.Ref} {
		items, next, err := service.ListAgents(ctx, candidate, query.Filter{ProjectRef: projectRef, Query: "Enterprise", Page: query.Page{Size: 1}})
		expected := 1
		if projectRef == projectB.Ref {
			expected = 0
		}
		if err != nil || len(items) != expected || next != "" || expected == 1 && items[0].Ref != agentA.Ref {
			t.Fatalf("exact-grant catalog eligibility: project=%q items=%d next=%q err=%v", projectRef, len(items), next, err)
		}
	}
	page := query.Filter{Query: "Enterprise", Page: query.Page{Size: 1}}
	seen := map[string]bool{}
	for {
		items, next, err := service.ListAgents(ctx, owner, page)
		if err != nil || len(items) != 1 || seen[items[0].Ref] {
			t.Fatalf("global keyset page: items=%d err=%v", len(items), err)
		}
		seen[items[0].Ref] = true
		if next == "" {
			break
		}
		changed := page
		changed.Page.Token, changed.ProjectRef = next, projectA.Ref
		if _, _, err := service.ListAgents(ctx, owner, changed); !errors.Is(err, domainerrs.ErrInvalid) {
			t.Fatalf("cross-filter cursor accepted: %v", err)
		}
		changed.ProjectRef = ""
		if _, _, err := service.ListAgents(ctx, candidate, changed); !errors.Is(err, domainerrs.ErrInvalid) {
			t.Fatalf("cross-actor cursor accepted: %v", err)
		}
		if next == page.Page.Token {
			t.Fatal("cursor did not advance")
		}
		page.Page.Token = next
	}
	if len(seen) != 3 {
		t.Fatalf("global catalog lost rows: %d", len(seen))
	}
	var membershipRelationKind string
	if err := repository.pool.QueryRow(ctx, `
		SELECT relation.relkind::text
		FROM pg_catalog.pg_class relation
		JOIN pg_catalog.pg_namespace namespace ON namespace.oid = relation.relnamespace
		WHERE namespace.nspname = 'control_plane' AND relation.relname = 'memberships'
	`).Scan(&membershipRelationKind); err != nil || membershipRelationKind != "v" {
		t.Fatalf("membership presentation is not a view: kind=%q err=%v", membershipRelationKind, err)
	}
	var flattenedLaunchBindings int
	if err := repository.pool.QueryRow(ctx, `
		SELECT count(*)
		FROM control_plane.memberships membership
		JOIN control_plane.subjects subject ON subject.id = membership.subject_id
		JOIN control_plane.projects project ON project.id = membership.project_id
		WHERE subject.ref = $1 AND project.ref = $2
		  AND 'LAUNCH_RUNS' = ANY(membership.permissions)
	`, resolvedCandidate.ActorID, projectA.Ref).Scan(&flattenedLaunchBindings); err != nil || flattenedLaunchBindings != 0 {
		t.Fatalf("exact Agent binding was flattened to project launch authority: count=%d err=%v", flattenedLaunchBindings, err)
	}

	explained, err := service.QueryEffectiveAccess(ctx, candidate, resolvedCandidate.ActorID,
		entity.AccessScope{Kind: "RESOURCE_INSTANCE", ProjectRef: projectA.Ref, ResourceKind: "AGENT", ResourceRef: agentA.Ref},
		[]string{"agent.launch"}, time.Time{})
	if err != nil || len(explained.Decisions) != 1 || !explained.Decisions[0].Allowed {
		t.Fatalf("exact agent explain failed: result=%#v err=%v", explained, err)
	}
	if _, err := service.QueryEffectiveAccess(ctx, candidate, resolvedCandidate.ActorID,
		entity.AccessScope{Kind: "RESOURCE_INSTANCE", ProjectRef: projectA.Ref, ResourceKind: "AGENT", ResourceRef: agentB.Ref},
		[]string{"agent.launch"}, time.Time{}); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("foreign agent explain leaked resource existence: %v", err)
	}

	launch := func(key string, project entity.Project, agent entity.Agent) (command.Result, error) {
		return service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: candidate,
			Mutation: value.Mutation{IdempotencyKey: key}, Payload: command.LaunchRunInput{
				ProjectRef: project.Ref, Task: "Run the bounded enterprise access scenario.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref},
			}})
	}
	allowed, err := launch("enterprise-launch-agent-a", projectA, agentA)
	if err != nil || allowed.Run == nil || allowed.Run.TitleSource != "SERVER_DEFAULT" || strings.TrimSpace(allowed.Run.Title) == "" {
		t.Fatalf("exact agent launch was denied: run=%#v err=%v", allowed.Run, err)
	}
	if _, err := launch("enterprise-launch-agent-b", projectA, agentB); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("other agent was not closed as not found: %v", err)
	}
	if _, err := launch("enterprise-launch-project-b", projectB, agentOtherProject); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("other project was not closed as not found: %v", err)
	}

	candidateInput.ProjectRef = projectA.Ref
	if _, err := repository.ResolveProofAuthority(ctx, candidateInput); err != nil {
		t.Fatalf("project A proof was denied: %v", err)
	}
	candidateInput.ProjectRef = projectB.Ref
	if _, err := repository.ResolveProofAuthority(ctx, candidateInput); !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("project B proof was not denied: %v", err)
	}
	// Даже владелец не может управлять чужим личным запуском.
	if _, err := service.GetRun(ctx, owner, allowed.Run.Ref); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("private launch disclosed to owner: %v", err)
	}
	cleanupRole := createRole("enterprise-cleanup", "Cleanup own test run", []string{"run.view", "run.cancel"}, []string{"PROJECT"})
	createBinding("enterprise-cleanup-binding", cleanupRole, entity.AccessScope{Kind: "PROJECT", ProjectRef: projectA.Ref})
	allowedRunVersion := allowed.Run.Version
	cancelled, err := service.Execute(ctx, command.Command{Kind: command.CancelRun, Principal: candidate,
		Mutation: value.Mutation{IdempotencyKey: "enterprise-launch-agent-a-cleanup", ExpectedVersion: &allowedRunVersion},
		Payload:  command.RunCommandInput{RunRef: allowed.Run.Ref, Reason: "Close enterprise access component fixture"},
	})
	if err != nil || cancelled.Run == nil || cancelled.Run.State != "CANCELLED" {
		t.Fatalf("cancel enterprise access fixture: run=%#v err=%v", cancelled.Run, err)
	}
}

// testInstructionDraftSave creates a project/agent and saves instructions twice through
// CreateInstructions using each returned agent version and distinct idempotency keys. The second
// save must increment the agent version and replace the same mutable draft: SQL requires one DRAFT
// row with the second content. It then delegates instruction binding lifecycle assertions; no
// draft publication or runtime execution is implied by the saves.
// testInstructionDraftSave создаёт project/agent и дважды сохраняет instructions через
// CreateInstructions с каждой полученной agent version и разными idempotency keys. Второе
// сохранение должно увеличить version агента и заменить тот же mutable draft: SQL требует одну
// строку DRAFT со вторым content. Затем делегирует проверки instruction binding lifecycle;
// сохранение не означает публикацию draft или исполнение runtime.
func testInstructionDraftSave(t *testing.T, ctx context.Context, repository *Repository) {
	t.Helper()
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.command.instructions.create-draft",
	}, "control-api-gateway")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct instruction service: %v", err)
	}
	project, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "instruction-save-project"}, Payload: command.ProjectInput{
			Name: "Instruction drafts", Purpose: "Verify mutable instruction draft saves", Language: "en",
		}})
	if err != nil || project.Project == nil {
		t.Fatalf("create instruction project: result=%#v err=%v", project.Project, err)
	}
	agent := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref, "instruction-save-agent", "Instruction editor")
	firstVersion := agent.Version
	firstInput := command.Command{Kind: command.CreateInstructions, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "instruction-save-first", ExpectedVersion: &firstVersion},
		Payload:  command.AgentInput{Ref: agent.Ref, Instructions: "First mutable instruction draft with enough content."},
	}
	first, err := service.Execute(ctx, firstInput)
	if err != nil || first.Agent == nil {
		t.Fatalf("create instruction draft: result=%#v err=%v", first.Agent, err)
	}
	assertInstructionCommandProjection(t, ctx, service, owner, first.Agent)
	if first.Agent.DraftInstructions == nil || first.Agent.DraftInstructions.Content != firstInput.Payload.(command.AgentInput).Instructions {
		t.Fatal("saving an incomplete draft changed the supplied Markdown")
	}
	secondVersion := first.Agent.Version
	second, err := service.Execute(ctx, command.Command{Kind: command.CreateInstructions, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "instruction-save-second", ExpectedVersion: &secondVersion},
		Payload:  command.AgentInput{Ref: agent.Ref, Instructions: "Second mutable instruction draft replaces the first content.\n\n{{task_message}}"},
	})
	if err != nil || second.Agent == nil || second.Agent.Version != secondVersion+1 {
		t.Fatalf("replace instruction draft: result=%#v err=%v", second.Agent, err)
	}
	assertInstructionCommandProjection(t, ctx, service, owner, second.Agent)
	if replay, replayErr := service.Execute(ctx, firstInput); replayErr != nil || !reflect.DeepEqual(replay.Agent, first.Agent) {
		t.Fatalf("historical instruction replay changed the original projection: %v", replayErr)
	}
	assertInstructionCommandProjection(t, ctx, service, owner, second.Agent)
	var count int
	var state, content string
	if err := repository.pool.QueryRow(ctx, bootstrapComponentInstructionDraftReadbackQuery, agent.Ref).Scan(&count, &state, &content); err != nil {
		t.Fatalf("read instruction draft: %v", err)
	}
	if count != 1 || state != "DRAFT" || content != "Second mutable instruction draft replaces the first content.\n\n{{task_message}}" {
		t.Fatalf("unexpected instruction draft readback: count=%d state=%s content=%q", count, state, content)
	}
	testInstructionBindingLifecycle(t, ctx, repository, service, owner, agent.Ref)
}

// testProviderCredentialIdentityRebind reads the initial first credential descriptor, changes only
// configured secret identity/resource version with the same content digest and requires Bootstrap
// to append revision two and increment account version once. Repetition must be idempotent; a
// different content digest must fail without changing the stored descriptor, counts or account
// version. The successful path explicitly restores the repaired configuration at the end. All
// inputs are synthetic metadata; no secret bytes are read, copied or rotated.
// testProviderCredentialIdentityRebind читает исходный первый credential descriptor, меняет только
// настроенные identity/resource version секрета при том же digest и требует от Bootstrap
// добавления второй revision с однократным увеличением account version. Повтор должен быть
// идемпотентным; иной digest содержимого должен отклоняться без изменения сохранённого descriptor,
// счётчиков или account version. Успешный путь явно восстанавливает исправленную конфигурацию в
// конце. Все inputs являются синтетическими метаданными; байты секретов не читаются, не копируются
// и не ротируются.
func testProviderCredentialIdentityRebind(t *testing.T, ctx context.Context, repository *Repository, pool *pgxpool.Pool) {
	t.Helper()
	readback := func() (revision, accountVersion, count int64, uid, resourceVersion, digest string) {
		t.Helper()
		if err := pool.QueryRow(ctx, bootstrapComponentProviderCredentialReadbackQuery).Scan(
			&revision,
			&uid,
			&resourceVersion,
			&digest,
			&accountVersion,
			&count,
		); err != nil {
			t.Fatalf("read provider credential reconciliation: %v", err)
		}
		return
	}
	initialRevision, initialAccountVersion, initialCount, _, _, initialDigest := readback()
	if initialRevision != 1 || initialCount != 1 {
		t.Fatalf("unexpected initial provider credential state: revision=%d count=%d", initialRevision, initialCount)
	}
	const repairedUID = "10000000-0000-4000-8000-000000000002"
	const repairedResourceVersion = "2"
	if err := repository.ConfigureProviderCredential(ProviderCredentialConfig{
		SecretName:            "runtime-provider-openai-default-r1",
		SecretUID:             repairedUID,
		SecretResourceVersion: repairedResourceVersion,
		ContentSHA256:         initialDigest,
	}); err != nil {
		t.Fatalf("configure repaired provider credential: %v", err)
	}
	if err := repository.Bootstrap(ctx); err != nil {
		t.Fatalf("reconcile repaired provider credential: %v", err)
	}
	revision, accountVersion, count, uid, resourceVersion, digest := readback()
	if revision != 2 || accountVersion != initialAccountVersion+1 || count != 2 ||
		uid != repairedUID || resourceVersion != repairedResourceVersion || digest != initialDigest {
		t.Fatalf("unexpected repaired provider credential state: revision=%d account_version=%d count=%d uid=%s resource_version=%s digest_match=%t",
			revision, accountVersion, count, uid, resourceVersion, digest == initialDigest)
	}
	if err := repository.Bootstrap(ctx); err != nil {
		t.Fatalf("repeat provider credential reconciliation: %v", err)
	}
	repeatedRevision, repeatedAccountVersion, repeatedCount, repeatedUID, repeatedResourceVersion, repeatedDigest := readback()
	if repeatedRevision != revision || repeatedAccountVersion != accountVersion || repeatedCount != count ||
		repeatedUID != uid || repeatedResourceVersion != resourceVersion || repeatedDigest != digest {
		t.Fatal("repeated provider credential reconciliation was not idempotent")
	}
	if err := repository.ConfigureProviderCredential(ProviderCredentialConfig{
		SecretName:            "runtime-provider-openai-default-r1",
		SecretUID:             "10000000-0000-4000-8000-000000000003",
		SecretResourceVersion: "3",
		ContentSHA256:         strings.Repeat("f", 64),
	}); err != nil {
		t.Fatalf("configure drifted provider credential fixture: %v", err)
	}
	if err := repository.Bootstrap(ctx); err == nil {
		t.Fatal("provider credential content drift was accepted without an explicit revision")
	}
	finalRevision, finalAccountVersion, finalCount, finalUID, finalResourceVersion, finalDigest := readback()
	if finalRevision != revision || finalAccountVersion != accountVersion || finalCount != count ||
		finalUID != uid || finalResourceVersion != resourceVersion || finalDigest != digest {
		t.Fatal("rejected provider credential drift changed durable state")
	}
	if err := repository.ConfigureProviderCredential(ProviderCredentialConfig{
		SecretName:            "runtime-provider-openai-default-r1",
		SecretUID:             repairedUID,
		SecretResourceVersion: repairedResourceVersion,
		ContentSHA256:         initialDigest,
	}); err != nil {
		t.Fatalf("restore provider credential fixture: %v", err)
	}
}

// testSystemAssistantCorePromptUpgrade advances the shipped core-prompt revision by one and runs
// reconciliation twice in committed transactions with rollback cleanup. Readback requires the new
// prompt/revision, RECOVERING and matching desired revision, version two, two published core
// prompts and one upgrade audit. Attempting the previous shipped revision must fail. The component
// checks forward-only persisted upgrade and idempotency, without executing or declaring the
// assistant ready.
// testSystemAssistantCorePromptUpgrade повышает shipped core-prompt revision на один и дважды
// выполняет reconciliation в фиксируемых транзакциях с rollback cleanup. Readback требует новый
// prompt/revision, RECOVERING и совпадающую desired revision, version two, два опубликованных core
// prompts и один upgrade audit. Попытка прежней shipped revision должна завершиться ошибкой.
// Компонент проверяет сохранённое forward-only обновление и идемпотентность без исполнения
// ассистента или заявления его готовности.
func testSystemAssistantCorePromptUpgrade(t *testing.T, ctx context.Context, repository *Repository, pool *pgxpool.Pool) {
	t.Helper()
	upgrade := func(revision, prompt string) error {
		tx, err := pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if err := repository.reconcileSystemAssistantCorePrompt(ctx, tx, revision, prompt); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	currentNumber, valid := systemAssistantCoreRevisionNumber(systemassistant.CorePromptRevision)
	if !valid {
		t.Fatal("current core prompt revision is invalid")
	}
	upgradedRevision := fmt.Sprintf("system-assistant-core-v%d", currentNumber+1)
	const upgradedPrompt = "Platform-owned system assistant core prompt revision twenty two."
	if err := upgrade(upgradedRevision, upgradedPrompt); err != nil {
		t.Fatalf("upgrade core prompt: %v", err)
	}
	if err := upgrade(upgradedRevision, upgradedPrompt); err != nil {
		t.Fatalf("repeat core prompt upgrade: %v", err)
	}
	var revision, state, desiredRevision, prompt string
	var versionNumber, promptCount, auditCount int
	if err := pool.QueryRow(ctx, bootstrapComponentCorePromptUpgradeReadbackQuery).Scan(
		&revision,
		&state,
		&desiredRevision,
		&prompt,
		&versionNumber,
		&promptCount,
		&auditCount,
	); err != nil {
		t.Fatalf("read upgraded core prompt: %v", err)
	}
	if revision != upgradedRevision || state != "RECOVERING" || desiredRevision != upgradedRevision ||
		prompt != upgradedPrompt || versionNumber != 2 || promptCount != 2 || auditCount != 1 {
		t.Fatalf("unexpected upgraded core prompt: revision=%s state=%s desired=%s version=%d prompts=%d audits=%d", revision, state, desiredRevision, versionNumber, promptCount, auditCount)
	}
	if err := upgrade(systemassistant.CorePromptRevision, systemassistant.CorePrompt()); err == nil {
		t.Fatal("core prompt rollback was accepted")
	}
}

// testInteractionHealthRouting checks that the optional Mattermost definition exposes
// interaction-owned routing/readiness and eighteen capabilities, then creates a disconnected
// connection and seeds only a synthetic credential descriptor. A queued connection test must be
// invisible to generic integration claims and claimed once by the interaction worker. Completing
// the exact lease/fence/generation with a generic principal is Forbidden; the interaction
// principal produces CONNECTED. This verifies persisted routing/authority and completion metadata
// without contacting Mattermost or testing real credentials.
// testInteractionHealthRouting проверяет у optional Mattermost definition маршрут и readiness
// владельца interaction с восемнадцатью capabilities, затем создаёт disconnected connection и
// добавляет только синтетический credential descriptor. Поставленный connection test должен быть
// недоступен generic integration claims и однократно выдан interaction worker. Completion точного
// lease/fence/generation с generic principal запрещён Forbidden; interaction principal получает
// CONNECTED. Проверяет сохранённые routing/authority и completion metadata без обращения к
// Mattermost или проверки реальных credentials.
func testInteractionHealthRouting(t *testing.T, ctx context.Context, repository *Repository, pool *pgxpool.Pool) {
	t.Helper()
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.command.integrations.create",
	}, "control-api-gateway")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct optional interaction service: %v", err)
	}
	definitions, _, _, err := service.ListIntegrationDefinitions(ctx, owner, query.Filter{})
	if err != nil {
		t.Fatalf("list integration definitions: %v", err)
	}
	var mattermost *entity.IntegrationDefinition
	for index := range definitions {
		if definitions[index].Key == "mattermost" {
			mattermost = &definitions[index]
			break
		}
	}
	if mattermost == nil || mattermost.AdapterOwner != "interaction-gateway" ||
		mattermost.ExecutionRoute != "INTERACTION" || mattermost.AdapterReadiness != "READY" || len(mattermost.Capabilities) != 18 {
		t.Fatalf("Mattermost routing metadata is invalid: %#v", mattermost)
	}
	connection, err := service.Execute(ctx, command.Command{
		Kind: command.CreateConnection, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "interaction-connection-create"},
		Payload: command.ConnectionInput{DefinitionKey: "mattermost", Name: "Optional customer channel", PublicConfiguration: map[string]any{
			"base_url": "https://mattermost.example.test", "team_name": "customer-success", "channel_name": "ai-results",
		}},
	})
	if err != nil || connection.Connection == nil || connection.Connection.State != "NOT_CONNECTED" {
		t.Fatalf("create Mattermost connection: %v", err)
	}
	if _, err := pool.Exec(ctx, `WITH revision AS (
INSERT INTO control_plane.integration_credential_revisions
(ref,organization_id,connection_id,revision,secret_ref,secret_uid,secret_resource_version,content_sha256,created_by)
SELECT 'mattermost_test_credential',organization_id,id,1,'kodex-system/kodex-integration-credentials#test-token',gen_random_uuid(),'1',repeat('d',64),created_by
FROM control_plane.integration_connections WHERE ref=$1 RETURNING id,connection_id)
UPDATE control_plane.integration_connections connection SET credential_revision_id=revision.id,masked_credentials_state='CONFIGURED'
FROM revision WHERE connection.id=revision.connection_id`, connection.Connection.Ref); err != nil {
		t.Fatalf("seed Mattermost credential revision: %v", err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.TestConnection, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "interaction-connection-test", ExpectedVersion: &connection.Connection.Version},
		Payload:  command.ConnectionInput{Ref: connection.Connection.Ref}}); err != nil {
		t.Fatalf("start Mattermost health check: %v", err)
	}
	worker := func(workload, operation string) value.Principal {
		return resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: workload, Operation: operation}, workload)
	}
	generic := worker("integration-gateway", "platform.runtime.integration-tests.claim")
	claims, err := service.ClaimIntegrationConnectionTests(ctx, generic, "generic-mattermost-test", 32)
	if err != nil {
		t.Fatalf("generic health claim boundary: %v", err)
	}
	for _, claim := range claims {
		if stringMap(claim, "connectionRef") == connection.Connection.Ref {
			t.Fatal("generic worker claimed interaction health check")
		}
	}
	interaction := worker("interaction-gateway", "platform.interactions.connection-tests.claim")
	claims, err = service.ClaimIntegrationConnectionTests(ctx, interaction, "interaction-mattermost-test", 32)
	if err != nil || len(claims) != 1 || stringMap(claims[0], "connectionRef") != connection.Connection.Ref {
		t.Fatalf("interaction health claim: count=%d err=%v", len(claims), err)
	}
	claim := claims[0]
	completion := command.Command{Kind: command.CompleteConnectionTest, Principal: generic,
		Mutation: value.Mutation{IdempotencyKey: "interaction-health-completion"},
		Payload:  command.IntegrationConnectionTestInput{TestRef: stringMap(claim, "testRef"), LeaseRef: stringMap(claim, "leaseRef"), Fence: stringMap(claim, "fence"), Generation: claim["generation"].(int64), Success: true}}
	if _, err := service.Execute(ctx, completion); !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("generic worker completed interaction health check: %v", err)
	}
	completion.Principal = interaction
	if result, err := service.Execute(ctx, completion); err != nil || result.Connection == nil || result.Connection.State != "CONNECTED" {
		t.Fatalf("interaction health completion: %v", err)
	}
}

// testIntegrationConfigurationAndGrants checks typed integration definitions, closed capability
// risks and rejection of secret-like public fields, then creates a synthetic
// connection/project/agent. Direct fixture readiness enables grant OCC/target/capability checks,
// revoke/update/reenable and TESTING mutation restrictions. Disabling must cancel the pending test
// and revoke grants atomically. Deletion preserves a terminal snapshot and exact replay, rejects
// revoked/inexact/other-actor/tenant receipt reads, hides the deleted connection and records one
// matching audit/outbox event with a disabled tombstone. SQL arranges or observes component state;
// no external integration or real credentials are exercised.
// testIntegrationConfigurationAndGrants проверяет типизированные integration definitions, закрытые
// risk capabilities и запрет похожих на секреты public fields, затем создаёт синтетические
// connection/project/agent. Прямая тестовая готовность позволяет проверить OCC, target и
// capability grants, revoke/update/reenable и ограничения записи в TESTING. Выключение должно
// атомарно отменить ожидающий тест и отозвать grants. Удаление сохраняет terminal snapshot и exact
// replay, запрещает чтение receipt при отзыве полномочий, неточной version, другом actor/tenant,
// скрывает удалённый connection и фиксирует по одному подходящему audit/outbox event с disabled
// tombstone. SQL подготавливает или наблюдает компонентное состояние; внешняя интеграция и
// реальные credentials не используются.
func testIntegrationConfigurationAndGrants(t *testing.T, ctx context.Context, repository *Repository, pool *pgxpool.Pool) {
	t.Helper()
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.command.integrations.create",
	}, "control-api-gateway")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct integration service: %v", err)
	}
	definitions, _, actions, err := service.ListIntegrationDefinitions(ctx, owner, query.Filter{})
	if err != nil || len(definitions) != len(repository.integrationDefinitions) {
		t.Fatalf("list integration definitions: definitions=%d err=%v", len(definitions), err)
	}
	if !contains(actions, "CREATE_CONNECTION") {
		t.Fatalf("owner integration collection actions=%v, want CREATE_CONNECTION", actions)
	}
	for _, definition := range definitions {
		if len(definition.ConfigurationFields) == 0 {
			t.Fatalf("definition %s has no typed configuration fields", definition.Key)
		}
		for _, capability := range definition.Capabilities {
			if !contains([]string{"READ", "WRITE", "SENSITIVE", "DESTRUCTIVE"}, capability.Risk) {
				t.Fatalf("definition %s exposes unsupported risk %s", definition.Key, capability.Risk)
			}
		}
	}
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.CreateConnection, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "integration-invalid-configuration"},
		Payload: command.ConnectionInput{DefinitionKey: "github", Name: "Unsafe connection", PublicConfiguration: map[string]any{"owner": "example", "repository": "knowledge", "token": "must-not-enter-browser-contract"}},
	}); !errors.Is(err, domainerrs.ErrInvalid) {
		t.Fatalf("unknown or secret-like public configuration field accepted: %v", err)
	}
	created, err := service.Execute(ctx, command.Command{
		Kind: command.CreateConnection, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "integration-synthetic-create"},
		Payload: command.ConnectionInput{DefinitionKey: "synthetic", Name: "Synthetic journal", PublicConfiguration: map[string]any{"journal": "component-main"}},
	})
	if err != nil || created.Connection == nil || created.Connection.MaskedCredentialsState != "CONFIGURED" || created.Connection.State != "NOT_CONNECTED" || len(created.Connection.Capabilities) != 2 {
		t.Fatalf("create integration connection: connection=%#v err=%v", created.Connection, err)
	}
	project, err := service.Execute(ctx, command.Command{
		Kind: command.CreateProject, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "integration-project-create"},
		Payload: command.ProjectInput{Name: "Sales enablement", Purpose: "Prepare customer knowledge", Language: "en"},
	})
	if err != nil || project.Project == nil {
		t.Fatalf("create integration project: project=%#v err=%v", project.Project, err)
	}
	agent := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref, "integration-agent-create", "Sales knowledge curator")
	var connectedVersion int64
	if err := pool.QueryRow(ctx, bootstrapComponentConnectIntegrationQuery, created.Connection.Ref).Scan(&connectedVersion); err != nil {
		t.Fatalf("materialize tested integration fixture: %v", err)
	}
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.ChangeIntegrationGrant, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "integration-grant-stale", ExpectedVersion: &created.Connection.Version},
		Payload: command.IntegrationGrantInput{ApprovalPolicy: "NONE", ConnectionRef: created.Connection.Ref, CapabilityKey: "synthetic.journal.read", AgentRef: agent.Ref, Enabled: true},
	}); !errors.Is(err, domainerrs.ErrVersionMismatch) {
		t.Fatalf("stale integration connection version accepted: %v", err)
	}
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.ChangeIntegrationGrant, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "integration-grant-two-targets", ExpectedVersion: &connectedVersion},
		Payload: command.IntegrationGrantInput{ApprovalPolicy: "NONE", ConnectionRef: created.Connection.Ref, CapabilityKey: "synthetic.journal.read", AgentRef: agent.Ref, WorkflowRef: "wfl_forged", Enabled: true},
	}); !errors.Is(err, domainerrs.ErrInvalid) {
		t.Fatalf("grant with two targets accepted: %v", err)
	}
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.ChangeIntegrationGrant, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "integration-grant-unknown-target", ExpectedVersion: &connectedVersion},
		Payload: command.IntegrationGrantInput{ApprovalPolicy: "NONE", ConnectionRef: created.Connection.Ref, CapabilityKey: "synthetic.journal.read", AgentRef: "agt_foreign", Enabled: true},
	}); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("unknown integration target accepted: %v", err)
	}
	granted, err := service.Execute(ctx, command.Command{
		Kind: command.ChangeIntegrationGrant, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "integration-grant-create", ExpectedVersion: &connectedVersion},
		Payload: command.IntegrationGrantInput{ApprovalPolicy: "NONE", ConnectionRef: created.Connection.Ref, CapabilityKey: "synthetic.journal.read", AgentRef: agent.Ref, Enabled: true},
	})
	if err != nil || granted.Connection == nil || granted.Connection.Version != connectedVersion+1 || len(granted.Connection.Grants) != 1 || granted.Connection.Grants[0].TargetName != agent.Name || !granted.Connection.Grants[0].Enabled {
		t.Fatalf("create authoritative integration grant: connection=%#v err=%v", granted.Connection, err)
	}
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.ChangeIntegrationGrant, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "integration-grant-unknown-capability", ExpectedVersion: &granted.Connection.Version},
		Payload: command.IntegrationGrantInput{ApprovalPolicy: "NONE", ConnectionRef: created.Connection.Ref, CapabilityKey: "github.admin", AgentRef: agent.Ref, Enabled: true},
	}); !errors.Is(err, domainerrs.ErrInvalid) {
		t.Fatalf("unknown integration capability accepted: %v", err)
	}
	revoked, err := service.Execute(ctx, command.Command{
		Kind: command.ChangeIntegrationGrant, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "integration-grant-revoke", ExpectedVersion: &granted.Connection.Version},
		Payload: command.IntegrationGrantInput{ApprovalPolicy: "NONE", ConnectionRef: created.Connection.Ref, CapabilityKey: "synthetic.journal.read", AgentRef: agent.Ref, Enabled: false},
	})
	if err != nil || revoked.Connection == nil || len(revoked.Connection.Grants) != 1 || revoked.Connection.Grants[0].Enabled {
		t.Fatalf("revoke integration grant: connection=%#v err=%v", revoked.Connection, err)
	}
	updateVersion := revoked.Connection.Version
	updated, err := service.Execute(ctx, command.Command{
		Kind: command.UpdateConnection, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "integration-update", ExpectedVersion: &updateVersion},
		Payload: command.ConnectionInput{Ref: created.Connection.Ref, Name: "Updated synthetic journal",
			PublicConfiguration: map[string]any{"journal": "component-updated"}},
	})
	if err != nil || updated.Connection == nil || updated.Connection.Version != updateVersion+1 ||
		updated.Connection.Name != "Updated synthetic journal" || updated.Connection.PublicConfiguration["journal"] != "component-updated" ||
		len(updated.Connection.Grants) != 1 || updated.Connection.Grants[0].Enabled {
		t.Fatalf("update integration connection: connection=%#v err=%v", updated.Connection, err)
	}
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.UpdateConnection, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "integration-update-stale", ExpectedVersion: &updateVersion},
		Payload: command.ConnectionInput{Ref: created.Connection.Ref, Name: "Stale synthetic journal",
			PublicConfiguration: map[string]any{"journal": "component-stale"}},
	}); !errors.Is(err, domainerrs.ErrVersionMismatch) {
		t.Fatalf("stale integration update was accepted: %v", err)
	}
	var reenableVersion int64
	if err := pool.QueryRow(ctx, bootstrapComponentConnectIntegrationQuery, updated.Connection.Ref).Scan(&reenableVersion); err != nil {
		t.Fatalf("materialize updated integration fixture: %v", err)
	}
	reenabledGrant, err := service.Execute(ctx, command.Command{
		Kind: command.ChangeIntegrationGrant, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "integration-grant-reenable", ExpectedVersion: &reenableVersion},
		Payload: command.IntegrationGrantInput{ApprovalPolicy: "NONE", ConnectionRef: created.Connection.Ref,
			CapabilityKey: "synthetic.journal.read", AgentRef: agent.Ref, Enabled: true},
	})
	if err != nil || reenabledGrant.Connection == nil || len(reenabledGrant.Connection.Grants) != 1 || !reenabledGrant.Connection.Grants[0].Enabled {
		t.Fatalf("reenable integration grant: connection=%#v err=%v", reenabledGrant.Connection, err)
	}
	testVersion := reenabledGrant.Connection.Version
	testing, err := service.Execute(ctx, command.Command{
		Kind: command.TestConnection, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "integration-test-before-disable", ExpectedVersion: &testVersion},
		Payload:  command.ConnectionInput{Ref: created.Connection.Ref},
	})
	if err != nil || testing.Connection == nil || testing.Connection.State != "TESTING" {
		t.Fatalf("queue integration test before disable: connection=%#v err=%v", testing.Connection, err)
	}
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.UpdateConnection, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "integration-update-testing", ExpectedVersion: &testing.Connection.Version},
		Payload: command.ConnectionInput{Ref: created.Connection.Ref, Name: "Testing synthetic journal",
			PublicConfiguration: map[string]any{"journal": "component-testing"}},
	}); !errors.Is(err, domainerrs.ErrConflict) {
		t.Fatalf("testing integration connection accepted update: %v", err)
	}
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.DeleteConnection, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "integration-delete-active", ExpectedVersion: &testing.Connection.Version},
		Payload:  command.ConnectionInput{Ref: created.Connection.Ref},
	}); !errors.Is(err, domainerrs.ErrConflict) {
		t.Fatalf("active integration connection was deleted: %v", err)
	}
	disableVersion := testing.Connection.Version
	disabled, err := service.Execute(ctx, command.Command{
		Kind: command.SetConnectionEnabled, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "integration-disable-for-delete", ExpectedVersion: &disableVersion},
		Payload:  command.ConnectionInput{Ref: created.Connection.Ref, Enabled: false},
	})
	if err != nil || disabled.Connection == nil || disabled.Connection.State != "DISABLED" || disabled.Connection.Enabled ||
		len(disabled.Connection.Grants) != 1 || disabled.Connection.Grants[0].Enabled {
		t.Fatalf("disable integration connection atomically: connection=%#v err=%v", disabled.Connection, err)
	}
	var activeTests, cancelledTests, enabledGrants int64
	if err := pool.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE test.state IN ('DUE', 'CLAIMED')),
       count(*) FILTER (WHERE test.state = 'CANCELLED'),
       (SELECT count(*) FROM control_plane.integration_grants grant_row
        WHERE grant_row.connection_id = connection.id AND grant_row.enabled)
FROM control_plane.integration_connections connection
LEFT JOIN control_plane.integration_connection_tests test ON test.connection_id = connection.id
WHERE connection.ref = $1
GROUP BY connection.id`, created.Connection.Ref).Scan(&activeTests, &cancelledTests, &enabledGrants); err != nil ||
		activeTests != 0 || cancelledTests != 1 || enabledGrants != 0 {
		t.Fatalf("disable dependency readback: active_tests=%d cancelled_tests=%d enabled_grants=%d err=%v",
			activeTests, cancelledTests, enabledGrants, err)
	}
	deleteVersion := disabled.Connection.Version
	deleteCommand := command.Command{
		Kind: command.DeleteConnection, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "integration-delete", ExpectedVersion: &deleteVersion},
		Payload:  command.ConnectionInput{Ref: created.Connection.Ref},
	}
	assertRevokedDelete := prepareDeletedReceiptAuthorityFixture(t, ctx, repository, service, owner, &deleteCommand, "INTEGRATION", created.Connection.Ref, "", "integration.manage")
	visibleBeforeDelete, err := service.GetIntegrationConnection(ctx, deleteCommand.Principal, created.Connection.Ref)
	if err != nil {
		t.Fatalf("read deleting actor projection: %v", err)
	}
	deleted, err := service.Execute(ctx, deleteCommand)
	if err != nil || deleted.Connection == nil || deleted.Connection.State != "DELETED" ||
		deleted.Connection.LifecycleState != "DELETED" || deleted.Connection.Version != deleteVersion+1 ||
		deleted.Connection.Ref != disabled.Connection.Ref || deleted.Connection.Name != disabled.Connection.Name ||
		deleted.Connection.DefinitionKey != disabled.Connection.DefinitionKey ||
		deleted.Connection.DefinitionVersion != disabled.Connection.DefinitionVersion ||
		deleted.Connection.DefinitionDigest != disabled.Connection.DefinitionDigest ||
		!reflect.DeepEqual(deleted.Connection.PublicConfiguration, disabled.Connection.PublicConfiguration) ||
		!reflect.DeepEqual(deleted.Connection.Capabilities, disabled.Connection.Capabilities) ||
		!reflect.DeepEqual(deleted.Connection.Grants, visibleBeforeDelete.Grants) ||
		deleted.Connection.CreatedAt != disabled.Connection.CreatedAt || deleted.Connection.UpdatedAt.Before(disabled.Connection.UpdatedAt) ||
		len(deleted.Connection.NextActions) != 0 {
		t.Fatalf("delete integration terminal snapshot: connection=%#v err=%v", deleted.Connection, err)
	}
	replayedDelete, err := service.Execute(ctx, deleteCommand)
	if err != nil || !reflect.DeepEqual(replayedDelete.Connection, deleted.Connection) {
		t.Fatalf("replay integration delete: replay=%#v deleted=%#v err=%v", replayedDelete.Connection, deleted.Connection, err)
	}
	wrongDeleteVersion := deleted.Connection.Version
	assertRevokedDelete()
	wrongMutation := deleteCommand
	wrongMutation.Mutation.ExpectedVersion = &wrongDeleteVersion
	if replay, err := service.Execute(ctx, wrongMutation); !errors.Is(err, domainerrs.ErrNotFound) || replay.Connection != nil {
		t.Fatalf("inexact integration delete replay bypassed masking: replay=%#v err=%v", replay.Connection, err)
	}
	otherActorCommand := deleteCommand
	if err := pool.QueryRow(ctx, `
INSERT INTO control_plane.subjects
    (organization_id, ref, issuer, external_subject_digest, display_name)
VALUES ($1::uuid, 'usr_delete_replay_actor', 'component.test', repeat('d', 64), 'Delete replay alternate actor')
RETURNING id::text`, owner.AuthorityTenant).Scan(&otherActorCommand.Principal.ActorID); err != nil {
		t.Fatalf("create alternate integration actor identity: %v", err)
	}
	if replay, err := service.Execute(ctx, otherActorCommand); !errors.Is(err, domainerrs.ErrNotFound) || replay.Connection != nil {
		t.Fatalf("other actor received integration delete receipt: replay=%#v err=%v", replay.Connection, err)
	}
	otherTenantCommand := deleteCommand
	otherTenantCommand.Principal.AuthorityTenant = "ffffffff-ffff-4fff-8fff-ffffffffffff"
	if replay, err := service.Execute(ctx, otherTenantCommand); err == nil || replay.Connection != nil {
		t.Fatalf("other tenant received integration delete receipt: replay=%#v err=%v", replay.Connection, err)
	}
	if readback, err := service.GetIntegrationConnection(ctx, owner, created.Connection.Ref); !errors.Is(err, domainerrs.ErrNotFound) || readback.Ref != "" {
		t.Fatalf("deleted integration remained get-eligible: connection=%#v err=%v", readback, err)
	}
	connections, _, err := service.ListIntegrationConnections(ctx, owner, query.Filter{DefinitionKey: "synthetic"})
	if err != nil {
		t.Fatalf("list integrations after delete: %v", err)
	}
	for _, connection := range connections {
		if connection.Ref == created.Connection.Ref {
			t.Fatalf("deleted integration remained list-eligible: %#v", connection)
		}
	}
	var lifecycleState, operationalState string
	var connectionEnabled bool
	var storedVersion, deleteAuditCount, deleteEventCount int64
	if err := pool.QueryRow(ctx, `
SELECT connection.lifecycle_state, connection.state, connection.enabled, connection.version,
       (SELECT count(*) FROM control_plane.audit_events audit
        WHERE audit.resource_ref = connection.ref AND audit.action = 'controlplane.delete_integration_connection'),
       (SELECT count(*) FROM control_plane.outbox_events event
        WHERE convert_from(event.payload, 'UTF8')::jsonb ->> 'eventName' = 'INTEGRATION_CONNECTION_CHANGED'
          AND convert_from(event.payload, 'UTF8')::jsonb ->> 'aggregateRef' = connection.ref
          AND (convert_from(event.payload, 'UTF8')::jsonb ->> 'aggregateVersion')::bigint = connection.version
          AND convert_from(event.payload, 'UTF8')::jsonb #>> '{data,state}' = 'DELETED'
          AND convert_from(event.payload, 'UTF8')::jsonb #>> '{data,safeSummary}' = 'i18n:INTEGRATION_CONNECTION_DELETED')
FROM control_plane.integration_connections connection
WHERE connection.ref = $1`, created.Connection.Ref).Scan(
		&lifecycleState, &operationalState, &connectionEnabled, &storedVersion, &deleteAuditCount, &deleteEventCount,
	); err != nil || lifecycleState != "DELETED" || operationalState != "DISABLED" || connectionEnabled ||
		storedVersion != deleted.Connection.Version || deleteAuditCount != 1 || deleteEventCount != 1 {
		t.Fatalf("integration delete readback: lifecycle=%q state=%q enabled=%t version=%d audits=%d events=%d err=%v",
			lifecycleState, operationalState, connectionEnabled, storedVersion, deleteAuditCount, deleteEventCount, err)
	}
}

// testIntegrationEffectLifecycle creates separate READ/NONE and WRITE/HUMAN_EACH_EFFECT grants and
// proves pinned runtime materialization plus isolation between integration and interaction
// workers. Reads run without a gate; rejected writes create no receipt and keep the root graph
// running until explicit cleanup. Approval permits one claimed write with exact
// effect/input/response digests; matching duplicate completion preserves one receipt and changed
// digest is Invalid. Both explicit unknown outcome and expired lease recover only through
// RECOVER_READ_ONLY, then become terminal and unclaimable. Grant revocation blocks queued reads;
// gate single/list/event/receipt paths retain exact intent and signed project masking. All results
// are synthetic completion metadata, not executed external effects.
// testIntegrationEffectLifecycle создаёт раздельные READ/NONE и WRITE/HUMAN_EACH_EFFECT grants и
// проверяет закреплённую runtime materialization с изоляцией integration и interaction workers.
// Чтение проходит без gate; rejected write не создаёт receipt и оставляет root graph активным до
// явной очистки. Approval допускает один claimed write с точными effect/input/response digests;
// совпадающий повтор completion сохраняет один receipt, изменённый digest даёт Invalid. Явный
// unknown outcome и истёкший lease восстанавливаются только через RECOVER_READ_ONLY, затем
// становятся terminal и недоступны claim. Отзыв grant блокирует queued read;
// single/list/event/receipt пути gate сохраняют точный intent и signed project masking. Все
// результаты являются синтетическими completion metadata, а не исполненными внешними эффектами.
func testIntegrationEffectLifecycle(t *testing.T, ctx context.Context, repository *Repository, pool *pgxpool.Pool) {
	t.Helper()
	owner, runtimeWorker, gateway := resolveIntegrationEffectTestPrincipals(t, ctx, repository)
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	created, err := service.Execute(ctx, command.Command{
		Kind: command.CreateConnection, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "integration-effect-connection"},
		Payload: command.ConnectionInput{DefinitionKey: "synthetic", Name: "Effect journal", PublicConfiguration: map[string]any{"journal": "effect-main"}},
	})
	if err != nil || created.Connection == nil {
		t.Fatalf("create effect connection: connection=%#v err=%v", created.Connection, err)
	}
	var connectedVersion int64
	if err := pool.QueryRow(ctx, bootstrapComponentConnectIntegrationQuery, created.Connection.Ref).Scan(&connectedVersion); err != nil {
		t.Fatal(err)
	}
	project, err := service.Execute(ctx, command.Command{
		Kind: command.CreateProject, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "integration-effect-project"},
		Payload: command.ProjectInput{Name: "Integration effects", Purpose: "Exercise protected effects", Language: "en"},
	})
	if err != nil || project.Project == nil {
		t.Fatalf("create effect project: project=%#v err=%v", project.Project, err)
	}
	agent := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref, "integration-effect-agent", "Integration operator")
	readGranted, err := service.Execute(ctx, command.Command{
		Kind: command.ChangeIntegrationGrant, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "integration-effect-read-grant", ExpectedVersion: &connectedVersion},
		Payload:  command.IntegrationGrantInput{ApprovalPolicy: "NONE", ConnectionRef: created.Connection.Ref, CapabilityKey: "synthetic.journal.read", AgentRef: agent.Ref, Enabled: true},
	})
	if err != nil || readGranted.Connection == nil || len(readGranted.Connection.Grants) != 1 ||
		readGranted.Connection.Grants[0].Risk != "READ" || readGranted.Connection.Grants[0].ApprovalPolicy != "NONE" {
		t.Fatalf("create read grant: connection=%#v err=%v", readGranted.Connection, err)
	}
	granted, err := service.Execute(ctx, command.Command{
		Kind: command.ChangeIntegrationGrant, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "integration-effect-write-grant", ExpectedVersion: &readGranted.Connection.Version},
		Payload:  command.IntegrationGrantInput{ApprovalPolicy: "HUMAN_EACH_EFFECT", ConnectionRef: created.Connection.Ref, CapabilityKey: "synthetic.journal.write", AgentRef: agent.Ref, Enabled: true},
	})
	var writeGrant *entity.IntegrationGrant
	if granted.Connection != nil {
		for index := range granted.Connection.Grants {
			if granted.Connection.Grants[index].CapabilityKey == "synthetic.journal.write" {
				writeGrant = &granted.Connection.Grants[index]
				break
			}
		}
	}
	if err != nil || granted.Connection == nil || len(granted.Connection.Grants) != 2 || writeGrant == nil ||
		writeGrant.Risk != "WRITE" || writeGrant.ApprovalPolicy != "HUMAN_EACH_EFFECT" {
		t.Fatalf("create write grant: connection=%#v err=%v", granted.Connection, err)
	}
	rejectedRun, err := service.Execute(ctx, command.Command{
		Kind: command.LaunchRun, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "integration-effect-run"},
		Payload: command.LaunchRunInput{ProjectRef: project.Project.Ref, Title: "Read and reject journal write", Task: "Read the journal and request one rejected write.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}},
	})
	if err != nil || rejectedRun.Run == nil {
		t.Fatalf("launch rejected effect run: run=%#v err=%v", rejectedRun.Run, err)
	}
	rejectedExecutionResult, err := service.Execute(ctx, command.Command{
		Kind: command.ClaimExecution, Principal: runtimeWorker, Mutation: value.Mutation{IdempotencyKey: "integration-effect-runtime-claim"},
		Payload: command.LeaseInput{WorkloadInstance: "runtime-integration-effect", Limit: 1},
	})
	if err != nil || len(rejectedExecutionResult.RuntimeItems) != 1 ||
		stringMap(rejectedExecutionResult.RuntimeItems[0], "runRef") != rejectedRun.Run.Ref {
		t.Fatalf("claim rejected effect runtime: claims=%d err=%v", len(rejectedExecutionResult.RuntimeItems), err)
	}
	rejectedExecution := rejectedExecutionResult.RuntimeItems[0]
	integrationGrants, ok := rejectedExecution["integrationGrants"].([]map[string]string)
	testClaimedIntegrationGrantDigestPins(t, rejectedExecution)
	if !ok || len(integrationGrants) != 2 ||
		integrationGrants[0]["capabilityKey"] != "synthetic.journal.read" ||
		integrationGrants[1]["capabilityKey"] != "synthetic.journal.write" {
		t.Fatalf("claimed runtime lost integration grants: %#v", rejectedExecution["integrationGrants"])
	}
	readResolved, err := service.ResolveIntegrationInvocation(ctx, runtimeWorker, map[string]string{
		"run_ref": stringMap(rejectedExecution, "runRef"), "node_ref": stringMap(rejectedExecution, "nodeRef"),
		"connection_ref": created.Connection.Ref, "capability_key": "synthetic.journal.read",
		"idempotency_key": "integration-effect-read-invocation",
	}, map[string]any{})
	if err != nil || stringMap(readResolved, "state") != "READY" || stringMap(readResolved, "gateRef") != "" {
		t.Fatalf("resolve read invocation without gate: result=%#v err=%v", readResolved, err)
	}
	interactionWorker := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "interaction-gateway", Operation: "platform.interactions.invocations.claim",
	}, "interaction-gateway")
	if claims, err := service.ClaimIntegrationInvocations(ctx, interactionWorker, "interaction-isolation", 1); err != nil || len(claims) != 0 {
		t.Fatalf("interaction workload claimed managed invocation: %d %v", len(claims), err)
	}
	readClaims, err := service.ClaimIntegrationInvocations(ctx, gateway, "integration-gateway-component", 1)
	if err != nil || len(readClaims) != 1 || stringMap(readClaims[0], "capabilityKey") != "synthetic.journal.read" {
		t.Fatalf("claim read invocation without gate: claims=%#v err=%v", readClaims, err)
	}
	readClaim := readClaims[0]
	if _, err := service.Execute(ctx, command.Command{Kind: command.CompleteIntegrationInvocation, Principal: interactionWorker,
		Mutation: value.Mutation{IdempotencyKey: "interaction-wrong-workload-complete"},
		Payload: command.IntegrationInvocationInput{InvocationRef: stringMap(readClaim, "invocationRef"), LeaseRef: stringMap(readClaim, "leaseRef"),
			Fence: stringMap(readClaim, "fence"), Generation: readClaim["generation"].(int64)},
	}); !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("interaction workload completed managed claim with disclosed fence: %v", err)
	}
	readSummary := `{"journal":"effect-main","effect_key":"` + stringMap(readClaim, "effectKey") + `","sequence":0,"value":"","count":0}`
	readResponseDigest := sha256.Sum256([]byte(readSummary))
	if completedRead, err := service.Execute(ctx, command.Command{
		Kind: command.CompleteIntegrationInvocation, Principal: gateway,
		Mutation: value.Mutation{IdempotencyKey: "integration-effect-read-complete"},
		Payload: command.IntegrationInvocationInput{
			InvocationRef: stringMap(readClaim, "invocationRef"), LeaseRef: stringMap(readClaim, "leaseRef"),
			Fence: stringMap(readClaim, "fence"), Generation: readClaim["generation"].(int64), Success: true,
			ResultSummary: readSummary, EffectKey: stringMap(readClaim, "effectKey"), InputDigest: stringMap(readClaim, "inputDigest"),
			ProviderEffectRef: "synthetic-journal:effect-main", ResponseDigest: hex.EncodeToString(readResponseDigest[:]),
		},
	}); err != nil || completedRead.Run == nil {
		t.Fatalf("complete read invocation: result=%#v err=%v", completedRead.Run, err)
	}
	rejected, err := service.ResolveIntegrationInvocation(ctx, runtimeWorker, map[string]string{
		"run_ref": stringMap(rejectedExecution, "runRef"), "node_ref": stringMap(rejectedExecution, "nodeRef"),
		"connection_ref": created.Connection.Ref, "capability_key": "synthetic.journal.write",
		"idempotency_key": "integration-effect-rejected-invocation",
	}, map[string]any{"value": "rejected-value"})
	if err != nil || stringMap(rejected, "state") != "WAITING_APPROVAL" || stringMap(rejected, "gateRef") == "" {
		t.Fatalf("resolve rejected invocation: result=%#v err=%v", rejected, err)
	}
	beforeRejection, err := service.ClaimIntegrationInvocations(ctx, gateway, "integration-gateway-component", 1)
	if err != nil || len(beforeRejection) != 0 {
		t.Fatalf("claim write before rejected Human Gate: claims=%#v err=%v", beforeRejection, err)
	}
	gateVersion := int64(1)
	openGate, gateErr := service.GetOwnerGate(ctx, owner, stringMap(rejected, "gateRef"))
	if gateErr != nil || openGate.IntegrationIntent == nil || openGate.IntegrationIntent.ConnectionRef != created.Connection.Ref || len(openGate.DecisionConsequences) != 3 {
		t.Fatalf("integration gate preview missing: err=%v", gateErr)
	}
	rejection, err := service.Execute(ctx, command.Command{
		Kind: command.ResolveOwnerGate, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "integration-effect-reject", ExpectedVersion: &gateVersion},
		Payload:  command.GateResolutionInput{GateRef: stringMap(rejected, "gateRef"), Decision: "REJECT", Comment: "Reject exact journal write"},
	})
	if err != nil || rejection.Gate == nil || rejection.Gate.State != "REJECTED" || rejection.Run == nil || rejection.Run.State != "RUNNING" {
		t.Fatalf("reject integration effect: gate=%#v run=%#v err=%v", rejection.Gate, rejection.Run, err)
	}
	if rejection.Graph == nil || graphNodeState(rejection.Graph.Nodes, "ROOT_PROCESS") != "RUNNING" {
		t.Fatalf("rejected integration effect terminated the active root graph: %#v", rejection.Graph)
	}
	if rejection.Gate.IntegrationIntent == nil || rejection.Event == nil || rejection.Event.Delta.Gate == nil || rejection.Event.Delta.Gate.IntegrationIntent == nil || rejection.Gate.DecisionConsequences[1].TerminalForRun {
		t.Fatal("resolved integration gate lost intent or changed consequence")
	}
	replayedGate, replayErr := service.Execute(ctx, command.Command{Kind: command.ResolveOwnerGate, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "integration-effect-reject", ExpectedVersion: &gateVersion},
		Payload:  command.GateResolutionInput{GateRef: stringMap(rejected, "gateRef"), Decision: "REJECT", Comment: "Reject exact journal write"}})
	if replayErr != nil || replayedGate.Gate == nil || replayedGate.Gate.IntegrationIntent == nil {
		t.Fatalf("gate receipt lost intent: %v", replayErr)
	}
	gatePage, _, _, pageErr := service.ListOwnerGates(ctx, owner, query.Filter{State: "REJECTED", Page: query.Page{Size: 100}})
	if pageErr != nil {
		t.Fatal(pageErr)
	}
	foundGate := false
	for _, gate := range gatePage {
		if gate.Ref == openGate.Ref {
			foundGate = gate.IntegrationIntent != nil && gate.IntegrationIntent.EffectKey == openGate.IntegrationIntent.EffectKey
		}
	}
	if !foundGate {
		t.Fatal("terminal gate list lost exact intent")
	}
	testGateIntentReadBoundary(t, ctx, repository, owner, *rejection.Gate)
	projectBound := owner
	otherProject, otherErr := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "gate-signed-project"}, Payload: command.ProjectInput{Name: "Other gate project", Purpose: "Signed project boundary", Language: "en"}})
	if otherErr != nil || otherProject.Project == nil {
		t.Fatalf("create signed project fixture: %v", otherErr)
	}
	projectBound.ProjectRef = gateTestProjectID(t, ctx, repository, owner, otherProject.Project.Ref)
	if _, err := service.GetOwnerGate(ctx, projectBound, openGate.Ref); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("signed project single gate allowed: %v", err)
	}
	hiddenGates, hiddenTotal, _, err := service.ListOwnerGates(ctx, projectBound, query.Filter{Page: query.Page{Size: 20}})
	if err != nil || len(hiddenGates) != 0 || hiddenTotal != 0 {
		t.Fatalf("signed project gate count leaked: total=%d err=%v", hiddenTotal, err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.ResolveOwnerGate, Principal: projectBound,
		Mutation: value.Mutation{IdempotencyKey: "integration-effect-reject", ExpectedVersion: &gateVersion},
		Payload:  command.GateResolutionInput{GateRef: openGate.Ref, Decision: "REJECT", Comment: "Reject exact journal write"}}); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("signed project gate receipt allowed: %v", err)
	}
	gateEvents, _, _, eventErr := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: openGate.RunRef, Page: query.Page{Size: 100}})
	if eventErr != nil {
		t.Fatalf("integration gate event read: %v", eventErr)
	}
	for _, event := range gateEvents {
		if event.Delta.Gate != nil && event.Delta.Gate.Ref == openGate.Ref && event.Delta.Gate.IntegrationIntent == nil {
			t.Fatal("gate event lost intent")
		}
	}
	afterRejection, err := service.ClaimIntegrationInvocations(ctx, gateway, "integration-gateway-component", 1)
	if err != nil || len(afterRejection) != 0 {
		t.Fatalf("claim rejected effect: claims=%#v err=%v", afterRejection, err)
	}
	rejectedReadback, err := service.GetIntegrationInvocation(ctx, runtimeWorker, stringMap(rejected, "invocationRef"))
	if err != nil || stringMap(rejectedReadback, "state") != "REJECTED" ||
		stringMap(rejectedReadback, "safeErrorCode") != "INTEGRATION_REJECTED_BY_OWNER" || stringMap(rejectedReadback, "effectReceiptRef") != "" {
		t.Fatalf("read rejected invocation without effect: result=%#v err=%v", rejectedReadback, err)
	}
	var rejectedReceiptCount int
	var rejectedEffectKey string
	if err := pool.QueryRow(ctx, bootstrapComponentIntegrationInvocationEffectKeyQuery, stringMap(rejected, "invocationRef")).Scan(&rejectedEffectKey); err != nil {
		t.Fatalf("read rejected effect key: %v", err)
	}
	if err := pool.QueryRow(ctx, bootstrapComponentEffectReceiptCountQuery, rejectedEffectKey).Scan(&rejectedReceiptCount); err != nil || rejectedReceiptCount != 0 {
		t.Fatalf("rejected effect receipt count=%d err=%v", rejectedReceiptCount, err)
	}
	currentRejectedRun, err := service.GetRun(ctx, owner, rejectedRun.Run.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.CancelRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "integration-rejected-phase-cleanup", ExpectedVersion: &currentRejectedRun.Version},
		Payload:  command.RunCommandInput{RunRef: currentRejectedRun.Ref, Reason: "Rejected effect fixture phase completed"},
	}); err != nil {
		t.Fatalf("close rejected phase before provider reuse: %v", err)
	}

	launched, err := service.Execute(ctx, command.Command{
		Kind: command.LaunchRun, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "integration-effect-approved-run"},
		Payload: command.LaunchRunInput{ProjectRef: project.Project.Ref, Title: "Approve journal write", Task: "Write one bounded journal entry after approval.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}},
	})
	if err != nil || launched.Run == nil {
		t.Fatalf("launch approved effect run: run=%#v err=%v", launched.Run, err)
	}
	approvedExecutionResult, err := service.Execute(ctx, command.Command{
		Kind: command.ClaimExecution, Principal: runtimeWorker, Mutation: value.Mutation{IdempotencyKey: "integration-effect-approved-runtime-claim"},
		Payload: command.LeaseInput{WorkloadInstance: "runtime-integration-effect", Limit: 1},
	})
	if err != nil || len(approvedExecutionResult.RuntimeItems) != 1 ||
		stringMap(approvedExecutionResult.RuntimeItems[0], "runRef") != launched.Run.Ref {
		t.Fatalf("claim approved effect runtime: claims=%d err=%v", len(approvedExecutionResult.RuntimeItems), err)
	}
	execution := approvedExecutionResult.RuntimeItems[0]
	resolved, err := service.ResolveIntegrationInvocation(ctx, runtimeWorker, map[string]string{
		"run_ref": stringMap(execution, "runRef"), "node_ref": stringMap(execution, "nodeRef"),
		"connection_ref": created.Connection.Ref, "capability_key": "synthetic.journal.write",
		"idempotency_key": "integration-effect-approved-invocation",
	}, map[string]any{"value": strings.Repeat("v", 3000)})
	if err != nil || stringMap(resolved, "state") != "WAITING_APPROVAL" || stringMap(resolved, "gateRef") == "" {
		t.Fatalf("resolve protected invocation: result=%#v err=%v", resolved, err)
	}
	beforeApproval, err := service.ClaimIntegrationInvocations(ctx, gateway, "integration-gateway-component", 1)
	if err != nil || len(beforeApproval) != 0 {
		t.Fatalf("claim before Human Gate: claims=%#v err=%v", beforeApproval, err)
	}
	approved, err := service.Execute(ctx, command.Command{
		Kind: command.ResolveOwnerGate, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "integration-effect-approve", ExpectedVersion: &gateVersion},
		Payload:  command.GateResolutionInput{GateRef: stringMap(resolved, "gateRef"), Decision: "APPROVE", Comment: "Approved exact journal write"},
	})
	if err != nil || approved.Gate == nil || approved.Gate.State != "APPROVED" || approved.Run == nil || approved.Run.State != "RUNNING" {
		t.Fatalf("approve integration effect: gate=%#v run=%#v err=%v", approved.Gate, approved.Run, err)
	}
	claims, err := service.ClaimIntegrationInvocations(ctx, gateway, "integration-gateway-component", 1)
	if err != nil || len(claims) != 1 {
		t.Fatalf("claim approved effect: claims=%#v err=%v", claims, err)
	}
	claim := claims[0]
	resultSummary := `{"journal":"effect-main","effect_key":"` + stringMap(claim, "effectKey") + `","sequence":1,"value":"` + strings.Repeat("v", 3000) + `","count":1}`
	responseDigest := sha256.Sum256([]byte(resultSummary))
	completion := command.IntegrationInvocationInput{
		InvocationRef: stringMap(claim, "invocationRef"), LeaseRef: stringMap(claim, "leaseRef"),
		Fence: stringMap(claim, "fence"), Generation: claim["generation"].(int64), Success: true,
		ResultSummary: resultSummary, EffectKey: stringMap(claim, "effectKey"), InputDigest: stringMap(claim, "inputDigest"),
		ProviderEffectRef: "synthetic-journal:effect-main:1", ResponseDigest: hex.EncodeToString(responseDigest[:]),
	}
	completed, err := service.Execute(ctx, command.Command{
		Kind: command.CompleteIntegrationInvocation, Principal: gateway,
		Mutation: value.Mutation{IdempotencyKey: "integration-effect-complete"}, Payload: completion,
	})
	if err != nil || completed.Run == nil {
		t.Fatalf("complete integration effect: result=%#v err=%v", completed.Run, err)
	}
	duplicate, err := service.Execute(ctx, command.Command{
		Kind: command.CompleteIntegrationInvocation, Principal: gateway,
		Mutation: value.Mutation{IdempotencyKey: "integration-effect-complete-readback"}, Payload: completion,
	})
	if err != nil || !duplicate.Duplicate {
		t.Fatalf("read duplicate effect receipt: duplicate=%v err=%v", duplicate.Duplicate, err)
	}
	mismatch := completion
	mismatch.ResponseDigest = strings.Repeat("f", 64)
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.CompleteIntegrationInvocation, Principal: gateway,
		Mutation: value.Mutation{IdempotencyKey: "integration-effect-complete-mismatch"}, Payload: mismatch,
	}); !errors.Is(err, domainerrs.ErrInvalid) {
		t.Fatalf("mismatched effect receipt error=%v, want invalid", err)
	}
	var receiptCount int
	if err := pool.QueryRow(ctx, bootstrapComponentEffectReceiptCountQuery, stringMap(claim, "effectKey")).Scan(&receiptCount); err != nil || receiptCount != 1 {
		t.Fatalf("effect receipt count=%d err=%v", receiptCount, err)
	}
	afterCompletion, err := service.ClaimIntegrationInvocations(ctx, gateway, "integration-gateway-component", 1)
	if err != nil || len(afterCompletion) != 0 {
		t.Fatalf("claim completed effect retry: claims=%#v err=%v", afterCompletion, err)
	}
	largeReadback, err := service.GetIntegrationInvocation(ctx, runtimeWorker, stringMap(claim, "invocationRef"))
	if err != nil || stringMap(largeReadback, "resultSummary") != resultSummary {
		t.Fatalf("typed result was truncated: %v", err)
	}
	for _, expire := range []bool{false, true} {
		key := fmt.Sprintf("integration-unknown-%t", expire)
		unknown, err := service.ResolveIntegrationInvocation(ctx, runtimeWorker, map[string]string{
			"run_ref": stringMap(execution, "runRef"), "node_ref": stringMap(execution, "nodeRef"),
			"connection_ref": created.Connection.Ref, "capability_key": "synthetic.journal.write", "idempotency_key": key,
		}, map[string]any{"value": key})
		if err != nil {
			t.Fatal(err)
		}
		_, err = service.Execute(ctx, command.Command{Kind: command.ResolveOwnerGate, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: key + "-approve", ExpectedVersion: &gateVersion},
			Payload:  command.GateResolutionInput{GateRef: stringMap(unknown, "gateRef"), Decision: "APPROVE"}})
		if err != nil {
			t.Fatal(err)
		}
		claims, err := service.ClaimIntegrationInvocations(ctx, gateway, "unknown-component", 1)
		if err != nil || len(claims) != 1 {
			t.Fatalf("unknown claim: count=%d err=%v", len(claims), err)
		}
		claim := claims[0]
		if expire {
			_, err = pool.Exec(ctx, `UPDATE control_plane.integration_invocations SET lease_expires_at=clock_timestamp()-interval '1 second' WHERE ref=$1`, stringMap(claim, "invocationRef"))
		} else {
			_, err = service.Execute(ctx, command.Command{Kind: command.CompleteIntegrationInvocation, Principal: gateway,
				Mutation: value.Mutation{IdempotencyKey: key + "-complete"}, Payload: command.IntegrationInvocationInput{
					InvocationRef: stringMap(claim, "invocationRef"), LeaseRef: stringMap(claim, "leaseRef"), Fence: stringMap(claim, "fence"),
					Generation: claim["generation"].(int64), UnknownOutcome: true, SafeErrorCode: "INTEGRATION_OUTCOME_UNKNOWN",
				}})
		}
		if err != nil {
			t.Fatal(err)
		}
		claims, err = service.ClaimIntegrationInvocations(ctx, gateway, "replacement-worker", 1)
		if err != nil || len(claims) != 1 || stringMap(claims[0], "workMode") != "RECOVER_READ_ONLY" {
			t.Fatalf("unknown synthetic outcome was not claimed for read-only recovery: %#v, %v", claims, err)
		}
		recovery := claims[0]
		// Recovery GET failure describes this attempt, never absence of the original mutation.
		// Ошибка recovery GET описывает попытку, но не отсутствие исходного изменения.
		failedCode := "INTEGRATION_REQUEST_REJECTED"
		if expire {
			failedCode = "INTEGRATION_AUTH_REJECTED"
		}
		_, err = service.Execute(ctx, command.Command{Kind: command.CompleteIntegrationInvocation, Principal: gateway, Mutation: value.Mutation{IdempotencyKey: key + "-recovery-read-error"}, Payload: command.IntegrationInvocationInput{InvocationRef: stringMap(recovery, "invocationRef"), LeaseRef: stringMap(recovery, "leaseRef"), Fence: stringMap(recovery, "fence"), Generation: recovery["generation"].(int64), SafeErrorCode: failedCode}})
		if err != nil {
			t.Fatal("record shared recovery read error", err)
		}
		unresolved, err := service.GetIntegrationInvocation(ctx, runtimeWorker, stringMap(unknown, "invocationRef"))
		if err != nil || stringMap(unresolved, "state") != "UNKNOWN_OUTCOME" || stringMap(unresolved, "effectReceiptRef") != "" {
			t.Fatal("shared recovery error fabricated effect failure/receipt", err)
		}
		priorRecovery := recovery
		claims, err = service.ClaimIntegrationInvocations(ctx, gateway, "replacement-worker", 1)
		if err != nil || len(claims) != 1 || stringMap(claims[0], "workMode") != "RECOVER_READ_ONLY" || stringMap(claims[0], "effectKey") != stringMap(priorRecovery, "effectKey") || claims[0]["generation"].(int64) != priorRecovery["generation"].(int64)+1 {
			t.Fatal("shared recovery error enabled another Execute or changed effect", err)
		}
		recovery = claims[0]
		recoverySummary := `{"journal":"effect-main","effect_key":"` + stringMap(recovery, "effectKey") + `","sequence":2,"value":"` + key + `","count":2}`
		recoveryDigest := sha256.Sum256([]byte(recoverySummary))
		_, err = service.Execute(ctx, command.Command{Kind: command.CompleteIntegrationInvocation, Principal: gateway,
			Mutation: value.Mutation{IdempotencyKey: key + "-recover"}, Payload: command.IntegrationInvocationInput{
				InvocationRef: stringMap(recovery, "invocationRef"), LeaseRef: stringMap(recovery, "leaseRef"), Fence: stringMap(recovery, "fence"),
				Generation: recovery["generation"].(int64), Success: true, ResultSummary: recoverySummary,
				EffectKey: stringMap(recovery, "effectKey"), InputDigest: stringMap(recovery, "inputDigest"),
				ProviderEffectRef: "synthetic-journal:effect-main:2", ResponseDigest: hex.EncodeToString(recoveryDigest[:]),
			}})
		if err != nil {
			t.Fatalf("complete read-only recovery: %v", err)
		}
		claims, err = service.ClaimIntegrationInvocations(ctx, gateway, "replacement-worker", 1)
		if err != nil || len(claims) != 0 {
			t.Fatalf("recovered outcome was reclaimed: %d, %v", len(claims), err)
		}
		readback, err := service.GetIntegrationInvocation(ctx, runtimeWorker, stringMap(unknown, "invocationRef"))
		if err != nil || stringMap(readback, "state") != "SUCCEEDED" || stringMap(readback, "effectReceiptRef") == "" {
			t.Fatalf("recovered durable readback: %#v %v", readback, err)
		}
	}
	_, err = service.ResolveIntegrationInvocation(ctx, runtimeWorker, map[string]string{
		"run_ref": stringMap(execution, "runRef"), "node_ref": stringMap(execution, "nodeRef"),
		"connection_ref": created.Connection.Ref, "capability_key": "synthetic.journal.read", "idempotency_key": "integration-revoked-queued",
	}, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	connection, err := service.GetIntegrationConnection(ctx, owner, created.Connection.Ref)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Execute(ctx, command.Command{Kind: command.ChangeIntegrationGrant, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "integration-revoke-before-claim", ExpectedVersion: &connection.Version},
		Payload:  command.IntegrationGrantInput{ApprovalPolicy: "NONE", ConnectionRef: connection.Ref, CapabilityKey: "synthetic.journal.read", AgentRef: agent.Ref, Enabled: false}})
	if err != nil {
		t.Fatal(err)
	}
	if claims, err := service.ClaimIntegrationInvocations(ctx, gateway, "revoked-component", 1); err != nil || len(claims) != 0 {
		t.Fatalf("revoked grant claimed: %d %v", len(claims), err)
	}
	run, err := service.GetRun(ctx, owner, launched.Run.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.CancelRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "integration-effect-cleanup", ExpectedVersion: &run.Version},
		Payload:  command.RunCommandInput{RunRef: run.Ref, Reason: "Component test cleanup"},
	}); err != nil {
		t.Fatalf("cleanup integration effect run: %v", err)
	}
}

// testProjectMembershipCandidate checks existing-owner authority resolution under an unrelated
// organization lock, then onboards a synthetic subject through separate organization and project
// memberships. Canonical access-binding projections and immutable role versions must match
// presentation permissions; assigned candidates disappear and read-only resource actions remain
// OPEN. Audit/search/VFS/project visibility, cross-project references, self-change, overgrant and
// administrator-to-owner boundaries are checked independently. Direct binding commands cannot
// bypass protected membership projections. Organization suspension must revoke both
// platform/project presentation bindings and subsequent proof authority. These component commands
// exercise fixture identities, not a live OIDC login or workload execution.
// testProjectMembershipCandidate проверяет разрешение полномочий существующего владельца при
// посторонней блокировке организации, затем подключает синтетический subject через отдельные
// organization и project memberships. Канонические access-binding projections и immutable role
// versions должны соответствовать отображаемым permissions; назначенные candidates исчезают,
// read-only resource actions остаются OPEN. Отдельно проверяются audit/search/VFS/project
// visibility, чужие project refs, изменение собственных прав, overgrant и administrator-to-owner
// boundaries. Прямые binding commands не обходят защищённые membership projections. Приостановка
// organization membership должна отозвать platform/project presentation bindings и последующие
// proof authority. Компонентные команды используют тестовые identities без живого OIDC login или
// исполнения workload.
func testProjectMembershipCandidate(t *testing.T, ctx context.Context, repository *Repository) {
	t.Helper()
	ownerInput := platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		ExternalDisplayName: "Installation owner", ExternalEmailHint: "o***@example.test",
		CallerWorkload: "control-api-gateway", Operation: "platform.command.projects.create",
	}
	owner := resolvedTestPrincipal(t, ctx, repository, ownerInput, "control-api-gateway")
	lockTx, err := repository.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin unrelated organization update: %v", err)
	}
	defer func() { _ = lockTx.Rollback(ctx) }()
	var lockedOrganizationID string
	if err := lockTx.QueryRow(ctx, `SELECT id::text FROM control_plane.organizations LIMIT 1 FOR UPDATE`).Scan(&lockedOrganizationID); err != nil {
		t.Fatalf("lock organization fixture: %v", err)
	}
	fastPathContext, cancelFastPath := context.WithTimeout(ctx, time.Second)
	if _, err := repository.ResolveProofAuthority(fastPathContext, ownerInput); err != nil {
		cancelFastPath()
		t.Fatalf("resolve existing owner while organization is being updated: %v", err)
	}
	cancelFastPath()
	if err := lockTx.Rollback(ctx); err != nil {
		t.Fatalf("release organization fixture lock: %v", err)
	}
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct membership service: %v", err)
	}
	created, err := service.Execute(ctx, command.Command{
		Kind: command.CreateProject, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "membership-project-create"},
		Payload: command.ProjectInput{Name: "Access validation", Purpose: "Validate member onboarding", Language: "en"},
	})
	if err != nil || created.Project == nil {
		t.Fatalf("create membership project: project=%#v err=%v", created.Project, err)
	}
	projectRef := created.Project.Ref
	candidateInput := platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000003", ExternalTenantID: ownerInput.ExternalTenantID,
		ExternalDisplayName: "Alex Morgan", ExternalEmailHint: "a***@example.test",
		CallerWorkload: "control-api-gateway", Operation: "platform.query.membership-candidates.list", ProjectRef: projectRef,
	}
	if _, err := repository.ResolveProofAuthority(ctx, candidateInput); !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("unknown OIDC subject received authority before membership: %v", err)
	}
	organizationCandidates, _, err := service.ListPlatformMembershipCandidates(ctx, owner, query.Filter{Query: "Alex", Page: query.Page{Size: 20}})
	if err != nil || len(organizationCandidates) != 1 || organizationCandidates[0].DisplayName != candidateInput.ExternalDisplayName || organizationCandidates[0].EmailMasked != candidateInput.ExternalEmailHint {
		t.Fatalf("list organization membership candidate: candidates=%#v err=%v", organizationCandidates, err)
	}
	// В полном Bootstrap предыдущие проверки уже создали участника организации.
	// Запоминаем точный состав, чтобы также обнаружить пропажу или замену прежних участников.
	memberFilter := query.Filter{Page: query.Page{Size: 20}}
	previousMembers, nextPage, err := service.ListPlatformMemberships(ctx, owner, memberFilter)
	if err != nil || nextPage != "" || len(previousMembers) == 0 {
		t.Fatalf("snapshot organization membership before addition: count=%d err=%v", len(previousMembers), err)
	}
	organizationMember, err := service.Execute(ctx, command.Command{
		Kind: command.AddPlatformMembership, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "organization-membership-candidate-add"},
		Payload: command.PlatformMembershipInput{UserRef: organizationCandidates[0].Ref, Role: "OPERATOR", Active: true},
	})
	if err != nil || organizationMember.Membership == nil || !organizationMember.Membership.Active || organizationMember.Membership.Role != "OPERATOR" {
		t.Fatalf("add organization membership: membership=%#v err=%v", organizationMember.Membership, err)
	}
	if _, err := repository.ResolveProofAuthority(ctx, candidateInput); !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("organization member received project authority before project membership: %v", err)
	}
	candidates, _, err := service.ListMembershipCandidates(ctx, owner, query.Filter{ProjectRef: projectRef, Query: "Alex", Page: query.Page{Size: 20}})
	if err != nil || len(candidates) != 1 || candidates[0].Ref != organizationCandidates[0].Ref {
		t.Fatalf("list project membership candidate: candidates=%#v err=%v", candidates, err)
	}
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.AddMembership, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "membership-system-subject-rejected"},
		Payload: command.MembershipInput{ProjectRef: projectRef, UserRef: "sys_platform", Permissions: []string{"VIEW"}, Active: true},
	}); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("system subject accepted as project member: %v", err)
	}
	added, err := service.Execute(ctx, command.Command{
		Kind: command.AddMembership, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "membership-candidate-add"},
		Payload: command.MembershipInput{ProjectRef: projectRef, UserRef: candidates[0].Ref, Permissions: []string{"VIEW", "MANAGE_MEMBERS"}, Active: true},
	})
	if err != nil || added.Membership == nil || !added.Membership.Active {
		t.Fatalf("add project membership: membership=%#v err=%v", added.Membership, err)
	}
	var presentationKind string
	var canonicalPermissions []string
	var projectionRows, roleVersionRows int
	if err := repository.pool.QueryRow(ctx, `
		SELECT binding.presentation_kind,
		       role_version.permission_keys,
		       (SELECT count(*) FROM control_plane.memberships membership WHERE membership.ref = binding.ref),
		       (SELECT count(*) FROM control_plane.application_role_versions version WHERE version.role_id = role.id)
		FROM control_plane.access_bindings binding
		JOIN control_plane.application_role_versions role_version ON role_version.id = binding.role_version_id
		JOIN control_plane.application_roles role ON role.id = role_version.role_id
		WHERE binding.ref = $1
	`, added.Membership.Ref).Scan(&presentationKind, &canonicalPermissions, &projectionRows, &roleVersionRows); err != nil ||
		presentationKind != "PROJECT_MEMBERSHIP" || projectionRows != 1 || roleVersionRows != 1 ||
		!contains(canonicalPermissions, "project.view") || !contains(canonicalPermissions, "access.manage") {
		t.Fatalf("project membership is not a canonical projection: kind=%q permissions=%v projection=%d versions=%d err=%v",
			presentationKind, canonicalPermissions, projectionRows, roleVersionRows, err)
	}
	candidateAuthority, err := repository.ResolveProofAuthority(ctx, candidateInput)
	if err != nil {
		t.Fatalf("resolve candidate after membership: %v", err)
	}
	candidate := value.Principal{
		ActorID: candidateAuthority.ActorID, AuthorityTenant: candidateAuthority.OrganizationID,
		Permission: candidateInput.Operation, CorrelationRef: "membership-candidate-component",
		CallerWorkload: "control-api-gateway", ProjectRef: candidateAuthority.ProjectID, CredentialRevision: 1,
	}
	memberships, _, err := service.ListMemberships(ctx, candidate, query.Filter{ProjectRef: projectRef, Page: query.Page{Size: 20}})
	if err != nil || len(memberships) != 2 {
		t.Fatalf("member cannot use granted project permission: memberships=%d err=%v", len(memberships), err)
	}
	actionAgent := createLifecycleAgent(t, ctx, service, owner, projectRef, "membership-action-agent", "Readback analyst")
	agents, _, err := service.ListAgents(ctx, candidate, query.Filter{ProjectRef: projectRef, Page: query.Page{Size: 20}})
	if err != nil || len(agents) != 1 || agents[0].Ref != actionAgent.Ref || len(agents[0].NextActions) != 1 || agents[0].NextActions[0] != "OPEN" {
		t.Fatalf("read-only agent actions are not authoritative: agents=%#v err=%v", agents, err)
	}
	agentReadback, err := service.GetAgent(ctx, candidate, actionAgent.Ref)
	if err != nil || len(agentReadback.NextActions) != 1 || agentReadback.NextActions[0] != "OPEN" {
		t.Fatalf("read-only agent detail exposed mutations: agent=%#v err=%v", agentReadback, err)
	}
	workflowDraft := entity.WorkflowVersion{
		Name: "Readback process", Purpose: "Validate actor-scoped actions", CoordinatorAgentRef: actionAgent.Ref,
		VersionNumber: 1, Concurrency: 1, TimeoutSeconds: 3600, CompletionCriteria: "A bounded result is produced", ResultSchema: map[string]any{},
		Steps: []entity.WorkflowStep{{Key: "analyze", Position: 1, Name: "Analyze", AgentRef: actionAgent.Ref, Instructions: "Analyze the bounded input.", TimeoutSeconds: 900, ExpectedResult: "A bounded result"}},
	}
	workflowResult, err := service.Execute(ctx, command.Command{
		Kind: command.CreateWorkflow, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "membership-action-workflow"},
		Payload: command.WorkflowInput{ProjectRef: projectRef, Name: workflowDraft.Name, Purpose: workflowDraft.Purpose, CoordinatorAgentRef: actionAgent.Ref, Draft: &workflowDraft},
	})
	if err != nil || workflowResult.Workflow == nil {
		t.Fatalf("create action readback workflow: workflow=%#v err=%v", workflowResult.Workflow, err)
	}
	workflows, _, err := service.ListWorkflows(ctx, candidate, query.Filter{ProjectRef: projectRef, Page: query.Page{Size: 20}})
	if err != nil || len(workflows) != 1 || len(workflows[0].NextActions) != 1 || workflows[0].NextActions[0] != "OPEN" {
		t.Fatalf("read-only workflow actions are not authoritative: workflows=%#v err=%v", workflows, err)
	}
	scheduleResult, err := service.Execute(ctx, command.Command{
		Kind: command.CreateSchedule, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "membership-action-schedule"},
		Payload: command.ScheduleInput{ProjectRef: projectRef, Name: "Daily readback", Target: entity.RunTarget{Type: "AGENT", Ref: actionAgent.Ref}, Preset: "DAILY", TimeOfDay: "09:00", Timezone: "UTC", Input: map[string]any{"task": "Prepare a bounded daily summary."}, SessionPolicy: "NEW_EACH_RUN", NotificationPolicy: "CONTROL_CENTER_ONLY"},
	})
	if err != nil || scheduleResult.Schedule == nil {
		t.Fatalf("create action readback schedule: schedule=%#v err=%v", scheduleResult.Schedule, err)
	}
	schedules, _, err := service.ListSchedules(ctx, candidate, query.Filter{ProjectRef: projectRef, Page: query.Page{Size: 20}})
	if err != nil || len(schedules) != 1 || len(schedules[0].NextActions) != 1 || schedules[0].NextActions[0] != "OPEN" {
		t.Fatalf("read-only schedule actions are not authoritative: schedules=%#v err=%v", schedules, err)
	}
	if schedules[0].TimeOfDay != "09:00" || schedules[0].CronExpression != "0 9 * * *" || schedules[0].NextRunAt == nil {
		t.Fatalf("owner-friendly schedule was not normalized: %#v", schedules[0])
	}
	scheduleDetail, err := service.GetSchedule(ctx, candidate, scheduleResult.Schedule.Ref)
	if err != nil || scheduleDetail.Ref != scheduleResult.Schedule.Ref || !reflect.DeepEqual(scheduleDetail.NextActions, []string{"OPEN"}) {
		t.Fatalf("read-only schedule detail is not authoritative: schedule=%#v err=%v", scheduleDetail, err)
	}
	readOnlyVersion := scheduleResult.Schedule.Version
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.ArchiveSchedule, Principal: candidate,
		Mutation: value.Mutation{IdempotencyKey: "membership-action-schedule-archive-denied", ExpectedVersion: &readOnlyVersion},
		Payload:  command.ScheduleInput{Ref: scheduleResult.Schedule.Ref},
	}); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("read-only actor archived schedule: %v", err)
	}
	// Для проверки чтения другим участником нужен общий процесс.
	shared := workflowResult.Workflow
	for _, kind := range []command.Kind{command.ValidateWorkflow, command.PublishWorkflow} {
		result, publishErr := service.Execute(ctx, command.Command{
			Kind: kind, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "membership-" + string(kind), ExpectedVersion: &shared.Version},
			Payload: command.WorkflowInput{Ref: shared.Ref},
		})
		if publishErr != nil || result.Workflow == nil {
			t.Fatalf("publish readback process: %v", publishErr)
		}
		shared = result.Workflow
	}
	runResult, err := service.Execute(ctx, command.Command{
		Kind: command.LaunchRun, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "membership-action-run"},
		Payload: command.LaunchRunInput{ProjectRef: projectRef, Title: "Readback run", Task: "Produce a bounded readback result.", Target: entity.RunTarget{Type: "WORKFLOW", Ref: shared.Ref}},
	})
	if err != nil || runResult.Run == nil {
		t.Fatalf("create action readback run: run=%#v err=%v", runResult.Run, err)
	}
	runs, runTotal, _, err := service.ListRuns(ctx, candidate, query.Filter{ProjectRef: projectRef, Page: query.Page{Size: 20}})
	if err != nil || runTotal != 1 || len(runs) != 1 || len(runs[0].NextActions) != 1 || runs[0].NextActions[0] != "OPEN" {
		t.Fatalf("read-only run actions are not authoritative: runs=%#v err=%v", runs, err)
	}
	runVersion := runResult.Run.Version
	if cancelled, cancelErr := service.Execute(ctx, command.Command{
		Kind: command.CancelRun, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "membership-action-run-cancel", ExpectedVersion: &runVersion},
		Payload: command.RunCommandInput{RunRef: runResult.Run.Ref, Reason: "Finish action readback fixture"},
	}); cancelErr != nil || cancelled.Run == nil || cancelled.Run.State != "CANCELLED" {
		t.Fatalf("close action readback run: run=%#v err=%v", cancelled.Run, cancelErr)
	}
	auditEvents, _, err := service.ListAuditEvents(ctx, owner, query.Filter{Query: "Readback run", Page: query.Page{Size: 20}})
	if err != nil || len(auditEvents) < 2 {
		t.Fatalf("search audit by safe resource name: events=%#v err=%v", auditEvents, err)
	}
	for _, auditEvent := range auditEvents {
		if auditEvent.ResourceName != "Readback run" || auditEvent.ResourceRef != runResult.Run.Ref {
			t.Fatalf("audit readback exposed an unresolved resource: %#v", auditEvent)
		}
	}
	firstAuditPage, nextAuditPage, err := service.ListAuditEvents(ctx, owner, query.Filter{
		Query: "Readback run", Page: query.Page{Size: 1},
	})
	if err != nil || len(firstAuditPage) != 1 || nextAuditPage == "" {
		t.Fatalf("first audit cursor page is unstable: events=%#v next=%q err=%v", firstAuditPage, nextAuditPage, err)
	}
	secondAuditPage, _, err := service.ListAuditEvents(ctx, owner, query.Filter{
		Query: "Readback run", Page: query.Page{Size: 1, Token: nextAuditPage},
	})
	if err != nil || len(secondAuditPage) != 1 || secondAuditPage[0].Ref == firstAuditPage[0].Ref {
		t.Fatalf("second audit cursor page is unstable: first=%#v second=%#v err=%v", firstAuditPage, secondAuditPage, err)
	}
	if _, _, err := service.ListAuditEvents(ctx, owner, query.Filter{Page: query.Page{Size: 1, Token: "invalid"}}); !errors.Is(err, domainerrs.ErrInvalid) {
		t.Fatalf("invalid audit cursor was accepted: %v", err)
	}
	hiddenAuditEvents, _, err := service.ListAuditEvents(ctx, candidate, query.Filter{Query: "Readback run", Page: query.Page{Size: 20}})
	if err != nil || len(hiddenAuditEvents) != 0 {
		t.Fatalf("audit readback ignored VIEW_AUDIT eligibility: events=%#v err=%v", hiddenAuditEvents, err)
	}
	testRunCatalogTotals(t, ctx, service, owner, candidate, projectRef, shared.Ref)
	remaining, _, err := service.ListMembershipCandidates(ctx, owner, query.Filter{ProjectRef: projectRef, Query: "Alex", Page: query.Page{Size: 20}})
	if err != nil || len(remaining) != 0 {
		t.Fatalf("assigned member remained a candidate: candidates=%#v err=%v", remaining, err)
	}
	foreign, err := service.Execute(ctx, command.Command{
		Kind: command.CreateProject, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "membership-foreign-project"},
		Payload: command.ProjectInput{Name: "Foreign access validation", Purpose: "Validate project isolation", Language: "en"},
	})
	if err != nil || foreign.Project == nil {
		t.Fatalf("create foreign project: project=%#v err=%v", foreign.Project, err)
	}
	visibleSearch, _, _, err := service.Search(ctx, candidate, query.Filter{Query: "Readback", Limit: 20})
	if err != nil || len(visibleSearch) != 0 {
		t.Fatalf("legacy project VIEW leaked resource metadata: results=%#v err=%v", visibleSearch, err)
	}
	legacyVFS, legacyVFSTotal, _, err := service.ListVFSNodes(ctx, candidate, query.Filter{
		ProjectRef: projectRef, ResourceRef: "/projects/" + projectRef + "/agents", Page: query.Page{Size: 20},
	})
	if err != nil || legacyVFSTotal != 0 || len(legacyVFS) != 0 {
		t.Fatalf("legacy project VIEW leaked VFS agent metadata: nodes=%#v total=%d err=%v", legacyVFS, legacyVFSTotal, err)
	}
	foreignSearch, _, _, err := service.Search(ctx, candidate, query.Filter{Query: "Foreign access", Limit: 20})
	if err != nil || len(foreignSearch) != 0 {
		t.Fatalf("search exposed inaccessible project: results=%#v err=%v", foreignSearch, err)
	}
	ownerSearch, _, _, err := service.Search(ctx, owner, query.Filter{Query: "Foreign access", Limit: 20})
	if err != nil || len(ownerSearch) != 1 || ownerSearch[0].Ref != foreign.Project.Ref {
		t.Fatalf("owner search omitted accessible project: results=%#v err=%v", ownerSearch, err)
	}
	foreignInput := candidateInput
	foreignInput.ProjectRef = foreign.Project.Ref
	if _, err := repository.ResolveProofAuthority(ctx, foreignInput); !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("candidate received foreign project authority: %v", err)
	}
	foreignVersion := added.Membership.Version
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.ChangeMembership, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "membership-foreign-ref-change", ExpectedVersion: &foreignVersion},
		Payload:  command.MembershipInput{ProjectRef: foreign.Project.Ref, MembershipRef: added.Membership.Ref, Permissions: []string{"VIEW"}, Active: true},
	}); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("foreign project membership ref was not hidden: %v", err)
	}
	platformMemberships, nextPage, err := service.ListPlatformMemberships(ctx, owner, memberFilter)
	if err != nil || nextPage != "" || len(platformMemberships) != len(previousMembers)+1 {
		t.Fatalf("list organization memberships: count=%d err=%v", len(platformMemberships), err)
	}
	var ownerMembership entity.Membership
	listed := make(map[string]entity.Membership, len(platformMemberships))
	for _, membership := range platformMemberships {
		listed[membership.Ref] = membership
		if membership.Role == "OWNER" {
			ownerMembership = membership
		}
	}
	operator := listed[organizationMember.Membership.Ref]
	if operator.User.Ref != organizationCandidates[0].Ref || !operator.Active || operator.Role != "OPERATOR" {
		t.Fatal("added organization operator missing or changed")
	}
	for _, previous := range previousMembers {
		if !reflect.DeepEqual(listed[previous.Ref], previous) {
			t.Fatal("existing organization membership missing or changed")
		}
	}
	if ownerMembership.Ref == "" {
		t.Fatal("installation owner membership missing")
	}
	ownerProjectMemberships, _, err := service.ListMemberships(ctx, owner, query.Filter{ProjectRef: projectRef, Page: query.Page{Size: 20}})
	if err != nil {
		t.Fatalf("list owner project membership: %v", err)
	}
	ownerProjectMembershipFound := false
	for _, membership := range ownerProjectMemberships {
		if membership.User.Ref != ownerMembership.User.Ref {
			continue
		}
		ownerProjectMembershipFound = true
		if len(membership.NextActions) != 0 {
			t.Fatalf("owner received self project membership actions: %v", membership.NextActions)
		}
		ownerProjectVersion := membership.Version
		if _, err := service.Execute(ctx, command.Command{
			Kind: command.ChangeMembership, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: "project-owner-self-deactivate", ExpectedVersion: &ownerProjectVersion},
			Payload:  command.MembershipInput{ProjectRef: projectRef, MembershipRef: membership.Ref, Permissions: membership.Permissions, Active: false},
		}); !errors.Is(err, domainerrs.ErrForbidden) {
			t.Fatalf("owner changed own project membership: %v", err)
		}
		break
	}
	if !ownerProjectMembershipFound {
		t.Fatal("owner project membership missing")
	}
	administratorInput := platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000004", ExternalTenantID: ownerInput.ExternalTenantID,
		ExternalDisplayName: "Jamie Rivera", ExternalEmailHint: "j***@example.test",
		CallerWorkload: "control-api-gateway", Operation: "platform.command.organization-memberships.change",
	}
	if _, err := repository.ResolveProofAuthority(ctx, administratorInput); !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("unknown administrator candidate received authority: %v", err)
	}
	administratorCandidates, _, err := service.ListPlatformMembershipCandidates(ctx, owner, query.Filter{Query: "Jamie", Page: query.Page{Size: 20}})
	if err != nil || len(administratorCandidates) != 1 {
		t.Fatalf("list administrator candidate: candidates=%#v err=%v", administratorCandidates, err)
	}
	administratorMembership, err := service.Execute(ctx, command.Command{
		Kind: command.AddPlatformMembership, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "organization-membership-administrator-add"},
		Payload:  command.PlatformMembershipInput{UserRef: administratorCandidates[0].Ref, Role: "ADMINISTRATOR", Active: true},
	})
	if err != nil || administratorMembership.Membership == nil {
		t.Fatalf("add administrator membership: membership=%#v err=%v", administratorMembership.Membership, err)
	}
	administrator := resolvedTestPrincipal(t, ctx, repository, administratorInput, "control-api-gateway")
	ownerVersionForAdministrator := ownerMembership.Version
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.ChangePlatformMembership, Principal: administrator,
		Mutation: value.Mutation{IdempotencyKey: "administrator-owner-change", ExpectedVersion: &ownerVersionForAdministrator},
		Payload:  command.PlatformMembershipInput{MembershipRef: ownerMembership.Ref, Role: "MEMBER", Active: true},
	}); !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("administrator changed owner membership: %v", err)
	}
	organizationVersionForAdministrator := organizationMember.Membership.Version
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.ChangePlatformMembership, Principal: administrator,
		Mutation: value.Mutation{IdempotencyKey: "administrator-owner-grant", ExpectedVersion: &organizationVersionForAdministrator},
		Payload:  command.PlatformMembershipInput{MembershipRef: organizationMember.Membership.Ref, Role: "OWNER", Active: true},
	}); !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("administrator granted owner role: %v", err)
	}
	selfVersion := added.Membership.Version
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.ChangeMembership, Principal: candidate,
		Mutation: value.Mutation{IdempotencyKey: "project-membership-self-change", ExpectedVersion: &selfVersion},
		Payload:  command.MembershipInput{ProjectRef: projectRef, MembershipRef: added.Membership.Ref, Permissions: []string{"VIEW"}, Active: true},
	}); !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("project member changed own permissions: %v", err)
	}
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.AddMembership, Principal: candidate,
		Mutation: value.Mutation{IdempotencyKey: "project-membership-overgrant"},
		Payload:  command.MembershipInput{ProjectRef: projectRef, UserRef: administratorMembership.Membership.User.Ref, Permissions: []string{"VIEW", "LAUNCH_RUNS"}, Active: true},
	}); !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("project manager granted permission it does not hold: %v", err)
	}
	projectMembershipVersion := added.Membership.Version
	changedProjectMembership, err := service.Execute(ctx, command.Command{
		Kind: command.ChangeMembership, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "project-membership-canonical-update", ExpectedVersion: &projectMembershipVersion},
		Payload: command.MembershipInput{ProjectRef: projectRef, MembershipRef: added.Membership.Ref,
			Permissions: []string{"VIEW"}, Active: true},
	})
	if err != nil || changedProjectMembership.Membership == nil ||
		changedProjectMembership.Membership.Version != projectMembershipVersion+1 {
		t.Fatalf("change canonical project membership: membership=%#v err=%v", changedProjectMembership.Membership, err)
	}
	added.Membership = changedProjectMembership.Membership
	protectedProjectMembershipVersion := added.Membership.Version
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.RevokeAccessBinding, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "project-membership-direct-revoke", ExpectedVersion: &protectedProjectMembershipVersion},
		Payload:  command.AccessBindingInput{BindingRef: added.Membership.Ref},
	}); !errors.Is(err, domainerrs.ErrProtected) {
		t.Fatalf("project membership projection was revoked through direct binding command: %v", err)
	}
	protectedOwnerVersion := ownerMembership.Version
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.ChangeAccessBinding, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "platform-membership-direct-change", ExpectedVersion: &protectedOwnerVersion},
		Payload:  command.AccessBindingInput{BindingRef: ownerMembership.Ref},
	}); !errors.Is(err, domainerrs.ErrProtected) {
		t.Fatalf("platform membership projection was changed through direct binding command: %v", err)
	}
	if err := repository.pool.QueryRow(ctx, `
		SELECT role_version.permission_keys,
		       (SELECT count(*) FROM control_plane.application_role_versions version WHERE version.role_id = role.id)
		FROM control_plane.access_bindings binding
		JOIN control_plane.application_role_versions role_version ON role_version.id = binding.role_version_id
		JOIN control_plane.application_roles role ON role.id = role_version.role_id
		WHERE binding.ref = $1
	`, added.Membership.Ref).Scan(&canonicalPermissions, &roleVersionRows); err != nil ||
		roleVersionRows != 2 || !contains(canonicalPermissions, "project.view") || contains(canonicalPermissions, "access.manage") {
		t.Fatalf("membership update did not create an immutable canonical role version: permissions=%v versions=%d err=%v",
			canonicalPermissions, roleVersionRows, err)
	}
	ownerVersion := ownerMembership.Version
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.ChangePlatformMembership, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "membership-last-owner-demotion", ExpectedVersion: &ownerVersion},
		Payload:  command.PlatformMembershipInput{MembershipRef: ownerMembership.Ref, Role: "MEMBER", Active: true},
	}); !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("owner self-demotion was not forbidden: %v", err)
	}
	organizationVersion := organizationMember.Membership.Version
	suspended, err := service.Execute(ctx, command.Command{
		Kind: command.ChangePlatformMembership, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "organization-membership-suspend", ExpectedVersion: &organizationVersion},
		Payload:  command.PlatformMembershipInput{MembershipRef: organizationMember.Membership.Ref, Role: "OPERATOR", Active: false},
	})
	if err != nil || suspended.Membership == nil || suspended.Membership.Active {
		t.Fatalf("suspend organization membership: membership=%#v err=%v", suspended.Membership, err)
	}
	withoutProject := candidateInput
	withoutProject.ProjectRef = ""
	if _, err := repository.ResolveProofAuthority(ctx, withoutProject); !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("suspended organization member retained authority: %v", err)
	}
	var activePresentationBindings int
	if err := repository.pool.QueryRow(ctx, `
		SELECT count(*)
		FROM control_plane.access_bindings binding
		JOIN control_plane.subjects subject ON subject.id = binding.subject_id
		WHERE subject.ref = $1
		  AND binding.presentation_kind IN ('PLATFORM_MEMBERSHIP', 'PROJECT_MEMBERSHIP')
		  AND binding.state = 'ACTIVE'
	`, organizationMember.Membership.User.Ref).Scan(&activePresentationBindings); err != nil || activePresentationBindings != 0 {
		t.Fatalf("suspension left active canonical membership bindings: count=%d err=%v", activePresentationBindings, err)
	}
	projectMemberships, _, err := service.ListMemberships(ctx, owner, query.Filter{ProjectRef: projectRef, Page: query.Page{Size: 20}})
	if err != nil {
		t.Fatalf("list project memberships after organization suspension: %v", err)
	}
	for _, membership := range projectMemberships {
		if membership.Ref == added.Membership.Ref && membership.Active {
			t.Fatal("project membership remained active after organization suspension")
		}
	}
}

// testScheduleLifecycle normalizes a schedule and pins occurrence revision, input and prompt
// binding across configuration changes and expired-lease recovery. A new lease/generation
// preserves the captured revision; stale materialization is NotFound, successful materialization
// clears claim fields and cancellation closes its occurrence. Disabling the target cancels its
// claim and disables the schedule without implicit reenable. Archive preserves revision/history,
// records one audit/event and prevents mutation/materialization/future claims. Delete returns an
// exact terminal snapshot/replay with revoked-authority masking and removes read eligibility;
// pause/archive OCC and explicit reenable are checked separately. Direct SQL only arranges
// due/expiry/readback fixtures; no scheduler process or agent is started.
// testScheduleLifecycle нормализует расписание и закрепляет occurrence revision, input и prompt
// binding при изменении конфигурации и восстановлении истёкшего lease. Новый lease/generation
// сохраняет captured revision; устаревшая materialization даёт NotFound, успешная очищает claim
// fields, отмена закрывает occurrence. Выключение цели отменяет claim и выключает расписание без
// автоматического включения. Archive сохраняет revision/history, фиксирует по одному audit/event и
// запрещает mutation/materialization/future claims. Delete возвращает точный terminal
// snapshot/replay с masking при отзыве полномочий и убирает read eligibility; отдельно проверяются
// pause/archive OCC и явное включение. Прямой SQL только подготавливает due/expiry/readback
// fixtures; scheduler process и агент не запускаются.
func testScheduleLifecycle(t *testing.T, ctx context.Context, repository *Repository) {
	t.Helper()
	seedObservedCatalogFixture(t, ctx, repository)
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.command.schedules.create",
	}, "control-api-gateway")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct schedule service: %v", err)
	}
	project, err := service.Execute(ctx, command.Command{
		Kind: command.CreateProject, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "schedule-project-create"},
		Payload: command.ProjectInput{Name: "Accounting automation", Purpose: "Prepare recurring accounting summaries", Language: "en"},
	})
	if err != nil || project.Project == nil {
		t.Fatalf("create schedule project: project=%#v err=%v", project.Project, err)
	}
	agent := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref, "schedule-accountant", "Accounting assistant")
	created, err := service.Execute(ctx, command.Command{
		Kind: command.CreateSchedule, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "schedule-create"},
		Payload: command.ScheduleInput{ProjectRef: project.Project.Ref, Name: "Daily accounting summary", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Preset: "WEEKDAYS", TimeOfDay: "09:30", Timezone: "Europe/Saratov", Input: map[string]any{"task": "Prepare a bounded accounting summary."}, SessionPolicy: "NEW_EACH_RUN", NotificationPolicy: "CONTROL_CENTER_ONLY"},
	})
	if err != nil || created.Schedule == nil || created.Schedule.CronExpression != "30 9 * * 1-5" || created.Schedule.TimeOfDay != "09:30" || created.Schedule.NextRunAt == nil {
		t.Fatalf("create normalized schedule: schedule=%#v err=%v", created.Schedule, err)
	}
	capturedTemplateRef, capturedBinding := bindScheduleTemplateFixture(t, ctx, service, owner, project.Project.Ref, created.Schedule.Ref, "schedule-captured-template", `Captured {{.task}} / {{.run.ref}}`)
	if _, err := repository.pool.Exec(ctx, bootstrapComponentMakeScheduleDueQuery, created.Schedule.Ref); err != nil {
		t.Fatalf("make schedule due: %v", err)
	}
	schedulerClaim := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "automation-scheduler", Operation: "platform.runtime.schedules.claim",
	}, "automation-scheduler")
	claims, err := service.ClaimDueSchedules(ctx, schedulerClaim, "scheduler-component", 1)
	if err != nil || len(claims) != 1 || stringMap(claims[0], "inputDigest") == "" ||
		stringMap(claims[0], "scheduleRevisionRef") != created.Schedule.CurrentRevision.Ref ||
		stringMap(claims[0], "scheduleRevisionDigest") != created.Schedule.CurrentRevision.Digest ||
		claims[0]["scheduleRevision"].(int64) != created.Schedule.CurrentRevision.Revision {
		t.Fatalf("claim due schedule: claims=%#v err=%v", claims, err)
	}
	staleClaim := claims[0]
	bindScheduleTemplateFixture(t, ctx, service, owner, project.Project.Ref, created.Schedule.Ref, "schedule-changed-template", `Changed {{.task}}`, capturedBinding)
	if _, err := repository.pool.Exec(ctx, bootstrapComponentExpireScheduleClaimQuery, stringMap(staleClaim, "occurrenceRef")); err != nil {
		t.Fatalf("expire schedule claim: %v", err)
	}
	claims, err = service.ClaimDueSchedules(ctx, schedulerClaim, "scheduler-recovery-component", 1)
	if err != nil || len(claims) != 1 || stringMap(claims[0], "occurrenceRef") != stringMap(staleClaim, "occurrenceRef") ||
		claims[0]["generation"].(int64) != staleClaim["generation"].(int64)+1 || stringMap(claims[0], "leaseRef") == stringMap(staleClaim, "leaseRef") ||
		stringMap(claims[0], "scheduleRevisionRef") != stringMap(staleClaim, "scheduleRevisionRef") ||
		stringMap(claims[0], "scheduleRevisionDigest") != stringMap(staleClaim, "scheduleRevisionDigest") {
		t.Fatalf("recover expired schedule claim: stale=%#v recovered=%#v err=%v", staleClaim, claims, err)
	}
	if _, err := repository.pool.Exec(ctx, bootstrapComponentChangeScheduleAfterClaimQuery, created.Schedule.Ref); err != nil {
		t.Fatalf("change schedule after claim: %v", err)
	}
	schedulerMaterialize := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "automation-scheduler", Operation: "platform.runtime.schedules.materialize",
	}, "automation-scheduler")
	_, err = service.Execute(ctx, command.Command{
		Kind: command.MaterializeOccurrence, Principal: schedulerMaterialize,
		Mutation: value.Mutation{IdempotencyKey: "schedule-occurrence-stale-materialize"},
		Payload:  command.OccurrenceInput{OccurrenceRef: stringMap(staleClaim, "occurrenceRef"), LeaseRef: stringMap(staleClaim, "leaseRef"), Fence: stringMap(staleClaim, "fence"), Generation: staleClaim["generation"].(int64)},
	})
	if !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("stale schedule claim retained authority: %v", err)
	}
	materialized, err := service.Execute(ctx, command.Command{
		Kind: command.MaterializeOccurrence, Principal: schedulerMaterialize,
		Mutation: value.Mutation{IdempotencyKey: "schedule-occurrence-materialize"},
		Payload:  command.OccurrenceInput{OccurrenceRef: stringMap(claims[0], "occurrenceRef"), LeaseRef: stringMap(claims[0], "leaseRef"), Fence: stringMap(claims[0], "fence"), Generation: claims[0]["generation"].(int64)},
	})
	if err != nil || materialized.Run == nil || materialized.Schedule == nil || materialized.Run.Source != "SCHEDULE" || materialized.Schedule.Ref != created.Schedule.Ref || materialized.Run.Input["task"] != "Prepare a bounded accounting summary." {
		t.Fatalf("materialize schedule occurrence: result=%#v err=%v", materialized, err)
	}
	var occurrenceState, runSource string
	var leaseCleared bool
	if err := repository.pool.QueryRow(ctx, bootstrapComponentScheduleOccurrenceReadbackQuery, stringMap(claims[0], "occurrenceRef")).Scan(&occurrenceState, &leaseCleared, &runSource); err != nil || occurrenceState != "MATERIALIZED" || !leaseCleared || runSource != "SCHEDULE" {
		t.Fatalf("schedule occurrence readback: state=%q lease_cleared=%t source=%q err=%v", occurrenceState, leaseCleared, runSource, err)
	}
	duplicateClaims, err := service.ClaimDueSchedules(ctx, schedulerClaim, "scheduler-component", 1)
	if err != nil || len(duplicateClaims) != 0 {
		t.Fatalf("active schedule occurrence was claimed twice: claims=%#v err=%v", duplicateClaims, err)
	}
	checkCapturedScheduleRuntime(t, ctx, repository, service, materialized.Run.Ref, capturedTemplateRef)
	currentScheduledRun, _, err := service.GetRunGraph(ctx, owner, materialized.Run.Ref)
	if err != nil {
		t.Fatal(err)
	}
	runVersion := currentScheduledRun.Version
	cancelled, err := service.Execute(ctx, command.Command{
		Kind: command.CancelRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "schedule-run-cancel", ExpectedVersion: &runVersion},
		Payload:  command.RunCommandInput{RunRef: materialized.Run.Ref, Reason: "Close schedule component fixture"},
	})
	if err != nil || cancelled.Run == nil || cancelled.Run.State != "CANCELLED" {
		t.Fatalf("cancel scheduled run: run=%#v err=%v", cancelled.Run, err)
	}
	if err := repository.pool.QueryRow(ctx, bootstrapComponentScheduleOccurrenceReadbackQuery, stringMap(claims[0], "occurrenceRef")).Scan(&occurrenceState, &leaseCleared, &runSource); err != nil || occurrenceState != "CANCELLED" || !leaseCleared {
		t.Fatalf("cancel schedule occurrence with run: state=%q lease_cleared=%t err=%v", occurrenceState, leaseCleared, err)
	}

	targetSchedule, err := service.Execute(ctx, command.Command{
		Kind: command.CreateSchedule, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "schedule-create-target-disable"},
		Payload: command.ScheduleInput{ProjectRef: project.Project.Ref, Name: "Target lifecycle accounting summary", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Preset: "DAILY", TimeOfDay: "10:00", Timezone: "Europe/Saratov", Input: map[string]any{"task": "Prepare a bounded lifecycle summary."}, SessionPolicy: "NEW_EACH_RUN", NotificationPolicy: "CONTROL_CENTER_ONLY"},
	})
	if err != nil || targetSchedule.Schedule == nil {
		t.Fatalf("create target lifecycle schedule: schedule=%#v err=%v", targetSchedule.Schedule, err)
	}
	if _, err := repository.pool.Exec(ctx, bootstrapComponentMakeScheduleDueQuery, targetSchedule.Schedule.Ref); err != nil {
		t.Fatalf("make target lifecycle schedule due: %v", err)
	}
	targetClaims, err := service.ClaimDueSchedules(ctx, schedulerClaim, "scheduler-target-lifecycle-component", 1)
	if err != nil || len(targetClaims) != 1 {
		t.Fatalf("claim target lifecycle schedule: claims=%#v err=%v", targetClaims, err)
	}
	agentVersion := agent.Version
	disabledAgent, err := service.Execute(ctx, command.Command{
		Kind: command.SetAgentEnabled, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "schedule-disable-target-agent", ExpectedVersion: &agentVersion},
		Payload:  command.AgentInput{Ref: agent.Ref, Enabled: false},
	})
	if err != nil || disabledAgent.Agent == nil || disabledAgent.Agent.Enabled {
		t.Fatalf("disable scheduled target agent: agent=%#v err=%v", disabledAgent.Agent, err)
	}
	var scheduleEnabled bool
	if err := repository.pool.QueryRow(ctx, bootstrapComponentScheduleTargetStateReadbackQuery, targetSchedule.Schedule.Ref, stringMap(targetClaims[0], "occurrenceRef")).Scan(&scheduleEnabled, &occurrenceState, &leaseCleared); err != nil || scheduleEnabled || occurrenceState != "CANCELLED" || !leaseCleared {
		t.Fatalf("suspend schedule with disabled target: enabled=%t state=%q lease_cleared=%t err=%v", scheduleEnabled, occurrenceState, leaseCleared, err)
	}
	claimsAfterDisable, err := service.ClaimDueSchedules(ctx, schedulerClaim, "scheduler-target-lifecycle-component", 1)
	if err != nil || len(claimsAfterDisable) != 0 {
		t.Fatalf("disabled target schedule was reclaimed: claims=%#v err=%v", claimsAfterDisable, err)
	}
	disabledAgentVersion := disabledAgent.Agent.Version
	reenabledAgent, err := service.Execute(ctx, command.Command{
		Kind: command.SetAgentEnabled, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "schedule-reenable-target-agent", ExpectedVersion: &disabledAgentVersion},
		Payload:  command.AgentInput{Ref: agent.Ref, Enabled: true},
	})
	if err != nil || reenabledAgent.Agent == nil || !reenabledAgent.Agent.Enabled {
		t.Fatalf("reenable scheduled target agent: agent=%#v err=%v", reenabledAgent.Agent, err)
	}
	if err := repository.pool.QueryRow(ctx, bootstrapComponentScheduleTargetStateReadbackQuery, targetSchedule.Schedule.Ref, stringMap(targetClaims[0], "occurrenceRef")).Scan(&scheduleEnabled, &occurrenceState, &leaseCleared); err != nil || scheduleEnabled {
		t.Fatalf("target reenable implicitly enabled schedule: enabled=%t err=%v", scheduleEnabled, err)
	}

	archiveCandidate, err := service.Execute(ctx, command.Command{
		Kind: command.CreateSchedule, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "schedule-create-archive"},
		Payload: command.ScheduleInput{ProjectRef: project.Project.Ref, Name: "Archive accounting summary", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Preset: "DAILY", TimeOfDay: "11:00", Timezone: "Europe/Saratov", Input: map[string]any{"task": "Prepare an archive lifecycle summary."}, SessionPolicy: "NEW_EACH_RUN", NotificationPolicy: "CONTROL_CENTER_ONLY"},
	})
	if err != nil || archiveCandidate.Schedule == nil {
		t.Fatalf("create archive lifecycle schedule: schedule=%#v err=%v", archiveCandidate.Schedule, err)
	}
	if _, err := repository.pool.Exec(ctx, bootstrapComponentMakeScheduleDueQuery, archiveCandidate.Schedule.Ref); err != nil {
		t.Fatalf("make archive lifecycle schedule due: %v", err)
	}
	archiveClaims, err := service.ClaimDueSchedules(ctx, schedulerClaim, "scheduler-archive-lifecycle-component", 1)
	if err != nil || len(archiveClaims) != 1 {
		t.Fatalf("claim archive lifecycle schedule: claims=%#v err=%v", archiveClaims, err)
	}
	archiveVersion := archiveCandidate.Schedule.Version
	archiveCommand := command.Command{
		Kind: command.ArchiveSchedule, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "schedule-archive", ExpectedVersion: &archiveVersion},
		Payload:  command.ScheduleInput{Ref: archiveCandidate.Schedule.Ref},
	}
	archived, err := service.Execute(ctx, archiveCommand)
	if err != nil || archived.Schedule == nil || archived.Schedule.State != "ARCHIVED" || archived.Schedule.Enabled || archived.Schedule.NextRunAt != nil || !reflect.DeepEqual(archived.Schedule.NextActions, []string{"OPEN", "DELETE", "RESTORE"}) ||
		!reflect.DeepEqual(archived.Schedule.CurrentRevision, archiveCandidate.Schedule.CurrentRevision) {
		t.Fatalf("archive schedule: schedule=%#v err=%v", archived.Schedule, err)
	}
	replayedArchive, err := service.Execute(ctx, archiveCommand)
	if err != nil || replayedArchive.Schedule == nil || replayedArchive.Schedule.Version != archived.Schedule.Version {
		t.Fatalf("replay schedule archive: schedule=%#v err=%v", replayedArchive.Schedule, err)
	}
	archivedDetail, err := service.GetSchedule(ctx, owner, archiveCandidate.Schedule.Ref)
	if err != nil || archivedDetail.State != "ARCHIVED" || archivedDetail.Target.Ref != agent.Ref || archivedDetail.Input["task"] != "Prepare an archive lifecycle summary." ||
		!reflect.DeepEqual(archivedDetail.CurrentRevision, archived.Schedule.CurrentRevision) {
		t.Fatalf("read archived schedule history: schedule=%#v err=%v", archivedDetail, err)
	}
	var lifecycleState string
	var nextRunCleared bool
	var archiveAuditCount, archiveEventCount int64
	if err := repository.pool.QueryRow(ctx, bootstrapComponentScheduleArchiveReadbackQuery, archiveCandidate.Schedule.Ref, stringMap(archiveClaims[0], "occurrenceRef")).Scan(&lifecycleState, &scheduleEnabled, &nextRunCleared, &occurrenceState, &leaseCleared, &archiveAuditCount, &archiveEventCount); err != nil || lifecycleState != "ARCHIVED" || scheduleEnabled || !nextRunCleared || occurrenceState != "CANCELLED" || !leaseCleared || archiveAuditCount != 1 || archiveEventCount != 1 {
		t.Fatalf("archive lifecycle readback: lifecycle=%q enabled=%t next_run_cleared=%t occurrence=%q lease_cleared=%t audits=%d events=%d err=%v", lifecycleState, scheduleEnabled, nextRunCleared, occurrenceState, leaseCleared, archiveAuditCount, archiveEventCount, err)
	}
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.UpdateSchedule, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "schedule-update-archived", ExpectedVersion: &archived.Schedule.Version},
		Payload:  command.ScheduleInput{Ref: archiveCandidate.Schedule.Ref, Name: "Archived schedule mutation", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Preset: "DAILY", TimeOfDay: "12:00", Timezone: "UTC", Input: map[string]any{}, SessionPolicy: "NEW_EACH_RUN", NotificationPolicy: "CONTROL_CENTER_ONLY"},
	}); !errors.Is(err, domainerrs.ErrConflict) {
		t.Fatalf("archived schedule accepted update: %v", err)
	}
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.SetScheduleEnabled, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "schedule-enable-archived", ExpectedVersion: &archived.Schedule.Version},
		Payload:  command.ScheduleInput{Ref: archiveCandidate.Schedule.Ref, Enabled: true},
	}); !errors.Is(err, domainerrs.ErrConflict) {
		t.Fatalf("archived schedule was enabled: %v", err)
	}
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.MaterializeOccurrence, Principal: schedulerMaterialize,
		Mutation: value.Mutation{IdempotencyKey: "schedule-archived-occurrence-materialize"},
		Payload:  command.OccurrenceInput{OccurrenceRef: stringMap(archiveClaims[0], "occurrenceRef"), LeaseRef: stringMap(archiveClaims[0], "leaseRef"), Fence: stringMap(archiveClaims[0], "fence"), Generation: archiveClaims[0]["generation"].(int64)},
	}); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("archived schedule lease retained materialization authority: %v", err)
	}
	claimsAfterArchive, err := service.ClaimDueSchedules(ctx, schedulerClaim, "scheduler-archive-lifecycle-component", 1)
	if err != nil || len(claimsAfterArchive) != 0 {
		t.Fatalf("archived schedule produced a future claim: claims=%#v err=%v", claimsAfterArchive, err)
	}
	deleteVersion := archived.Schedule.Version
	deleteCommand := command.Command{
		Kind: command.DeleteSchedule, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "schedule-delete", ExpectedVersion: &deleteVersion},
		Payload:  command.ScheduleInput{Ref: archiveCandidate.Schedule.Ref},
	}
	assertRevokedDelete := prepareDeletedReceiptAuthorityFixture(t, ctx, repository, service, owner, &deleteCommand, "SCHEDULE", archived.Schedule.Ref, archived.Schedule.ProjectRef, "schedule.manage")
	deleted, err := service.Execute(ctx, deleteCommand)
	if err != nil || deleted.Schedule == nil || deleted.Schedule.State != "DELETED" || deleted.Schedule.Enabled ||
		deleted.Schedule.Version != deleteVersion+1 || deleted.Schedule.Ref != archived.Schedule.Ref ||
		deleted.Schedule.ProjectRef != archived.Schedule.ProjectRef || deleted.Schedule.Name != archived.Schedule.Name ||
		deleted.Schedule.Target.Type != archived.Schedule.Target.Type || deleted.Schedule.Target.Ref != archived.Schedule.Target.Ref ||
		deleted.Schedule.Preset != archived.Schedule.Preset || deleted.Schedule.CronExpression != archived.Schedule.CronExpression ||
		deleted.Schedule.Timezone != archived.Schedule.Timezone ||
		!reflect.DeepEqual(deleted.Schedule.Input, archived.Schedule.Input) ||
		deleted.Schedule.SessionPolicy != archived.Schedule.SessionPolicy ||
		deleted.Schedule.NotificationPolicy != archived.Schedule.NotificationPolicy ||
		!reflect.DeepEqual(deleted.Schedule.CurrentRevision, archived.Schedule.CurrentRevision) ||
		deleted.Schedule.CreatedAt != archived.Schedule.CreatedAt || deleted.Schedule.UpdatedAt.Before(archived.Schedule.UpdatedAt) ||
		deleted.Schedule.NextRunAt != nil || len(deleted.Schedule.NextActions) != 0 {
		t.Fatalf("delete schedule terminal snapshot: schedule=%#v err=%v", deleted.Schedule, err)
	}
	replayedDelete, err := service.Execute(ctx, deleteCommand)
	if err != nil || !reflect.DeepEqual(replayedDelete.Schedule, deleted.Schedule) {
		t.Fatalf("replay schedule delete: replay=%#v deleted=%#v err=%v", replayedDelete.Schedule, deleted.Schedule, err)
	}
	wrongDeleteVersion := deleted.Schedule.Version
	assertRevokedDelete()
	wrongDelete := deleteCommand
	wrongDelete.Mutation.ExpectedVersion = &wrongDeleteVersion
	if replay, err := service.Execute(ctx, wrongDelete); !errors.Is(err, domainerrs.ErrNotFound) || replay.Schedule != nil {
		t.Fatalf("inexact schedule delete replay bypassed masking: replay=%#v err=%v", replay.Schedule, err)
	}
	if readback, err := service.GetSchedule(ctx, owner, archiveCandidate.Schedule.Ref); !errors.Is(err, domainerrs.ErrNotFound) || readback.Ref != "" {
		t.Fatalf("deleted schedule remained get-eligible: schedule=%#v err=%v", readback, err)
	}
	schedules, _, err := service.ListSchedules(ctx, owner, query.Filter{ProjectRef: project.Project.Ref})
	if err != nil {
		t.Fatalf("list schedules after delete: %v", err)
	}
	for _, schedule := range schedules {
		if schedule.Ref == archiveCandidate.Schedule.Ref {
			t.Fatalf("deleted schedule remained list-eligible: %#v", schedule)
		}
	}
	var deletedLifecycle string
	var deletedEnabled, deletedNextRunCleared bool
	var storedDeleteVersion, deleteAuditCount, deleteEventCount int64
	if err := repository.pool.QueryRow(ctx, `
SELECT schedule.lifecycle_state, schedule.enabled, schedule.next_run_at IS NULL, schedule.version,
       (SELECT count(*) FROM control_plane.audit_events audit
        WHERE audit.resource_ref = schedule.ref AND audit.action = 'controlplane.delete_schedule'),
       (SELECT count(*) FROM control_plane.outbox_events event
        WHERE convert_from(event.payload, 'UTF8')::jsonb ->> 'eventName' = 'SCHEDULE_CHANGED'
          AND convert_from(event.payload, 'UTF8')::jsonb ->> 'aggregateRef' = schedule.ref
          AND (convert_from(event.payload, 'UTF8')::jsonb ->> 'aggregateVersion')::bigint = schedule.version
          AND convert_from(event.payload, 'UTF8')::jsonb #>> '{data,state}' = 'DELETED'
          AND convert_from(event.payload, 'UTF8')::jsonb #>> '{data,safeSummary}' = 'i18n:SCHEDULE_DELETED')
FROM control_plane.schedules schedule
WHERE schedule.ref = $1`, archiveCandidate.Schedule.Ref).Scan(
		&deletedLifecycle, &deletedEnabled, &deletedNextRunCleared, &storedDeleteVersion, &deleteAuditCount, &deleteEventCount,
	); err != nil || deletedLifecycle != "DELETED" || deletedEnabled || !deletedNextRunCleared ||
		storedDeleteVersion != deleted.Schedule.Version || deleteAuditCount != 1 || deleteEventCount != 1 {
		t.Fatalf("schedule delete readback: lifecycle=%q enabled=%t next_run_cleared=%t version=%d audits=%d events=%d err=%v",
			deletedLifecycle, deletedEnabled, deletedNextRunCleared, storedDeleteVersion, deleteAuditCount, deleteEventCount, err)
	}
	currentForStaleArchive, err := service.GetSchedule(ctx, owner, created.Schedule.Ref)
	if err != nil {
		t.Fatalf("read schedule before stale archive scenario: %v", err)
	}
	staleVersion := currentForStaleArchive.Version
	paused, err := service.Execute(ctx, command.Command{
		Kind: command.SetScheduleEnabled, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "schedule-pause-before-stale-archive", ExpectedVersion: &staleVersion},
		Payload:  command.ScheduleInput{Ref: created.Schedule.Ref, Enabled: false},
	})
	if err != nil || paused.Schedule == nil || paused.Schedule.Version <= staleVersion || paused.Schedule.NextRunAt != nil {
		t.Fatalf("prepare stale schedule archive: schedule=%#v err=%v", paused.Schedule, err)
	}
	if _, err := service.Execute(ctx, command.Command{
		Kind: command.ArchiveSchedule, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "schedule-stale-archive", ExpectedVersion: &staleVersion},
		Payload:  command.ScheduleInput{Ref: created.Schedule.Ref},
	}); !errors.Is(err, domainerrs.ErrVersionMismatch) {
		t.Fatalf("stale schedule archive was not rejected by OCC: %v", err)
	}
	pausedVersion := paused.Schedule.Version
	reenabledSchedule, err := service.Execute(ctx, command.Command{
		Kind: command.SetScheduleEnabled, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "schedule-enable-after-pause", ExpectedVersion: &pausedVersion},
		Payload:  command.ScheduleInput{Ref: created.Schedule.Ref, Enabled: true},
	})
	if err != nil || reenabledSchedule.Schedule == nil || !reenabledSchedule.Schedule.Enabled || reenabledSchedule.Schedule.NextRunAt == nil {
		t.Fatalf("reenable paused schedule: schedule=%#v err=%v", reenabledSchedule.Schedule, err)
	}
}

// testScheduleContractReadback creates a CONTINUE_ONE schedule, requires a complete first
// immutable revision and checks a changed second revision through detail reads. It creates a
// reusable session and binds its identity using a fixture UPDATE constrained by
// organization/project, then compares detail/list projections and continuation session with the
// same revision. Cleanup uses a separate two-second context without cancellation inheritance and
// cancels only a nonterminal fixture run. Readback consistency does not execute an occurrence or
// grant session authority from the SQL assignment.
// testScheduleContractReadback создаёт CONTINUE_ONE schedule, требует полную первую immutable
// revision и проверяет изменённую вторую revision через detail reads. Создаёт повторно
// используемую session и связывает её identity тестовым UPDATE с ограничением по
// organization/project, затем сравнивает detail/list projections и continuation session с той же
// revision. Очистка использует отдельный двухсекундный context без наследования отмены и отменяет
// только нетерминальный тестовый run. Согласованность чтения не исполняет occurrence и не выдаёт
// session authority из SQL assignment.
func testScheduleContractReadback(t *testing.T, ctx context.Context, repository *Repository) {
	t.Helper()
	seedObservedCatalogFixture(t, ctx, repository)
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.command.schedules.create",
	}, "control-api-gateway")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct schedule contract service: %v", err)
	}
	project, err := service.Execute(ctx, command.Command{
		Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "schedule-contract-project-create"},
		Payload:  command.ProjectInput{Name: "Schedule contract project", Purpose: "Verify schedule read models", Language: "en"},
	})
	if err != nil || project.Project == nil {
		t.Fatalf("create schedule contract project: project=%#v err=%v", project.Project, err)
	}
	agent := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref, "schedule-contract-agent", "Schedule contract agent")
	created, err := service.Execute(ctx, command.Command{
		Kind: command.CreateSchedule, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "schedule-contract-create"},
		Payload: command.ScheduleInput{
			ProjectRef: project.Project.Ref, Name: "Schedule contract readback",
			Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Preset: "DAILY", TimeOfDay: "08:15",
			Timezone: "UTC", Input: map[string]any{"task": "Verify the schedule read model.", "limit": float64(10)},
			SessionPolicy: "CONTINUE_ONE", NotificationPolicy: "CONTROL_CENTER_ONLY",
		},
	})
	if err != nil || created.Schedule == nil {
		t.Fatalf("create schedule contract fixture: schedule=%#v err=%v", created.Schedule, err)
	}
	if created.Schedule.CurrentRevision.Ref == "" || created.Schedule.CurrentRevision.Revision != 1 ||
		created.Schedule.CurrentRevision.Digest == "" || created.Schedule.CurrentRevision.Target.Ref != agent.Ref {
		t.Fatalf("create schedule omitted current revision: %#v", created.Schedule)
	}
	initialDetail, err := service.GetSchedule(ctx, owner, created.Schedule.Ref)
	if err != nil {
		t.Fatalf("get schedule before continuation binding: %v", err)
	}
	assertScheduleContractReadback(t, initialDetail, created.Schedule.CurrentRevision, "")
	updateVersion := initialDetail.Version
	updated, err := service.Execute(ctx, command.Command{
		Kind: command.UpdateSchedule, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "schedule-contract-update", ExpectedVersion: &updateVersion},
		Payload: command.ScheduleInput{
			Ref: created.Schedule.Ref, Name: "Updated schedule contract readback",
			Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Preset: "WEEKDAYS", TimeOfDay: "09:45",
			Timezone: "Europe/Saratov", Input: map[string]any{"task": "Verify the updated immutable revision.", "limit": float64(20)},
			SessionPolicy: "CONTINUE_ONE", NotificationPolicy: "CONTROL_CENTER_ONLY",
		},
	})
	if err != nil || updated.Schedule == nil || updated.Schedule.CurrentRevision.Revision != 2 ||
		updated.Schedule.CurrentRevision.Ref == created.Schedule.CurrentRevision.Ref ||
		updated.Schedule.CurrentRevision.Input["task"] != "Verify the updated immutable revision." {
		t.Fatalf("update schedule current revision: schedule=%#v err=%v", updated.Schedule, err)
	}
	updatedDetail, err := service.GetSchedule(ctx, owner, created.Schedule.Ref)
	if err != nil {
		t.Fatalf("get updated schedule contract readback: %v", err)
	}
	assertScheduleContractReadback(t, updatedDetail, updated.Schedule.CurrentRevision, "")

	run, err := service.Execute(ctx, command.Command{
		Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "schedule-contract-session-create"},
		Payload: command.LaunchRunInput{
			ProjectRef: project.Project.Ref, Title: "Schedule continuation session", Task: "Create a reusable session.",
			Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref},
		},
	})
	if err != nil || run.Run == nil || run.Run.SessionRef == "" {
		t.Fatalf("create schedule continuation session: run=%#v err=%v", run.Run, err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cleanupCancel()
		current, cleanupErr := service.GetRun(cleanupCtx, owner, run.Run.Ref)
		if cleanupErr != nil {
			t.Errorf("read schedule continuation run during fixture cleanup: %v", cleanupErr)
			return
		}
		if current.State == "SUCCEEDED" || current.State == "FAILED" || current.State == "CANCELLED" {
			return
		}
		version := current.Version
		cancelled, cleanupErr := service.Execute(cleanupCtx, command.Command{
			Kind: command.CancelRun, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: "schedule-contract-session-cleanup", ExpectedVersion: &version},
			Payload:  command.RunCommandInput{RunRef: current.Ref, Reason: "Component fixture cleanup"},
		})
		if cleanupErr != nil || cancelled.Run == nil || cancelled.Run.State != "CANCELLED" {
			t.Errorf("cancel schedule continuation fixture: run=%#v err=%v", cancelled.Run, cleanupErr)
		}
	})
	tag, err := repository.pool.Exec(ctx, `
UPDATE control_plane.schedules schedule
SET continue_session_id = session.id,
    updated_at = clock_timestamp()
FROM control_plane.sessions session
WHERE schedule.ref = $1
  AND session.ref = $2
  AND session.organization_id = schedule.organization_id
  AND session.project_id = schedule.project_id
`, created.Schedule.Ref, run.Run.SessionRef)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("bind schedule continuation session: rows=%d err=%v", tag.RowsAffected(), err)
	}

	detail, err := service.GetSchedule(ctx, owner, created.Schedule.Ref)
	if err != nil {
		t.Fatalf("get schedule contract readback: %v", err)
	}
	assertScheduleContractReadback(t, detail, updated.Schedule.CurrentRevision, run.Run.SessionRef)
	items, _, err := service.ListSchedules(ctx, owner, query.Filter{ProjectRef: project.Project.Ref, Page: query.Page{Size: 20}})
	if err != nil {
		t.Fatalf("list schedule contract readback: %v", err)
	}
	for _, item := range items {
		if item.Ref == created.Schedule.Ref {
			assertScheduleContractReadback(t, item, detail.CurrentRevision, run.Run.SessionRef)
			return
		}
	}
	t.Fatalf("created schedule %q is absent from list readback", created.Schedule.Ref)
}

// assertScheduleContractReadback requires the expected continuation-session ref and exact
// current-revision identity, number, digest, name, target, schedule expression/timezone, deeply
// equal input and session/notification policies. CreatedAt must be nonzero but is not compared to
// the expected timestamp. Any mismatch fails the test; the helper neither recomputes the digest
// nor validates runtime authority or scheduling execution.
// assertScheduleContractReadback требует ожидаемый continuation-session ref и точные identity,
// номер, digest, name, target, schedule expression/timezone текущей revision, глубоко равный input
// и session/notification policies. CreatedAt должен быть ненулевым, но не сравнивается с ожидаемым
// timestamp. Любое несовпадение завершает тест; helper не пересчитывает digest и не проверяет
// runtime authority или исполнение расписания.
func assertScheduleContractReadback(t *testing.T, item entity.Schedule, expectedRevision entity.ScheduleRevision, expectedSessionRef string) {
	t.Helper()
	if item.ContinueSessionRef != expectedSessionRef {
		t.Fatalf("schedule continuation session = %q, want %q", item.ContinueSessionRef, expectedSessionRef)
	}
	revision := item.CurrentRevision
	if revision.Ref != expectedRevision.Ref || revision.Revision != expectedRevision.Revision ||
		revision.Digest != expectedRevision.Digest || revision.Name != expectedRevision.Name ||
		revision.Target.Type != expectedRevision.Target.Type || revision.Target.Ref != expectedRevision.Target.Ref ||
		revision.Preset != expectedRevision.Preset || revision.CronExpression != expectedRevision.CronExpression ||
		revision.Timezone != expectedRevision.Timezone || !reflect.DeepEqual(revision.Input, expectedRevision.Input) ||
		revision.SessionPolicy != expectedRevision.SessionPolicy ||
		revision.NotificationPolicy != expectedRevision.NotificationPolicy || revision.CreatedAt.IsZero() {
		t.Fatalf("schedule current revision is incomplete: got=%#v want=%#v", revision, expectedRevision)
	}
}

// testIdempotencyOCCAndConcurrentRuns replays an identical project command, rejects changed intent
// under the same key and verifies current/stale project versions. Two goroutine submissions of one
// run command must resolve to one ref and consistent project detail/list counters; after
// cancellation, two distinct keys/inputs must create different refs. It checks every returned
// error/Run and cancels all created runs. Buffered result channels collect outcomes without an
// explicit start barrier, so this component fixture is not a proof of every race interleaving or
// actual runtime execution.
// testIdempotencyOCCAndConcurrentRuns повторяет одинаковую project command, запрещает изменённый
// intent с тем же key и проверяет текущую/устаревшую project version. Две отправки одной run
// command из goroutines должны дать один ref и согласованные project detail/list counters; после
// отмены два разных keys/inputs должны создать разные refs. Проверяет каждую ошибку/Run и отменяет
// все созданные runs. Buffered result channels собирают результаты без явного start barrier,
// поэтому компонентная оснастка не доказывает все варианты гонки или реальное исполнение runtime.
func testIdempotencyOCCAndConcurrentRuns(t *testing.T, ctx context.Context, repository *Repository) {
	t.Helper()
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.projects.create",
	}, "control-api-gateway")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct idempotency service: %v", err)
	}
	projectCommand := command.Command{Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "idempotency-project-1"}, Payload: command.ProjectInput{
			Name: "Procurement", Purpose: "Coordinate supplier selection", Language: "en",
		}}
	first, err := service.Execute(ctx, projectCommand)
	if err != nil || first.Project == nil {
		t.Fatalf("create idempotent project: result=%#v err=%v", first.Project, err)
	}
	replayed, err := service.Execute(ctx, projectCommand)
	if err != nil || replayed.Project == nil || replayed.Project.Ref != first.Project.Ref {
		t.Fatalf("replay identical project intent: result=%#v err=%v", replayed.Project, err)
	}
	different := projectCommand
	different.Payload = command.ProjectInput{Name: "Different project", Purpose: "Different intent", Language: "en"}
	if _, err := service.Execute(ctx, different); !errors.Is(err, domainerrs.ErrIdempotencyReuse) {
		t.Fatalf("reuse idempotency key with different intent: %v", err)
	}
	projectVersion := first.Project.Version
	updated, err := service.Execute(ctx, command.Command{Kind: command.UpdateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "idempotency-project-update", ExpectedVersion: &projectVersion},
		Payload:  command.ProjectInput{Ref: first.Project.Ref, Name: "Supplier procurement", Purpose: "Select and onboard suppliers", Language: "en"},
	})
	if err != nil || updated.Project == nil || updated.Project.Version != projectVersion+1 {
		t.Fatalf("update project with current version: result=%#v err=%v", updated.Project, err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.UpdateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "idempotency-project-stale-update", ExpectedVersion: &projectVersion},
		Payload:  command.ProjectInput{Ref: first.Project.Ref, Name: "Stale update", Purpose: "Must not apply", Language: "en"},
	}); !errors.Is(err, domainerrs.ErrVersionMismatch) {
		t.Fatalf("accept stale project version: %v", err)
	}
	agent := createLifecycleAgent(t, ctx, service, owner, first.Project.Ref, "concurrent-run-agent", "Procurement analyst")
	// runResult pairs the Result and error of one asynchronous LaunchRun submission for same-intent
	// and distinct-intent channel collectors. Receivers reject errors/missing Run before copying run
	// values and comparing refs; the envelope carries no authority, ordering guarantee or
	// synchronization outside its channel.
	// runResult связывает Result и ошибку одной асинхронной отправки LaunchRun для channel collectors
	// одинакового и разного intent. Получатели отклоняют ошибки/отсутствующий Run до копирования run
	// values и сравнения refs; оболочка не несёт полномочий, гарантии порядка или синхронизации вне
	// канала.
	type runResult struct {
		result command.Result
		err    error
	}
	sharedCommand := command.Command{Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "concurrent-same-intent-run"}, Payload: command.LaunchRunInput{
			ProjectRef: first.Project.Ref, Title: "Evaluate shared supplier", Task: "Evaluate the same bounded supplier profile.",
			Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Input: map[string]any{"supplier": "shared"},
		}}
	sharedResults := make(chan runResult, 2)
	for range 2 {
		go func() {
			result, executeErr := service.Execute(ctx, sharedCommand)
			sharedResults <- runResult{result: result, err: executeErr}
		}()
	}
	sharedRuns := make([]entity.Run, 0, 2)
	for range 2 {
		outcome := <-sharedResults
		if outcome.err != nil || outcome.result.Run == nil {
			t.Fatalf("create same-intent concurrent run: result=%#v err=%v", outcome.result.Run, outcome.err)
		}
		sharedRuns = append(sharedRuns, *outcome.result.Run)
	}
	if sharedRuns[0].Ref != sharedRuns[1].Ref {
		t.Fatalf("same idempotency scope created different runs: %s %s", sharedRuns[0].Ref, sharedRuns[1].Ref)
	}
	projectReadback, err := service.GetProject(ctx, owner, first.Project.Ref)
	if err != nil || projectReadback.AgentCount != 1 || projectReadback.WorkflowCount != 0 || projectReadback.ActiveRunCount != 1 || projectReadback.PendingGateCount != 0 {
		t.Fatalf("project counters after run creation: project=%#v err=%v", projectReadback, err)
	}
	projects, _, actions, err := service.ListProjects(ctx, owner, query.Filter{Page: query.Page{Size: 100}})
	if err != nil || !contains(actions, "CREATE_PROJECT") {
		t.Fatalf("list project counters: actions=%v err=%v", actions, err)
	}
	var listed *entity.Project
	for index := range projects {
		if projects[index].Ref == first.Project.Ref {
			listed = &projects[index]
			break
		}
	}
	if listed == nil || listed.AgentCount != 1 || listed.ActiveRunCount != 1 {
		t.Fatalf("listed project counters: project=%#v", listed)
	}
	sharedVersion := sharedRuns[0].Version
	if cancelled, err := service.Execute(ctx, command.Command{Kind: command.CancelRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "concurrent-same-intent-cancel", ExpectedVersion: &sharedVersion},
		Payload:  command.RunCommandInput{RunRef: sharedRuns[0].Ref, Reason: "Component test cleanup"},
	}); err != nil || cancelled.Run == nil || cancelled.Run.State != "CANCELLED" {
		t.Fatalf("cancel same-intent concurrent run: run=%#v err=%v", cancelled.Run, err)
	}
	results := make(chan runResult, 2)
	for index := 1; index <= 2; index++ {
		index := index
		go func() {
			result, executeErr := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
				Mutation: value.Mutation{IdempotencyKey: "concurrent-run-" + leftPad(index, 2)}, Payload: command.LaunchRunInput{
					ProjectRef: first.Project.Ref, Title: "Evaluate supplier " + leftPad(index, 2), Task: "Evaluate the bounded supplier profile.",
					Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Input: map[string]any{"supplier": index},
				}})
			results <- runResult{result: result, err: executeErr}
		}()
	}
	createdRuns := make([]entity.Run, 0, 2)
	for range 2 {
		outcome := <-results
		if outcome.err != nil || outcome.result.Run == nil {
			t.Fatalf("create concurrent run: result=%#v err=%v", outcome.result.Run, outcome.err)
		}
		createdRuns = append(createdRuns, *outcome.result.Run)
	}
	if createdRuns[0].Ref == createdRuns[1].Ref {
		t.Fatalf("concurrent run creation returned duplicate ref %s", createdRuns[0].Ref)
	}
	for index := range createdRuns {
		version := createdRuns[index].Version
		cancelled, err := service.Execute(ctx, command.Command{Kind: command.CancelRun, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: "concurrent-run-cancel-" + leftPad(index+1, 2), ExpectedVersion: &version},
			Payload:  command.RunCommandInput{RunRef: createdRuns[index].Ref, Reason: "Component test cleanup"},
		})
		if err != nil || cancelled.Run == nil || cancelled.Run.State != "CANCELLED" {
			t.Fatalf("cancel concurrent run %d: run=%#v err=%v", index+1, cancelled.Run, err)
		}
	}
}

// testHumanGateLifecycle executes a published step through coordinator/delegation commands before checking its WAITING_HUMAN result gate.
// APPROVE queues the exact legacy callback; only callback completion closes the root. A new decision key remains AlreadyResolved.
// REQUEST_CHANGES creates a separate physical child and preserves the first gate, then a new result gate precedes the final callback.
// Card counters and historical source/consequence checks use actual owner reads;
// these fixture commands do not represent a human review or running agent.
// testHumanGateLifecycle исполняет опубликованный этап через coordinator/delegation commands до проверки его WAITING_HUMAN result gate.
// APPROVE ставит exact legacy callback; только completion callback закрывает root. Новый decision key остаётся AlreadyResolved.
// REQUEST_CHANGES создаёт отдельный physical child и сохраняет первый gate; новый result gate предшествует final callback.
// Card counters и исторические source/consequence проверяются по actual owner reads;
// тестовые команды не являются ручным review или работающим агентом.
func testHumanGateLifecycle(t *testing.T, ctx context.Context, repository *Repository, pool *pgxpool.Pool, afterApproval func(*platformservice.Service, value.Principal, value.Principal, string, string)) {
	seedObservedCatalogFixture(t, ctx, repository)
	t.Helper()
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.owner_gates.resolve",
	}, "control-api-gateway")
	worker := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.claim",
	}, "runtime-controller")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct gate service: %v", err)
	}
	project, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "gate-project-1"}, Payload: command.ProjectInput{
			Name: "Legal review", Purpose: "Review business documents", Language: "en",
		}})
	if err != nil || project.Project == nil {
		t.Fatalf("create gate project: result=%#v err=%v", project.Project, err)
	}
	reviewer := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref, "gate-reviewer", "Legal reviewer")
	if afterApproval != nil {
		for _, capability := range []string{"platform.run.delegate", runtimecontract.ArtifactCapability} {
			assigned, err := service.Execute(ctx, command.Command{Kind: command.ChangeAgentCapability, Principal: owner,
				Mutation: value.Mutation{IdempotencyKey: "gate-capability-" + capability, ExpectedVersion: &reviewer.Version}, Payload: command.AgentBindingInput{AgentRef: reviewer.Ref, BindingRef: capability, Enabled: true}})
			if err != nil {
				t.Fatal("enable reviewed file", err)
			}
			reviewer = *assigned.Agent
		}
	}
	draft := entity.WorkflowVersion{Ref: "draft", Name: "Contract review", Purpose: "Prepare a contract recommendation",
		CoordinatorAgentRef: reviewer.Ref, VersionNumber: 1, Concurrency: 1, TimeoutSeconds: 3600,
		CompletionCriteria: "A recommendation is approved by the owner", ResultSchema: map[string]any{},
		Inputs: []entity.WorkflowInputField{{Key: "contract", Label: "Contract", Type: "TEXT", Required: true}},
		Steps: []entity.WorkflowStep{{Key: "review", Position: 1, Name: "Review contract", AgentRef: reviewer.Ref,
			Instructions: "Review the contract and prepare a recommendation.", TimeoutSeconds: 900,
			ExpectedResult: "A bounded recommendation", HumanGateAfter: true, GateDecisions: []string{"APPROVE", "REJECT", "REQUEST_CHANGES", "CANCEL"}}},
	}
	if afterApproval != nil {
		draft.Steps[0].RequiredCapabilityKeys = []string{runtimecontract.ArtifactCapability}
	}
	created, err := service.Execute(ctx, command.Command{Kind: command.CreateWorkflow, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "gate-workflow-create"}, Payload: command.WorkflowInput{
			ProjectRef: project.Project.Ref, Name: draft.Name, Purpose: draft.Purpose, CoordinatorAgentRef: reviewer.Ref, Draft: &draft,
		}})
	if err != nil || created.Workflow == nil {
		t.Fatalf("create gate workflow: result=%#v err=%v", created.Workflow, err)
	}
	workflowVersion := created.Workflow.Version
	validated, err := service.Execute(ctx, command.Command{Kind: command.ValidateWorkflow, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "gate-workflow-validate", ExpectedVersion: &workflowVersion},
		Payload:  command.WorkflowInput{Ref: created.Workflow.Ref},
	})
	if err != nil || validated.Workflow == nil || validated.Workflow.State != "VALID" {
		t.Fatalf("validate gate workflow: result=%#v err=%v", validated.Workflow, err)
	}
	workflowVersion = validated.Workflow.Version
	published, err := service.Execute(ctx, command.Command{Kind: command.PublishWorkflow, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "gate-workflow-publish", ExpectedVersion: &workflowVersion},
		Payload:  command.WorkflowInput{Ref: created.Workflow.Ref},
	})
	if err != nil || published.Workflow == nil || published.Workflow.State != "PUBLISHED" {
		t.Fatalf("publish gate workflow: result=%#v err=%v", published.Workflow, err)
	}
	launched, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "gate-run-launch"}, Payload: command.LaunchRunInput{
			ProjectRef: project.Project.Ref, Title: "Review supplier contract", Task: "Review the attached supplier terms.",
			Target: entity.RunTarget{Type: "WORKFLOW", Ref: published.Workflow.Ref}, Input: map[string]any{"contract": "supplier-terms"},
		}})
	if err != nil || launched.Run == nil {
		t.Fatalf("launch gate workflow: run=%#v err=%v", launched.Run, err)
	}
	// Выполняется опубликованный этап: model success координатора без delegate не является результатом workflow.
	openResultGate := func(runRef, key string) command.Result {
		t.Helper()
		coordinator := claimComponentExecution(t, ctx, service, worker, runRef, key+"-coordinator")
		child, err := service.Execute(ctx, command.Command{Kind: command.DelegateExecution, Principal: worker,
			Mutation: value.Mutation{IdempotencyKey: key + "-delegate"}, Payload: command.DelegateInput{
				LeaseRef: stringMap(coordinator, "leaseRef"), Fence: stringMap(coordinator, "fence"),
				Generation: runtimeRevisionMapInt64(coordinator, "generation"), TargetAgentRef: reviewer.Ref,
				WorkflowStepKey: "review", Task: "Review the exact supplier contract."}})
		if err != nil || child.Run == nil {
			t.Fatal("materialize the mandatory gated review step")
		}
		completeClaimedExecution(t, ctx, service, worker, coordinator, key+"-coordinator", false)
		claimAndCompleteRun(t, ctx, service, worker, child.Run.Ref, key+"-child", afterApproval != nil)
		root, graph, err := service.GetRunGraph(ctx, owner, runRef)
		if err != nil {
			t.Fatal("read the actual gated root after delegated completion")
		}
		return command.Result{Run: &root, Graph: &graph}
	}
	waiting := openResultGate(launched.Run.Ref, "gate-review")
	if waiting.Run == nil || waiting.Run.State != "WAITING_HUMAN" || len(waiting.Run.GateRefs) != 1 {
		t.Fatalf("open owner gate: run=%#v event=%#v", waiting.Run, waiting.Event)
	}
	cardWorkflow, cardErr := service.GetWorkflow(ctx, owner, published.Workflow.Ref)
	if cardErr != nil || cardWorkflow.CardSummary == nil || cardWorkflow.CardSummary.ActiveRunCount != 1 || cardWorkflow.CardSummary.PendingGateCount != 1 || cardWorkflow.CardSummary.LastActivityAt == nil {
		t.Fatalf("workflow gate card projection: %#v %v", cardWorkflow.CardSummary, cardErr)
	}
	cardProject, cardErr := service.GetProject(ctx, owner, project.Project.Ref)
	if cardErr != nil || cardProject.ActiveRunCount != 1 || cardProject.PendingGateCount != 1 || cardProject.LastActivityAt == nil {
		t.Fatalf("project gate card projection: %#v %v", cardProject, cardErr)
	}
	gateRef := waiting.Run.GateRefs[0]
	gateVersion := int64(1)
	resolved, err := service.Execute(ctx, command.Command{Kind: command.ResolveOwnerGate, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "gate-resolve-approve", ExpectedVersion: &gateVersion},
		Payload:  command.GateResolutionInput{GateRef: gateRef, Decision: "APPROVE", Comment: "Approved for use"},
	})
	if err != nil || resolved.Gate == nil || resolved.Gate.State != "APPROVED" || resolved.Run == nil || resolved.Run.State != "RUNNING" {
		t.Fatalf("resolve terminal owner gate: gate=%#v run=%#v err=%v", resolved.Gate, resolved.Run, err)
	}
	if afterApproval != nil {
		afterApproval(service, owner, worker, launched.Run.Ref, gateRef)
		return
	}
	accepted := claimAndCompleteRun(t, ctx, service, worker, launched.Run.Ref, "gate-accepted-callback", false)
	if accepted.Run == nil || accepted.Run.State != "SUCCEEDED" || accepted.Graph == nil || graphNodeState(accepted.Graph.Nodes, "ROOT_PROCESS") != "SUCCEEDED" {
		t.Fatal("accepted result callback did not finish the exact root graph")
	}
	testGateSourceAndHistoricalConsequences(t, ctx, repository, service, owner, *resolved.Gate, false)
	_, err = service.Execute(ctx, command.Command{Kind: command.ResolveOwnerGate, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "gate-resolve-replay", ExpectedVersion: &gateVersion},
		Payload:  command.GateResolutionInput{GateRef: gateRef, Decision: "APPROVE", Comment: "Replay"},
	})
	if !errors.Is(err, domainerrs.ErrAlreadyResolved) {
		t.Fatalf("replayed owner gate resolution error = %v, want already resolved", err)
	}
	changeRun, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "gate-change-run-launch"}, Payload: command.LaunchRunInput{
			ProjectRef: project.Project.Ref, Title: "Review revised supplier contract", Task: "Review the revised supplier terms.",
			Target: entity.RunTarget{Type: "WORKFLOW", Ref: published.Workflow.Ref}, Input: map[string]any{"contract": "supplier-terms-revised"},
		}})
	if err != nil || changeRun.Run == nil {
		t.Fatalf("launch change-request workflow: run=%#v err=%v", changeRun.Run, err)
	}
	changeWaiting := openResultGate(changeRun.Run.Ref, "gate-change-review")
	if changeWaiting.Run == nil || changeWaiting.Run.State != "WAITING_HUMAN" || len(changeWaiting.Run.GateRefs) != 1 {
		t.Fatalf("open change-request gate: run=%#v", changeWaiting.Run)
	}
	changeGateVersion := int64(1)
	changes, err := service.Execute(ctx, command.Command{Kind: command.ResolveOwnerGate, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "gate-resolve-changes", ExpectedVersion: &changeGateVersion},
		Payload: command.GateResolutionInput{GateRef: changeWaiting.Run.GateRefs[0], Decision: "REQUEST_CHANGES",
			Comment: "Add the termination risk and propose a mitigation."},
	})
	if err != nil || changes.Gate == nil || changes.Gate.State != "CHANGES_REQUESTED" || changes.Run == nil || changes.Run.State != "RUNNING" {
		t.Fatalf("request workflow changes: gate=%#v run=%#v err=%v", changes.Gate, changes.Run, err)
	}
	var reworkRunRef string
	if changes.Graph != nil {
		for _, node := range changes.Graph.Nodes {
			if node.Type == "AGENT_EXECUTION" && node.State == "QUEUED" {
				if reworkRunRef != "" {
					t.Fatal("owner rework created more than one queued execution")
				}
				reworkRunRef = node.RunRef
			}
		}
	}
	if reworkRunRef == "" || reworkRunRef == changeRun.Run.Ref {
		t.Fatal("owner changes did not create an exact separate rework execution")
	}
	claimAndCompleteRun(t, ctx, service, worker, reworkRunRef, "gate-change-rework", false)
	reworkedRoot, err := service.GetRun(ctx, owner, changeRun.Run.Ref)
	if err != nil {
		t.Fatal("read exact root after owner rework")
	}
	reworked := command.Result{Run: &reworkedRoot}
	if reworked.Run == nil || reworked.Run.State != "WAITING_HUMAN" || len(reworked.Run.GateRefs) != 2 {
		t.Fatalf("open gate after requested changes: run=%#v", reworked.Run)
	}
	secondGateVersion := int64(1)
	finalGateRef := reworked.Run.GateRefs[len(reworked.Run.GateRefs)-1]
	final, err := service.Execute(ctx, command.Command{Kind: command.ResolveOwnerGate, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "gate-resolve-rework", ExpectedVersion: &secondGateVersion},
		Payload:  command.GateResolutionInput{GateRef: finalGateRef, Decision: "APPROVE", Comment: "Rework approved"},
	})
	if err != nil || final.Run == nil || final.Run.State != "RUNNING" {
		t.Fatalf("approve reworked workflow: run=%#v err=%v", final.Run, err)
	}
	finished := claimAndCompleteRun(t, ctx, service, worker, changeRun.Run.Ref, "gate-reworked-callback", false)
	if finished.Run == nil || finished.Run.State != "SUCCEEDED" {
		t.Fatal("approved rework callback did not finish the exact workflow")
	}
	testOwnerGateList(t, ctx, service, owner, project.Project.Ref)
	t.Run("mattermost_decision_only", func(t *testing.T) {
		testMattermostWorkflowGate(t, ctx, repository, pool, service, owner, worker, project.Project.Ref, published.Workflow.Ref, openResultGate)
	})
}

// testCoordinatorOwnedWorkflow publishes a workflow whose only stage belongs to its coordinator
// and verifies that this exact stage is available without a global delegation capability. Bounded
// polling allows up to sixteen empty cleanup-progress results but never accepts a foreign run.
// Completing before executing the stage must fail with RUNTIME_WORKFLOW_INCOMPLETE and leave no
// planned execution. The valid path materializes a child without inherited delegation targets,
// keeps the root active after coordinator completion, then completes child and parent continuation
// successfully with no planned nodes. No external coordinator process is executed.
// testCoordinatorOwnedWorkflow публикует workflow с единственной стадией собственного coordinator
// и проверяет доступность этой точной стадии без общей delegation capability. Ограниченный polling
// допускает до шестнадцати пустых результатов продвижения cleanup, но не принимает чужой run.
// Completion до исполнения стадии должен дать RUNTIME_WORKFLOW_INCOMPLETE без оставшегося planned
// execution. Допустимый путь материализует child без унаследованных delegation targets, оставляет
// root активным после coordinator completion, затем успешно завершает child и parent continuation
// без planned nodes. Внешний coordinator process не исполняется.
func testCoordinatorOwnedWorkflow(t *testing.T, ctx context.Context, service *platformservice.Service, owner, worker value.Principal, projectRef string, coordinator entity.Agent) {
	t.Helper()
	draft := entity.WorkflowVersion{
		Ref: "draft", Name: "Coordinator-owned stage", Purpose: "Execute one bounded stage",
		CoordinatorAgentRef: coordinator.Ref, VersionNumber: 1, Concurrency: 1, TimeoutSeconds: 1800,
		Instructions: "Run the assigned stage and report its result.", CompletionCriteria: "The stage has completed.", ResultSchema: map[string]any{},
		Steps: []entity.WorkflowStep{{Key: "self-review", Position: 1, Name: "Review", AgentRef: coordinator.Ref,
			Instructions: "Review the bounded input.", TimeoutSeconds: 600, ExpectedResult: "Review summary"}},
	}
	created, err := service.Execute(ctx, command.Command{Kind: command.CreateWorkflow, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "self-stage-workflow-create"}, Payload: command.WorkflowInput{
			ProjectRef: projectRef, Name: draft.Name, Purpose: draft.Purpose, CoordinatorAgentRef: coordinator.Ref, Draft: &draft,
		}})
	if err != nil || created.Workflow == nil {
		t.Fatalf("create coordinator-owned Workflow: %v", err)
	}
	version := created.Workflow.Version
	validated, err := service.Execute(ctx, command.Command{Kind: command.ValidateWorkflow, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "self-stage-workflow-validate", ExpectedVersion: &version},
		Payload:  command.WorkflowInput{Ref: created.Workflow.Ref}})
	if err != nil || validated.Workflow == nil || validated.Workflow.State != "VALID" {
		t.Fatalf("validate coordinator-owned Workflow: %v", err)
	}
	version = validated.Workflow.Version
	published, err := service.Execute(ctx, command.Command{Kind: command.PublishWorkflow, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "self-stage-workflow-publish", ExpectedVersion: &version},
		Payload:  command.WorkflowInput{Ref: created.Workflow.Ref}})
	if err != nil || published.Workflow == nil || published.Workflow.State != "PUBLISHED" {
		t.Fatalf("publish coordinator-owned Workflow: %v", err)
	}
	launch := func(key string) command.Result {
		result, launchErr := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: key}, Payload: command.LaunchRunInput{
				ProjectRef: projectRef, Target: entity.RunTarget{Type: "WORKFLOW", Ref: published.Workflow.Ref},
				Task: "Review the bounded input.",
			}})
		if launchErr != nil || result.Run == nil {
			t.Fatalf("launch coordinator-owned Workflow: %v", launchErr)
		}
		return result
	}
	claim := func(key, expectedRunRef string) map[string]any {
		for attempt := range 16 {
			result, claimErr := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
				Mutation: value.Mutation{IdempotencyKey: fmt.Sprintf("%s-%02d", key, attempt)}, Payload: command.LeaseInput{WorkloadInstance: "runtime-test", Limit: 1}})
			if claimErr != nil || len(result.RuntimeItems) > 1 {
				t.Fatalf("claim coordinator-owned stage: items=%d err=%v", len(result.RuntimeItems), claimErr)
			}
			// Worker polling может сначала атомарно закрыть более старый
			// невалидный граф и вернуть пустую выборку. Следующий poll обязан
			// продвинуть наш уже поставленный в очередь запуск.
			if len(result.RuntimeItems) == 0 {
				continue
			}
			if stringMap(result.RuntimeItems[0], "runRef") != expectedRunRef {
				t.Fatalf("claimed foreign coordinator-owned stage: got=%q want=%q", stringMap(result.RuntimeItems[0], "runRef"), expectedRunRef)
			}
			return result.RuntimeItems[0]
		}
		t.Fatal("coordinator-owned stage did not progress after bounded worker polls")
		return nil
	}
	missing := launch("self-stage-missing-launch")
	missingLease := claim("self-stage-missing-claim", missing.Run.Ref)
	targets, ok := missingLease["delegationTargets"].([]map[string]string)
	if !ok || len(targets) != 1 || targets[0]["ref"] != coordinator.Ref || targets[0]["workflowStepKey"] != "self-review" {
		t.Fatalf("coordinator without global delegation capability lost its exact own stage: %#v", missingLease["delegationTargets"])
	}
	incomplete := completeClaimedExecution(t, ctx, service, worker, missingLease, "self-stage-missing", false)
	if incomplete.Run == nil || incomplete.Run.Ref != missing.Run.Ref || incomplete.Run.State != "FAILED" ||
		incomplete.Run.SafeErrorCode != "RUNTIME_WORKFLOW_INCOMPLETE" || incomplete.Graph == nil {
		t.Fatalf("unexecuted stage was reported as complete: run=%#v", incomplete.Run)
	}
	for _, node := range incomplete.Graph.Nodes {
		if node.Type == "AGENT_EXECUTION" && node.State == "PLANNED" {
			t.Fatalf("terminal Workflow retained an open planned stage: %#v", node)
		}
	}
	executed := launch("self-stage-executed-launch")
	coordinatorLease := claim("self-stage-executed-claim", executed.Run.Ref)
	delegated, err := service.Execute(ctx, command.Command{Kind: command.DelegateExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "self-stage-delegate"}, Payload: command.DelegateInput{
			LeaseRef: stringMap(coordinatorLease, "leaseRef"), Fence: stringMap(coordinatorLease, "fence"),
			Generation: coordinatorLease["generation"].(int64), TargetAgentRef: coordinator.Ref,
			WorkflowStepKey: "self-review", Task: "Review the bounded input.",
		}})
	if err != nil || delegated.Run == nil {
		t.Fatalf("materialize coordinator-owned stage: %v", err)
	}
	childLease := claim("self-stage-child-claim", delegated.Run.Ref)
	if stringMap(childLease, "runRef") != delegated.Run.Ref {
		t.Fatalf("claimed wrong coordinator-owned child: %q", stringMap(childLease, "runRef"))
	}
	if childTargets, _ := childLease["delegationTargets"].([]map[string]string); len(childTargets) != 0 {
		t.Fatalf("stage child inherited coordinator delegation targets: %#v", childTargets)
	}
	initial := completeClaimedExecution(t, ctx, service, worker, coordinatorLease, "self-stage-coordinator", false)
	if initial.Run == nil || initial.Run.State != "RUNNING" {
		t.Fatalf("coordinator completed before stage: %#v", initial.Run)
	}
	completeClaimedExecution(t, ctx, service, worker, childLease, "self-stage-child", false)
	continuation := claim("self-stage-continuation-claim", executed.Run.Ref)
	completed := completeClaimedExecution(t, ctx, service, worker, continuation, "self-stage-continuation", false)
	if completed.Run == nil || completed.Run.Ref != executed.Run.Ref || completed.Run.State != "SUCCEEDED" || completed.Graph == nil {
		t.Fatalf("coordinator-owned stage did not complete its root: %#v", completed.Run)
	}
	for _, node := range completed.Graph.Nodes {
		if node.Type == "AGENT_EXECUTION" && node.State == "PLANNED" {
			t.Fatalf("successful Workflow retained a planned stage: %#v", node)
		}
	}
}

// testNestedDelegation seeds a synthetic workflow with an authorized coordinator and two pinned
// child targets, rejecting unknown runtime/capability and attachment launch without Files.
// Children receive distinct sessions and exact nil/empty Human Gate capability layers. Coordinator
// and child completions queue one parent-session continuation behind owner approval; replay
// preserves callbacks and usage, long callback content remains whole while event summaries stay
// bounded. Approval resumes the parent with exactly two callbacks and no completed delegation
// targets, then closes the root with aggregated usage. A separate failed-child branch cancels
// siblings and rejects late parent/child completions without creating gates or continuations.
// Commands simulate the graph lifecycle; no agent process is executed.
// testNestedDelegation подготавливает синтетический workflow с уполномоченным coordinator и двумя
// закреплёнными child targets, отклоняя неизвестные runtime/capability и launch с attachment без
// Files. Children получают разные sessions и точные nil/empty слои Human Gate capabilities.
// Завершения coordinator и children ставят одну continuation в родительской session за owner
// approval; replay сохраняет callbacks и usage, длинный callback остаётся целым при ограниченных
// event summaries. Approval продолжает parent ровно с двумя callbacks без завершённых delegation
// targets, затем закрывает root с суммарным usage. Отдельная ветка failed child отменяет siblings
// и запрещает поздние parent/child completions без создания gates или continuations. Команды
// моделируют жизненный цикл графа; процесс агента не исполняется.
func testNestedDelegation(t *testing.T, ctx context.Context, repository *Repository) {
	seedObservedCatalogFixture(t, ctx, repository)
	t.Helper()
	owner, worker := resolveExecutionLifecycleTestPrincipals(t, ctx, repository)
	toolWorker := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "runtime-controller", Operation: "platform.runtime.tool-call.record",
	}, "runtime-controller")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct delegation service: %v", err)
	}
	project, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "delegation-project-1"}, Payload: command.ProjectInput{
			Name: "Content operations", Purpose: "Prepare and review business content", Language: "en",
		}})
	if err != nil || project.Project == nil {
		t.Fatalf("create delegation project: result=%#v err=%v", project.Project, err)
	}
	runtimes, err := service.ListRuntimes(ctx, owner)
	if err != nil {
		t.Fatalf("list enabled runtime catalog: %v", err)
	}
	expectedModels := map[string]int{
		"gpt-5": 2, "non-reasoning": 1, "secondary-only": 1, bootstrapCatalogPagingModel: 1,
	}
	for _, runtime := range runtimes {
		if !runtime.Ready || runtime.Provider != "opencode-synthetic" || expectedModels[runtime.Model] == 0 {
			t.Fatalf("runtime catalog exposed an unexpected selection: %#v", runtime)
		}
		expectedModels[runtime.Model]--
	}
	for model, missing := range expectedModels {
		if missing != 0 {
			t.Fatalf("runtime catalog is missing %d selections for %q", missing, model)
		}
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.CreateAgent, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "delegation-unknown-runtime"}, Payload: command.AgentInput{
			ProjectRef: project.Project.Ref, Name: "Invalid runtime agent", Purpose: "Must not be created",
			RoleDescription: "Invalid runtime", Instructions: "This instruction is long enough for validation.", RuntimeRef: "runtime_unknown",
		}}); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("create agent accepted unknown runtime: %v", err)
	}
	coordinator := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref, "delegation-coordinator", "Content coordinator")
	firstChild := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref, "delegation-researcher", "Research specialist")
	secondChild := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref, "delegation-editor", "Content editor")
	testCoordinatorOwnedWorkflow(t, ctx, service, owner, worker, project.Project.Ref, coordinator)
	coordinatorVersion := coordinator.Version
	if _, err := service.Execute(ctx, command.Command{Kind: command.ChangeAgentCapability, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "delegation-unknown-capability", ExpectedVersion: &coordinatorVersion},
		Payload:  command.AgentBindingInput{AgentRef: coordinator.Ref, BindingRef: "platform.unknown", Enabled: true},
	}); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("grant accepted unknown capability: %v", err)
	}
	capability, err := service.Execute(ctx, command.Command{Kind: command.ChangeAgentCapability, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "delegation-capability-1", ExpectedVersion: &coordinatorVersion},
		Payload:  command.AgentBindingInput{AgentRef: coordinator.Ref, BindingRef: "platform.run.delegate", Enabled: true},
	})
	if err != nil || capability.Agent == nil || capability.Agent.Name == "" || !contains(capability.Agent.Capabilities, "platform.run.delegate") {
		t.Fatalf("grant delegation capability: result=%#v err=%v", capability.Agent, err)
	}
	workflowDraft := entity.WorkflowVersion{Ref: "draft", Name: "Campaign preparation", Purpose: "Coordinate research and editing",
		CoordinatorAgentRef: coordinator.Ref, VersionNumber: 1, Concurrency: 2, TimeoutSeconds: 3600,
		Instructions: "Delegate both bounded steps and synthesize their callbacks.", CompletionCriteria: "Both child results are synthesized.", ResultSchema: map[string]any{},
		Inputs: []entity.WorkflowInputField{{Key: "campaign", Label: "Campaign", Type: "TEXT", Required: true}},
		Steps: []entity.WorkflowStep{
			{Key: "research", Position: 1, Name: "Campaign research", AgentRef: firstChild.Ref, Instructions: "Research the bounded campaign context.", TimeoutSeconds: 900, ExpectedResult: "Research notes"},
			{Key: "editing", Position: 2, Name: "Campaign editing", AgentRef: secondChild.Ref, Instructions: "Prepare the bounded campaign copy.", TimeoutSeconds: 900, ExpectedResult: "Edited copy", HumanGateAfter: true, GateDecisions: []string{"APPROVE", "REJECT", "REQUEST_CHANGES"}},
		},
	}
	createdWorkflow, err := service.Execute(ctx, command.Command{Kind: command.CreateWorkflow, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "delegation-workflow-create"}, Payload: command.WorkflowInput{
			ProjectRef: project.Project.Ref, Name: workflowDraft.Name, Purpose: workflowDraft.Purpose,
			CoordinatorAgentRef: coordinator.Ref, Draft: &workflowDraft,
		}})
	if err != nil || createdWorkflow.Workflow == nil {
		t.Fatalf("create delegation workflow: result=%#v err=%v", createdWorkflow.Workflow, err)
	}
	workflowVersion := createdWorkflow.Workflow.Version
	validatedWorkflow, err := service.Execute(ctx, command.Command{Kind: command.ValidateWorkflow, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "delegation-workflow-validate", ExpectedVersion: &workflowVersion},
		Payload:  command.WorkflowInput{Ref: createdWorkflow.Workflow.Ref},
	})
	if err != nil || validatedWorkflow.Workflow == nil || validatedWorkflow.Workflow.State != "VALID" {
		t.Fatalf("validate delegation workflow: result=%#v err=%v", validatedWorkflow.Workflow, err)
	}
	workflowVersion = validatedWorkflow.Workflow.Version
	publishedWorkflow, err := service.Execute(ctx, command.Command{Kind: command.PublishWorkflow, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "delegation-workflow-publish", ExpectedVersion: &workflowVersion},
		Payload:  command.WorkflowInput{Ref: createdWorkflow.Workflow.Ref},
	})
	if err != nil || publishedWorkflow.Workflow == nil || publishedWorkflow.Workflow.State != "PUBLISHED" {
		t.Fatalf("publish delegation workflow: result=%#v err=%v", publishedWorkflow.Workflow, err)
	}
	workflowArtifact, err := service.UploadArtifact(ctx, owner, value.Mutation{IdempotencyKey: "delegation-artifact-upload"}, platformrepo.ArtifactUpload{
		ProjectRef: project.Project.Ref, FileName: "campaign-brief.md", MediaType: "text/markdown",
		SizeBytes: int64(len("# Campaign brief\n")), Reader: strings.NewReader("# Campaign brief\n"),
	})
	if err != nil {
		t.Fatalf("upload delegation artifact: %v", err)
	}
	workflowAttachmentSetRef := finalizedAttachmentSetRef(t, ctx, service, owner, project.Project.Ref,
		"WORKFLOW_INPUT", "delegation-attachment-set", workflowArtifact.Ref)
	if _, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "delegation-launch-without-files"}, Payload: command.LaunchRunInput{
			ProjectRef: project.Project.Ref, Title: "Prepare campaign with artifact", Task: "Coordinate the attached campaign brief.",
			Target: entity.RunTarget{Type: "WORKFLOW", Ref: publishedWorkflow.Workflow.Ref}, Input: map[string]any{"campaign": "Autumn"},
			AttachmentSetRef: workflowAttachmentSetRef,
		}}); !errors.Is(err, domainerrs.ErrCapabilityRequired) {
		t.Fatalf("launch workflow with artifact without Files capability: %v", err)
	}
	launched, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "delegation-launch-1"}, Payload: command.LaunchRunInput{
			ProjectRef: project.Project.Ref, Title: "Prepare campaign brief", Task: "Coordinate research and editing.",
			Target: entity.RunTarget{Type: "WORKFLOW", Ref: publishedWorkflow.Workflow.Ref}, Input: map[string]any{"campaign": "Autumn"},
		}})
	if err != nil || launched.Run == nil {
		t.Fatalf("launch delegation coordinator: run=%#v err=%v", launched.Run, err)
	}
	coordinatorClaim, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "delegation-coordinator-claim"}, Payload: command.LeaseInput{WorkloadInstance: "runtime-test", Limit: 1}})
	if err != nil || len(coordinatorClaim.RuntimeItems) != 1 {
		t.Fatalf("claim delegation coordinator: claims=%d err=%v", len(coordinatorClaim.RuntimeItems), err)
	}
	coordinatorLease := coordinatorClaim.RuntimeItems[0]
	delegationCatalog, ok := coordinatorLease["delegationTargets"].([]map[string]string)
	if !ok || len(delegationCatalog) != 2 {
		t.Fatalf("workflow coordinator did not receive the pinned target catalog: %#v", coordinatorLease["delegationTargets"])
	}
	stepByAgent := map[string]string{}
	for _, target := range delegationCatalog {
		stepByAgent[target["ref"]] = target["workflowStepKey"]
	}
	delegations := []struct {
		key   string
		agent entity.Agent
	}{
		{key: "delegation-first", agent: firstChild},
		{key: "delegation-second", agent: secondChild},
	}
	for _, item := range delegations {
		delegated, err := service.Execute(ctx, command.Command{Kind: command.DelegateExecution, Principal: worker,
			Mutation: value.Mutation{IdempotencyKey: item.key}, Payload: command.DelegateInput{
				LeaseRef: stringMap(coordinatorLease, "leaseRef"), Fence: stringMap(coordinatorLease, "fence"),
				Generation: coordinatorLease["generation"].(int64), TargetAgentRef: item.agent.Ref, WorkflowStepKey: stepByAgent[item.agent.Ref],
				Task: "Complete the assigned part of the campaign brief.", Input: map[string]any{"part": item.key},
			}})
		if err != nil || delegated.Run == nil || stringMap(delegated.Runtime, "callbackEdgeRef") == "" {
			t.Fatalf("delegate %s child: run=%#v runtime=%v err=%v", item.key, delegated.Run, delegated.Runtime, err)
		}
		toolCall, err := service.Execute(ctx, command.Command{Kind: command.RecordRunToolCall, Principal: toolWorker,
			Mutation: value.Mutation{IdempotencyKey: item.key + "-tool-call"}, Payload: command.RunToolCallInput{
				LeaseRef: stringMap(coordinatorLease, "leaseRef"), Fence: stringMap(coordinatorLease, "fence"),
				Generation: coordinatorLease["generation"].(int64), CallRef: "tcl_" + item.key,
				Tool: "delegate_agent", CapabilityRef: "platform.run.delegate", State: "SUCCEEDED", Revision: 2,
				SafeResult: "delegate_agent:completed", SafeParameters: map[string]any{
					"target_agent_ref": item.agent.Ref, "workflow_step_key": stepByAgent[item.agent.Ref],
				},
			}})
		if err != nil || toolCall.Event == nil || toolCall.Event.ToolCall == nil ||
			toolCall.Event.Actor.Kind != "AGENT" || toolCall.Event.ToolCall.Tool != "delegate_agent" {
			t.Fatalf("record %s delegation tool call: event=%#v err=%v", item.key, toolCall.Event, err)
		}
	}
	claimedChildren, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "delegation-children-claim"}, Payload: command.LeaseInput{WorkloadInstance: "runtime-test", Limit: 2}})
	if err != nil || len(claimedChildren.RuntimeItems) != 2 {
		t.Fatalf("claim delegated children: claims=%d err=%v", len(claimedChildren.RuntimeItems), err)
	}
	childSessions := map[string]struct{}{}
	var regularChildLease, gatedChildLease map[string]any
	for _, lease := range claimedChildren.RuntimeItems {
		childSession := stringMap(lease, "sessionRef")
		if childSession == "" || childSession == stringMap(coordinatorLease, "sessionRef") {
			t.Fatalf("child execution reused the parent FIFO session: child=%q parent=%q", childSession, stringMap(coordinatorLease, "sessionRef"))
		}
		childSessions[childSession] = struct{}{}
		switch stringMap(lease, "agentRef") {
		case firstChild.Ref:
			regularChildLease = lease
		case secondChild.Ref:
			gatedChildLease = lease
		}
	}
	if len(childSessions) != 2 || regularChildLease == nil || gatedChildLease == nil {
		t.Fatalf("parallel children did not receive distinct attributable sessions: sessions=%#v claims=%#v", childSessions, claimedChildren.RuntimeItems)
	}
	regularPrompt, regularOK := regularChildLease["promptSnapshot"].(entity.PromptMaterializationSnapshot)
	gatedPrompt, gatedOK := gatedChildLease["promptSnapshot"].(entity.PromptMaterializationSnapshot)
	if !regularOK || !gatedOK || regularPrompt.HumanGateCapabilities != nil ||
		gatedPrompt.HumanGateCapabilities == nil || len(gatedPrompt.HumanGateCapabilities) != 0 {
		t.Fatalf("claim did not preserve exact Human Gate authority layers: regular=%#v gated=%#v", regularPrompt, gatedPrompt)
	}
	parentPrompt, ok := coordinatorLease["promptSnapshot"].(entity.PromptMaterializationSnapshot)
	if !ok || parentPrompt.Variables["runtime.delegator"] != "" || parentPrompt.Variables["user.ref"] == "" {
		t.Fatal("coordinator prompt lost the initiator or invented a delegator")
	}
	for _, child := range []struct {
		agent  entity.Agent
		prompt entity.PromptMaterializationSnapshot
	}{{firstChild, regularPrompt}, {secondChild, gatedPrompt}} {
		vars := child.prompt.Variables
		if child.prompt.ProjectRef != project.Project.Ref {
			t.Fatal("delegated prompt did not preserve the authoritative project reference")
		}
		var delegator map[string]string
		if err := json.Unmarshal([]byte(vars["runtime.delegator"]), &delegator); err != nil ||
			delegator["ref"] != coordinator.Ref || delegator["name"] != coordinator.Name {
			t.Fatal("delegated prompt did not identify its direct coordinator")
		}
		for key, expected := range map[string]string{
			"workflow.ref": publishedWorkflow.Workflow.Ref,
			"agent.ref":    child.agent.Ref, "agent.name": child.agent.Name, "agent.purpose": child.agent.Purpose,
			"agent.description": child.agent.RoleDescription, "step.key": stepByAgent[child.agent.Ref],
			"user.ref": parentPrompt.Variables["user.ref"], "user.name": parentPrompt.Variables["user.name"],
		} {
			if expected == "" || vars[key] != expected {
				t.Errorf("delegated prompt did not preserve %s", key)
			}
		}
	}
	coordinatorCompleted := completeClaimedExecution(t, ctx, service, worker, coordinatorLease, "delegation-coordinator", false)
	if coordinatorCompleted.Run == nil || coordinatorCompleted.Run.State != "RUNNING" || coordinatorCompleted.Graph == nil {
		t.Fatalf("coordinator completion before callbacks changed the run incorrectly: run=%#v graph=%#v", coordinatorCompleted.Run, coordinatorCompleted.Graph)
	}
	gatedChild := completeClaimedExecution(t, ctx, service, worker, gatedChildLease, "delegation-child-gated", false)
	if gatedChild.Run == nil || gatedChild.Run.State != "SUCCEEDED" || len(gatedChild.Run.GateRefs) != 1 || gatedChild.Run.Usage != turnUsageFixture() {
		t.Fatalf("gated child completion did not open the owner gate: %#v", gatedChild.Run)
	}
	gatedRoot, err := service.GetRun(ctx, owner, launched.Run.Ref)
	if err != nil || gatedRoot.State != "WAITING_HUMAN" || len(gatedRoot.GateRefs) != 1 {
		t.Fatalf("gated child completion did not block the root run: run=%#v err=%v", gatedRoot, err)
	}
	longChildSummary := strings.Repeat("Р", 2001)
	regularChild := completeClaimedExecutionWithSummary(t, ctx, service, worker, regularChildLease, "delegation-child-regular", false, longChildSummary)
	if regularChild.Run == nil || regularChild.Run.Usage != turnUsageFixture() {
		t.Fatalf("regular child completion usage = %#v", regularChild.Run)
	}
	waitingForOwner, err := service.GetRun(ctx, owner, launched.Run.Ref)
	if err != nil || waitingForOwner.State != "WAITING_HUMAN" || len(waitingForOwner.GateRefs) != 1 {
		t.Fatalf("human-gated delegated step did not open exactly one owner gate: run=%#v err=%v", waitingForOwner, err)
	}
	if regularChild.Graph == nil {
		t.Fatal("regular child completion did not return the authoritative graph")
	}
	preApprovalContinuationEdges := 0
	preApprovalContinuationState := ""
	for _, edge := range regularChild.Graph.Edges {
		if edge.Type != "CONTINUES" {
			continue
		}
		preApprovalContinuationEdges++
		for _, node := range regularChild.Graph.Nodes {
			if node.Ref == edge.TargetNodeRef {
				preApprovalContinuationState = node.State
			}
		}
	}
	if preApprovalContinuationEdges != 1 || preApprovalContinuationState != "QUEUED" {
		t.Fatalf("callback continuation was not queued behind the owner gate: edges=%#v nodes=%#v", regularChild.Graph.Edges, regularChild.Graph.Nodes)
	}
	blockedClaim, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "delegation-continuation-blocked-claim"}, Payload: command.LeaseInput{WorkloadInstance: "runtime-test", Limit: 1}})
	if err != nil || len(blockedClaim.RuntimeItems) != 0 {
		t.Fatalf("continuation became claimable before owner approval: claims=%#v err=%v", blockedClaim.RuntimeItems, err)
	}
	for index, item := range []struct {
		lease         map[string]any
		key           string
		resultSummary string
	}{
		{lease: gatedChildLease, key: "delegation-child-gated", resultSummary: "Customer response prepared"},
		{lease: regularChildLease, key: "delegation-child-regular", resultSummary: longChildSummary},
	} {
		replayed := completeClaimedExecutionWithSummary(t, ctx, service, worker, item.lease, item.key, false, item.resultSummary)
		if replayed.Run == nil || replayed.Graph == nil || replayed.Run.Usage != turnUsageFixture() {
			t.Fatalf("replay child completion %d lost authoritative result: %#v", index+1, replayed)
		}
	}
	gateVersion := int64(1)
	approved, err := service.Execute(ctx, command.Command{Kind: command.ResolveOwnerGate, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "delegation-gate-approve", ExpectedVersion: &gateVersion},
		Payload:  command.GateResolutionInput{GateRef: waitingForOwner.GateRefs[0], Decision: "APPROVE", Comment: "Campaign proposal approved"},
	})
	if err != nil || approved.Run == nil || approved.Run.State != "RUNNING" {
		t.Fatalf("approve delegated workflow gate: run=%#v err=%v", approved.Run, err)
	}
	continuationClaim, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "delegation-continuation-claim"}, Payload: command.LeaseInput{WorkloadInstance: "runtime-test", Limit: 1}})
	if err != nil || len(continuationClaim.RuntimeItems) != 1 {
		t.Fatalf("claim coordinator continuation: claims=%#v err=%v", continuationClaim.RuntimeItems, err)
	}
	continuationLease := continuationClaim.RuntimeItems[0]
	// Все четыре назначения независимы, включая повторный вход координатора
	// в исходную сессию после завершения двух дочерних шагов.
	revisions := make(map[string]bool)
	for _, execution := range []map[string]any{coordinatorLease, regularChildLease, gatedChildLease, continuationLease} {
		revision := stringMap(execution, "runtimeRevisionRef")
		if revision == "" || revisions[revision] {
			t.Fatal("delegation reused a runtime revision or omitted its reference")
		}
		revisions[revision] = true
	}
	if stringMap(continuationLease, "sessionRef") != stringMap(coordinatorLease, "sessionRef") {
		t.Fatalf("callback continuation left the parent session: continuation=%q parent=%q", stringMap(continuationLease, "sessionRef"), stringMap(coordinatorLease, "sessionRef"))
	}
	assertNativeCallbackContinuation(t, ctx, repository, coordinatorLease, continuationLease, "Customer response prepared", longChildSummary)
	if targets, _ := continuationLease["delegationTargets"].([]map[string]string); len(targets) != 0 {
		t.Fatalf("completed workflow steps remained delegatable: %#v", targets)
	}
	completed := completeClaimedExecution(t, ctx, service, worker, continuationLease, "delegation-continuation", false)
	if completed.Run == nil || completed.Run.State != "SUCCEEDED" || len(completed.Run.GateRefs) != 1 || completed.Graph == nil || len(completed.Graph.Nodes) < 6 || graphNodeState(completed.Graph.Nodes, "ROOT_PROCESS") != "SUCCEEDED" {
		t.Fatalf("complete delegation root after callback continuation: run=%#v graph=%#v", completed.Run, completed.Graph)
	}
	wantUsage := entity.TokenUsage{
		TotalTokens: 480, InputTokens: 400, CachedInputTokens: 160,
		CacheWriteInputTokens: 40, OutputTokens: 80, ReasoningOutputTokens: 20,
		ModelContextWindow: 200000,
	}
	if completed.Run.Usage != wantUsage {
		t.Fatalf("root run token usage = %#v, want %#v", completed.Run.Usage, wantUsage)
	}
	callbackEdges := 0
	continuationEdges := 0
	for _, edge := range completed.Graph.Edges {
		if edge.Type == "CALLBACK_TO" {
			callbackEdges++
		}
		if edge.Type == "CONTINUES" {
			continuationEdges++
		}
	}
	if callbackEdges != 2 || continuationEdges != 1 {
		t.Fatalf("delegation graph lost callback edges: edges=%#v", completed.Graph.Edges)
	}
	events, _, _, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: completed.Run.Ref, Limit: 100})
	if err != nil {
		t.Fatalf("list delegation events: %v", err)
	}
	for _, event := range events {
		if utf8.RuneCountInString(event.Summary) > 2000 {
			t.Fatalf("event %s exceeded the safe summary database limit", event.Ref)
		}
		if event.Delta.Run == nil || event.RunState != event.Delta.Run.State {
			t.Fatalf("event %s run state %q differs from authoritative delta %#v", event.Ref, event.RunState, event.Delta.Run)
		}
		if event.Delta.Node != nil && event.NodeState != event.Delta.Node.State {
			t.Fatalf("event %s node state %q differs from authoritative delta %q", event.Ref, event.NodeState, event.Delta.Node.State)
		}
		if event.Delta.Node == nil && event.NodeState != "" {
			t.Fatalf("event %s exposes node state %q without node delta", event.Ref, event.NodeState)
		}
	}

	failedLaunch, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "delegation-failed-sibling-launch"}, Payload: command.LaunchRunInput{
			ProjectRef: project.Project.Ref, Title: "Fail one parallel stage", Task: "Verify terminal sibling behavior.",
			Target: entity.RunTarget{Type: "WORKFLOW", Ref: publishedWorkflow.Workflow.Ref}, Input: map[string]any{"campaign": "Failure"},
		}})
	if err != nil || failedLaunch.Run == nil {
		t.Fatalf("launch failed-sibling delegation: run=%#v err=%v", failedLaunch.Run, err)
	}
	failedCoordinator, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "delegation-failed-sibling-coordinator-claim"}, Payload: command.LeaseInput{WorkloadInstance: "runtime-test", Limit: 1}})
	if err != nil || len(failedCoordinator.RuntimeItems) != 1 {
		t.Fatalf("claim failed-sibling coordinator: claims=%#v err=%v", failedCoordinator.RuntimeItems, err)
	}
	failedCoordinatorLease := failedCoordinator.RuntimeItems[0]
	for _, item := range delegations {
		if _, err := service.Execute(ctx, command.Command{Kind: command.DelegateExecution, Principal: worker,
			Mutation: value.Mutation{IdempotencyKey: "failed-sibling-" + item.key}, Payload: command.DelegateInput{
				LeaseRef: stringMap(failedCoordinatorLease, "leaseRef"), Fence: stringMap(failedCoordinatorLease, "fence"),
				Generation: failedCoordinatorLease["generation"].(int64), TargetAgentRef: item.agent.Ref,
				WorkflowStepKey: stepByAgent[item.agent.Ref], Task: "Complete the assigned failure-boundary probe.",
			}}); err != nil {
			t.Fatalf("delegate failed-sibling %s: %v", item.key, err)
		}
	}
	failedChildren, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "delegation-failed-sibling-children-claim"}, Payload: command.LeaseInput{WorkloadInstance: "runtime-test", Limit: 2}})
	if err != nil || len(failedChildren.RuntimeItems) != 2 {
		t.Fatalf("claim failed-sibling children: claims=%#v err=%v", failedChildren.RuntimeItems, err)
	}
	var failedRegularLease, lateGatedLease map[string]any
	for _, child := range failedChildren.RuntimeItems {
		switch stringMap(child, "agentRef") {
		case firstChild.Ref:
			failedRegularLease = child
		case secondChild.Ref:
			lateGatedLease = child
		}
	}
	if failedRegularLease == nil || lateGatedLease == nil {
		t.Fatalf("failed-sibling child bindings differ: %#v", failedChildren.RuntimeItems)
	}
	failedChild, err := service.Execute(ctx, command.Command{Kind: command.CompleteExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "delegation-failed-sibling-child-complete"}, Payload: command.CompleteExecutionInput{
			LeaseRef: stringMap(failedRegularLease, "leaseRef"), Fence: stringMap(failedRegularLease, "fence"),
			Generation: failedRegularLease["generation"].(int64), Success: false, SafeErrorCode: "RUNTIME_UNAVAILABLE",
			ResultSummary: "i18n:RUNTIME_UNAVAILABLE", Usage: turnUsageFixture(),
		}})
	if err != nil || failedChild.Run == nil || failedChild.Run.State != "FAILED" {
		t.Fatalf("fail parallel child: run=%#v err=%v", failedChild.Run, err)
	}
	_, err = service.Execute(ctx, command.Command{Kind: command.CompleteExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "delegation-failed-sibling-coordinator-late"}, Payload: command.CompleteExecutionInput{
			LeaseRef: stringMap(failedCoordinatorLease, "leaseRef"), Fence: stringMap(failedCoordinatorLease, "fence"),
			Generation: failedCoordinatorLease["generation"].(int64), Success: true,
			ResultSummary: "Late coordinator completion must be rejected", Usage: turnUsageFixture(),
		}})
	if !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("late coordinator completion after child failure was not rejected: %v", err)
	}
	lateChild, err := service.GetRun(ctx, owner, stringMap(lateGatedLease, "runRef"))
	if err != nil || lateChild.State != "CANCELLED" {
		t.Fatalf("terminal root did not cancel sibling run: run=%#v err=%v", lateChild, err)
	}
	if failedChild.Graph == nil {
		t.Fatal("terminal graph is missing")
	}
	lateNodeCancelled := false
	for _, node := range failedChild.Graph.Nodes {
		if node.Ref == stringMap(lateGatedLease, "nodeRef") {
			lateNodeCancelled = node.State == "CANCELLED"
		}
	}
	if !lateNodeCancelled {
		t.Fatalf("terminal root did not cancel sibling node: graph=%#v", failedChild.Graph)
	}
	_, err = service.Execute(ctx, command.Command{Kind: command.CompleteExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "delegation-late-gated-child"}, Payload: command.CompleteExecutionInput{
			LeaseRef: stringMap(lateGatedLease, "leaseRef"), Fence: stringMap(lateGatedLease, "fence"),
			Generation: lateGatedLease["generation"].(int64), Success: true,
			ResultSummary: "Late completion must be rejected", Usage: turnUsageFixture(),
		}})
	if !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("late child completion after root failure was not rejected: %v", err)
	}
	failedRoot, err := service.GetRun(ctx, owner, failedLaunch.Run.Ref)
	if err != nil || failedRoot.State != "FAILED" || len(failedRoot.GateRefs) != 0 || graphNodeState(failedChild.Graph.Nodes, "ROOT_PROCESS") != "FAILED" {
		t.Fatalf("late gated completion changed terminal root: root=%#v graph=%#v err=%v", failedRoot, failedChild.Graph, err)
	}
	for _, node := range failedChild.Graph.Nodes {
		if node.Type == "HUMAN_GATE" {
			t.Fatalf("late gated completion opened owner gate after terminal sibling: %#v", node)
		}
	}
	for _, edge := range failedChild.Graph.Edges {
		if edge.Type == "CONTINUES" {
			t.Fatalf("late gated completion scheduled continuation after terminal sibling: %#v", edge)
		}
	}
}

// graphNodeState returns the state of the first node whose type matches nodeType, preserving slice
// order. Nil/empty input or no match returns the empty string; duplicate node types are neither
// aggregated nor validated.
// graphNodeState возвращает state первого узла с type, совпадающим с nodeType, сохраняя порядок
// slice. Nil/empty input или отсутствие совпадения даёт пустую строку; повторные node types не
// агрегируются и не валидируются.
func graphNodeState(nodes []entity.RunNode, nodeType string) string {
	for _, node := range nodes {
		if node.Type == nodeType {
			return node.State
		}
	}
	return ""
}

// resolveExecutionLifecycleTestPrincipals resolves and returns the fixture launch owner followed
// by the runtime execution worker with the exact actor/tenant/workload/operation inputs shared by
// nested delegation, provider refresh/rejection and direct-run scenarios. It preserves the
// existing resolvedTestPrincipal fixture OwnerClaim behavior and returns the principals unchanged.
// Test helper marking adds no service construction, credential access, claim, transaction or role
// merging; callers retain their distinct lifecycle actions.
// resolveExecutionLifecycleTestPrincipals разрешает и возвращает тестового launch owner, затем
// worker исполнения runtime с точными actor/tenant/workload/operation inputs общими для nested
// delegation, provider refresh/rejection и direct-run scenarios. Сохраняет существующее тестовое
// поведение OwnerClaim в resolvedTestPrincipal и возвращает principals без изменения. Пометка test
// helper не добавляет создание сервиса, чтение credentials, claim, транзакцию или объединение
// ролей; разные lifecycle actions остаются у callers.
func resolveExecutionLifecycleTestPrincipals(t *testing.T, ctx context.Context, repository *Repository) (value.Principal, value.Principal) {
	t.Helper()
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.runs.launch",
	}, "control-api-gateway")
	worker := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.claim",
	}, "runtime-controller")
	return owner, worker
}

// testProviderCredentialRefreshAndCapacity sets every fixture provider capacity to one and
// restores it to thirty-two on exit, then races two claims and requires one lease with an
// exhausted-capacity projection that still allows submission. An active lease blocks account
// revocation. Exact-fenced refresh creates one immutable descriptor, retains the superseded
// descriptor for about one day, replays idempotently and rejects a late changed callback.
// Completing the first lease permits another claim with the new revision; after both completions
// the runtime-lease cleanup guard must be false even if a warm consumer remains. Inputs and usage
// are synthetic; no OAuth exchange or external secret rotation occurs.
// testProviderCredentialRefreshAndCapacity задаёт всем тестовым providers capacity один и
// возвращает тридцать два при выходе, затем сталкивает два claim и требует один lease с
// exhausted-capacity projection, которая всё ещё допускает submission. Активный lease запрещает
// отзыв account. Refresh с точным fence создаёт один immutable descriptor, сохраняет superseded
// descriptor примерно на сутки, повторяется идемпотентно и отклоняет поздний изменённый callback.
// Завершение первого lease допускает следующий claim с новой revision; после обоих завершений
// runtime-lease cleanup guard должен быть false даже при оставшемся warm consumer. Inputs и usage
// синтетические; OAuth exchange и ротация внешнего секрета не выполняются.
func testProviderCredentialRefreshAndCapacity(t *testing.T, ctx context.Context, repository *Repository, pool *pgxpool.Pool) {
	t.Helper()
	owner, worker := resolveExecutionLifecycleTestPrincipals(t, ctx, repository)
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct provider refresh service: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE control_plane.provider_accounts SET max_concurrent_executions = 1`); err != nil {
		t.Fatalf("configure serialized provider account: %v", err)
	}
	defer func() {
		if _, restoreErr := pool.Exec(context.WithoutCancel(ctx), `UPDATE control_plane.provider_accounts SET max_concurrent_executions = 32`); restoreErr != nil {
			t.Errorf("restore provider account capacity: %v", restoreErr)
		}
	}()

	project, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "provider-refresh-project"}, Payload: command.ProjectInput{
			Name: "Provider refresh", Purpose: "Verify serialized OAuth credential refresh", Language: "en",
		}})
	if err != nil || project.Project == nil {
		t.Fatalf("create provider refresh project: project=%#v err=%v", project.Project, err)
	}
	agent := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref, "provider-refresh-agent", "Provider refresh specialist")
	for index := 1; index <= 2; index++ {
		launched, launchErr := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: "provider-refresh-launch-" + leftPad(index, 2)},
			Payload: command.LaunchRunInput{ProjectRef: project.Project.Ref, Title: "Provider refresh run",
				Task: "Verify provider refresh serialization.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}},
		})
		if launchErr != nil || launched.Run == nil {
			t.Fatalf("launch provider refresh run %d: run=%#v err=%v", index, launched.Run, launchErr)
		}
	}
	// claimResult couples one concurrent ClaimExecution result with its error in the two-slot channel.
	// The receiver checks the error before counting RuntimeItems and selecting the sole claimed lease;
	// the value supplies neither authority nor synchronization beyond that channel.
	// claimResult связывает результат одного параллельного ClaimExecution с его ошибкой в канале на
	// два элемента. Получатель проверяет ошибку до подсчёта RuntimeItems и выбора единственного
	// claimed lease; значение не даёт полномочий и не синхронизирует работу за пределами канала.
	type claimResult struct {
		result command.Result
		err    error
	}
	start := make(chan struct{})
	results := make(chan claimResult, 2)
	for _, key := range []string{"provider-refresh-claim-a", "provider-refresh-claim-b"} {
		key := key
		go func() {
			<-start
			result, claimErr := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
				Mutation: value.Mutation{IdempotencyKey: key}, Payload: command.LeaseInput{WorkloadInstance: key, Limit: 1}})
			results <- claimResult{result: result, err: claimErr}
		}()
	}
	close(start)
	var firstLease map[string]any
	claimedCount := 0
	for range 2 {
		claim := <-results
		if claim.err != nil {
			t.Fatalf("concurrent provider claim failed: %v", claim.err)
		}
		claimedCount += len(claim.result.RuntimeItems)
		if len(claim.result.RuntimeItems) == 1 {
			firstLease = claim.result.RuntimeItems[0]
		}
	}
	if claimedCount != 1 || firstLease == nil {
		t.Fatalf("serialized provider account produced %d concurrent claims", claimedCount)
	}
	usageAccount, usageErr := service.GetProviderAccountWithUsage(ctx, owner, stringMap(firstLease, "providerAccountRef"), &entity.ProviderAccountUsageContext{Purpose: "LAUNCH", AgentRef: agent.Ref})
	if usageErr != nil || usageAccount.Usage == nil || usageAccount.Usage.ActiveExecutions != 1 || usageAccount.Usage.MaximumConcurrentExecutions != 1 || usageAccount.Usage.Capacity.Reason != "CAPACITY_EXHAUSTED" || !usageAccount.Usage.AllowedToSubmit {
		t.Fatalf("actual claimed lease capacity projection: %v", usageErr)
	}
	revokeOwner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.command.provider-accounts.revoke",
	}, "control-api-gateway")
	var claimedAccountVersion int64
	if err := pool.QueryRow(ctx, `
		SELECT version FROM control_plane.provider_accounts WHERE ref = $1
	`, stringMap(firstLease, "providerAccountRef")).Scan(&claimedAccountVersion); err != nil {
		t.Fatalf("read claimed provider account version: %v", err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.RevokeProviderAccount, Principal: revokeOwner,
		Mutation: value.Mutation{IdempotencyKey: "provider-refresh-active-lease-revoke", ExpectedVersion: &claimedAccountVersion},
		Payload:  command.ProviderAccountInput{AccountRef: stringMap(firstLease, "providerAccountRef")},
	}); !errors.Is(err, domainerrs.ErrConflict) {
		t.Fatalf("active runtime lease did not block provider revoke: %v", err)
	}

	refresh := command.ProviderCredentialRefreshInput{
		LeaseRef: stringMap(firstLease, "leaseRef"), Fence: stringMap(firstLease, "fence"), Generation: firstLease["generation"].(int64),
		PreviousCredentialRevisionRef: stringMap(firstLease, "providerCredentialRevisionRef"),
		PreviousContentSHA256:         stringMap(firstLease, "providerCredentialSHA256"),
		SecretName:                    "runtime-provider-refresh-component-a", SecretUID: "50000000-0000-4000-8000-000000000001",
		SecretResourceVersion: "refresh-1", ContentSHA256: strings.Repeat("a", 64),
	}
	if refresh.PreviousContentSHA256 == refresh.ContentSHA256 {
		refresh.ContentSHA256 = strings.Repeat("b", 64)
	}
	committed, err := service.Execute(ctx, command.Command{Kind: command.CommitProviderCredentialRefresh, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "provider-refresh-commit"}, Payload: refresh})
	if err != nil || stringMap(committed.Runtime, "providerCredentialRevisionRef") == "" ||
		stringMap(committed.Runtime, "providerCredentialSHA256") != refresh.ContentSHA256 {
		t.Fatalf("commit provider credential refresh: binding=%#v err=%v", committed.Runtime, err)
	}
	committedRef := stringMap(committed.Runtime, "providerCredentialRevisionRef")
	var retainedState, retainedSecretName, retainedSecretUID, retainedSecretVersion, retainedDigest string
	var retainedAt time.Time
	if err := pool.QueryRow(ctx, `
		SELECT task.state, task.eligible_at, task.secret_name, task.secret_uid::text,
		       task.secret_resource_version, task.content_sha256
		FROM control_plane.provider_credential_cleanup_tasks task
		JOIN control_plane.provider_credential_revisions revision
		  ON revision.id = task.provider_credential_revision_id
		WHERE revision.ref = $1
	`, refresh.PreviousCredentialRevisionRef).Scan(&retainedState, &retainedAt, &retainedSecretName,
		&retainedSecretUID, &retainedSecretVersion, &retainedDigest); err != nil {
		t.Fatalf("read superseded provider credential cleanup retention: %v", err)
	}
	if retainedState != "PENDING" || retainedAt.Before(time.Now().UTC().Add(23*time.Hour)) ||
		retainedAt.After(time.Now().UTC().Add(25*time.Hour)) ||
		retainedSecretName != stringMap(firstLease, "providerSecretName") ||
		retainedSecretUID != stringMap(firstLease, "providerSecretUID") ||
		retainedSecretVersion != stringMap(firstLease, "providerSecretResourceVersion") ||
		retainedDigest != refresh.PreviousContentSHA256 {
		t.Fatalf("superseded provider cleanup snapshot/retention mismatch: state=%s eligible=%s descriptor=%s/%s/%s/%s",
			retainedState, retainedAt, retainedSecretName, retainedSecretUID, retainedSecretVersion, retainedDigest)
	}
	repeated, err := service.Execute(ctx, command.Command{Kind: command.CommitProviderCredentialRefresh, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "provider-refresh-repeat"}, Payload: refresh})
	if err != nil || stringMap(repeated.Runtime, "providerCredentialRevisionRef") != committedRef {
		t.Fatalf("repeat provider credential refresh: binding=%#v err=%v", repeated.Runtime, err)
	}
	var exactRevisionCount int
	if err := pool.QueryRow(ctx, `
		SELECT count(*) FROM control_plane.provider_credential_revisions
		WHERE ref = $1 AND secret_uid = $2::uuid AND secret_resource_version = $3 AND content_sha256 = $4
	`, committedRef, refresh.SecretUID, refresh.SecretResourceVersion, refresh.ContentSHA256).Scan(&exactRevisionCount); err != nil || exactRevisionCount != 1 {
		t.Fatalf("provider credential refresh was not immutable and idempotent: count=%d err=%v", exactRevisionCount, err)
	}
	late := refresh
	late.SecretUID = "50000000-0000-4000-8000-000000000002"
	late.SecretResourceVersion = "refresh-2"
	late.ContentSHA256 = strings.Repeat("c", 64)
	if _, err := service.Execute(ctx, command.Command{Kind: command.CommitProviderCredentialRefresh, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "provider-refresh-late"}, Payload: late}); !errors.Is(err, domainerrs.ErrConflict) {
		t.Fatalf("late provider credential callback was not rejected: %v", err)
	}

	completeClaimedExecution(t, ctx, service, worker, firstLease, "provider-refresh-first", false)
	seedObservedCatalogFixture(t, ctx, repository)
	second, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "provider-refresh-claim-after-release"},
		Payload:  command.LeaseInput{WorkloadInstance: "provider-refresh-after-release", Limit: 1}})
	if err != nil || len(second.RuntimeItems) != 1 ||
		stringMap(second.RuntimeItems[0], "providerCredentialRevisionRef") != committedRef {
		t.Fatalf("claim after provider capacity release: claims=%#v err=%v", second.RuntimeItems, err)
	}
	completeClaimedExecution(t, ctx, service, worker, second.RuntimeItems[0], "provider-refresh-second", false)
	var providerAccountID, providerOrganizationID string
	if err := pool.QueryRow(ctx, `
		SELECT id::text, organization_id::text
		FROM control_plane.provider_accounts
		WHERE ref = $1
	`, stringMap(firstLease, "providerAccountRef")).Scan(&providerAccountID, &providerOrganizationID); err != nil {
		t.Fatalf("read provider cleanup guard scope: %v", err)
	}
	var activeRuntimeLease, activeWarmConsumer bool
	if err := pool.QueryRow(ctx, queryProviderAccountsCleanupGuard, pgx.StrictNamedArgs{
		"organization_id": providerOrganizationID, "account_id": providerAccountID,
	}).Scan(&activeRuntimeLease, &activeWarmConsumer); err != nil {
		t.Fatalf("read provider cleanup guard after terminal lease: %v", err)
	}
	// Системный помощник вправе одновременно держать warm consumer на том же
	// аккаунте; его отдельный guard проверяется в provider cleanup lifecycle.
	// Здесь доказываем только, что завершённые leases не остаются активными.
	if activeRuntimeLease {
		t.Fatalf("historical runtime revision retained an active lease: warm=%v", activeWarmConsumer)
	}
}

// testProviderCredentialCleanupLifecycle checks warm-consumer revoke protection, restores the warm
// fixture and stages a locked active lease before concurrent revoke, which must fail closed.
// Synthetic authorization retains the superseded descriptor for about a day; account deletion
// accelerates three cleanup tasks. Claimed descriptor/generation pins survive expiry/reclaim,
// stale completion is Conflict and terminal receipt replay is exact. Failure retries advance
// attempt/generation while retaining the descriptor, eventually producing stable DEAD_LETTER
// without another retry; authorization cleanup and terminal account readback are delegated. SQL
// only arranges metadata/lease timing, and synthetic receipts do not prove external secret
// deletion.
// testProviderCredentialCleanupLifecycle проверяет защиту revoke при warm consumer,
// восстанавливает warm fixture и подготавливает заблокированный активный lease перед параллельным
// revoke, который должен закрыто отклоняться. Синтетическая авторизация сохраняет superseded
// descriptor примерно сутки; удаление account ускоряет три cleanup tasks. Закреплённые
// descriptor/generation сохраняются при expiry/reclaim, устаревший completion даёт Conflict,
// terminal receipt повторяется точно. Retry после failure повышает attempt/generation при
// сохранённом descriptor, затем даёт устойчивый DEAD_LETTER без следующего retry; authorization
// cleanup и terminal account readback делегируются. SQL подготавливает только метаданные/lease
// timing, синтетические receipts не доказывают удаление внешнего секрета.
func testProviderCredentialCleanupLifecycle(t *testing.T, ctx context.Context, repository *Repository, pool *pgxpool.Pool) {
	t.Helper()
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct provider cleanup service: %v", err)
	}
	revokeOwner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.command.provider-accounts.revoke",
	}, "control-api-gateway")

	var defaultAccountID, defaultOrganizationID, defaultAccountRef string
	var defaultAccountVersion int64
	if err := pool.QueryRow(ctx, `
		SELECT id::text, organization_id::text, ref, version
		FROM control_plane.provider_accounts
		WHERE stable_key = 'default-opencode-synthetic'
	`).Scan(&defaultAccountID, &defaultOrganizationID, &defaultAccountRef, &defaultAccountVersion); err != nil {
		t.Fatalf("read default provider account for cleanup guards: %v", err)
	}
	var originalWarmInstance *string
	var originalHeartbeat *time.Time
	var originalRuntimeState string
	if err := pool.QueryRow(ctx, `
		SELECT warm_instance_ref, last_heartbeat_at, runtime_state
		FROM control_plane.assistant_runtime
		WHERE organization_id = $1::uuid
	`, defaultOrganizationID).Scan(&originalWarmInstance, &originalHeartbeat, &originalRuntimeState); err != nil {
		t.Fatalf("read warm provider consumer: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE control_plane.assistant_runtime
		SET warm_instance_ref = 'provider-cleanup-warm-consumer', runtime_state = 'READY',
		    last_heartbeat_at = clock_timestamp(), updated_at = clock_timestamp()
		WHERE organization_id = $1::uuid
	`, defaultOrganizationID); err != nil {
		t.Fatalf("activate warm provider consumer fixture: %v", err)
	}
	var warmAccountRef string
	var warmAccountVersion int64
	if err := pool.QueryRow(ctx, queryCatalogFixtureWarmAccount, defaultOrganizationID).Scan(&warmAccountRef, &warmAccountVersion); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.RevokeProviderAccount, Principal: revokeOwner,
		Mutation: value.Mutation{IdempotencyKey: "provider-cleanup-warm-block", ExpectedVersion: &warmAccountVersion},
		Payload:  command.ProviderAccountInput{AccountRef: warmAccountRef},
	}); !errors.Is(err, domainerrs.ErrConflict) {
		t.Fatalf("active warm consumer did not block provider revoke: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE control_plane.assistant_runtime
		SET warm_instance_ref = $2, last_heartbeat_at = $3, runtime_state = $4,
		    updated_at = clock_timestamp()
		WHERE organization_id = $1::uuid
	`, defaultOrganizationID, originalWarmInstance, originalHeartbeat, originalRuntimeState); err != nil {
		t.Fatalf("restore warm provider consumer fixture: %v", err)
	}

	ensureProviderCleanupTerminalLease(t, ctx, repository, service, revokeOwner, defaultAccountID)
	var reusableLeaseID string
	if err := pool.QueryRow(ctx, `
		SELECT lease.id::text
		FROM control_plane.runtime_leases lease
		JOIN control_plane.runtime_revisions revision ON revision.id = lease.runtime_revision_id
		WHERE revision.provider_account_id = $1::uuid AND lease.state = 'COMPLETED'
		ORDER BY lease.updated_at DESC
		LIMIT 1
	`, defaultAccountID).Scan(&reusableLeaseID); err != nil {
		t.Fatalf("read terminal provider lease for race fixture: %v", err)
	}
	claimTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin provider claim/revoke race: %v", err)
	}
	var maximumConcurrent int64
	if err := claimTx.QueryRow(ctx, queryRuntimeClaimexecutionLockProviderAccount,
		defaultAccountID, defaultOrganizationID).Scan(&maximumConcurrent); err != nil {
		_ = claimTx.Rollback(ctx)
		t.Fatalf("lock provider account as runtime claim winner: %v", err)
	}
	if _, err := claimTx.Exec(ctx, `
		UPDATE control_plane.runtime_leases
		SET state = 'CLAIMED', expires_at = clock_timestamp() + interval '1 minute',
		    updated_at = clock_timestamp()
		WHERE id = $1::uuid
	`, reusableLeaseID); err != nil {
		_ = claimTx.Rollback(ctx)
		t.Fatalf("materialize provider race lease: %v", err)
	}
	raced := make(chan error, 1)
	go func(version int64) {
		_, revokeErr := service.Execute(ctx, command.Command{Kind: command.RevokeProviderAccount, Principal: revokeOwner,
			Mutation: value.Mutation{IdempotencyKey: "provider-cleanup-claim-race", ExpectedVersion: &version},
			Payload:  command.ProviderAccountInput{AccountRef: defaultAccountRef},
		})
		raced <- revokeErr
	}(defaultAccountVersion)
	time.Sleep(25 * time.Millisecond)
	if err := claimTx.Commit(ctx); err != nil {
		t.Fatalf("commit provider claim/revoke race winner: %v", err)
	}
	if err := <-raced; !errors.Is(err, domainerrs.ErrConflict) {
		t.Fatalf("claim/revoke race did not fail closed: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE control_plane.runtime_leases
		SET state = 'COMPLETED', updated_at = clock_timestamp()
		WHERE id = $1::uuid
	`, reusableLeaseID); err != nil {
		t.Fatalf("restore provider race lease: %v", err)
	}

	const accountRef = "pacc_cleanup_component"
	var accountID, organizationID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO control_plane.provider_accounts (
		    ref, organization_id, definition_key, stable_key, name,
		    state, enabled, created_by
		)
		SELECT $1, source.organization_id, source.definition_key,
		       'component-cleanup', 'Component cleanup account',
		       'REAUTHORIZATION_REQUIRED', false, source.created_by
		FROM control_plane.provider_accounts source
		WHERE source.stable_key = 'default-opencode-synthetic'
		RETURNING id::text, organization_id::text
	`, accountRef).Scan(&accountID, &organizationID); err != nil {
		t.Fatalf("create provider cleanup account: %v", err)
	}
	const firstCredentialRef = "pcr_cleanup_component_1"
	firstDescriptor := entity.ProviderCredentialDescriptor{
		SecretName: "runtime-provider-cleanup-component-1",
		SecretUID:  "61000000-0000-4000-8000-000000000001", SecretResourceVersion: "cleanup-1",
		ContentSHA256: strings.Repeat("6", 64),
	}
	var firstCredentialID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO control_plane.provider_credential_revisions (
		    ref, organization_id, provider_account_id, revision_number,
		    secret_name, secret_uid, secret_resource_version, content_sha256, observed_at
		) VALUES ($1, $2::uuid, $3::uuid, 1, $4, $5::uuid, $6, $7, clock_timestamp())
		RETURNING id::text
	`, firstCredentialRef, organizationID, accountID, firstDescriptor.SecretName, firstDescriptor.SecretUID,
		firstDescriptor.SecretResourceVersion, firstDescriptor.ContentSHA256).Scan(&firstCredentialID); err != nil {
		t.Fatalf("create first provider cleanup credential: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE control_plane.provider_accounts
		SET current_credential_revision_id = $2::uuid, version = version + 1,
		    updated_at = clock_timestamp()
		WHERE id = $1::uuid
	`, accountID, firstCredentialID); err != nil {
		t.Fatalf("activate first provider cleanup credential: %v", err)
	}
	var accountVersion int64
	if err := pool.QueryRow(ctx, `SELECT version FROM control_plane.provider_accounts WHERE id = $1::uuid`, accountID).Scan(&accountVersion); err != nil {
		t.Fatalf("read provider cleanup account version: %v", err)
	}
	authorizeOwner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.command.provider-accounts.api-key-authorize",
	}, "control-api-gateway")
	secondDescriptor := entity.ProviderCredentialDescriptor{
		SecretName: "runtime-provider-cleanup-component-2",
		SecretUID:  "61000000-0000-4000-8000-000000000002", SecretResourceVersion: "cleanup-2",
		ContentSHA256: strings.Repeat("7", 64),
	}
	authorized, err := service.Execute(ctx, command.Command{Kind: command.AuthorizeProviderAPIKey, Principal: authorizeOwner,
		Mutation: value.Mutation{IdempotencyKey: "provider-cleanup-activate", ExpectedVersion: &accountVersion},
		Payload: command.ProviderAccountInput{AccountRef: accountRef, AuthorizationRef: "pauth_cleanup_component",
			AuthorizationMethod: "API_KEY", AuthorizationState: "AUTHORIZED",
			ExternalAccountMasked: "Cleanup account", Credential: &secondDescriptor},
	})
	if err != nil || authorized.ProviderAccount == nil {
		t.Fatalf("activate provider cleanup revision: account=%#v err=%v", authorized.ProviderAccount, err)
	}
	var retainedAt time.Time
	var retainedDescriptor entity.ProviderCredentialDescriptor
	if err := pool.QueryRow(ctx, `
		SELECT task.eligible_at, task.secret_name, task.secret_uid::text,
		       task.secret_resource_version, task.content_sha256
		FROM control_plane.provider_credential_cleanup_tasks task
		WHERE task.provider_credential_revision_id = $1::uuid
	`, firstCredentialID).Scan(&retainedAt, &retainedDescriptor.SecretName, &retainedDescriptor.SecretUID,
		&retainedDescriptor.SecretResourceVersion, &retainedDescriptor.ContentSHA256); err != nil {
		t.Fatalf("read successful activation cleanup retention: %v", err)
	}
	if retainedDescriptor != firstDescriptor || retainedAt.Before(time.Now().UTC().Add(23*time.Hour)) ||
		retainedAt.After(time.Now().UTC().Add(25*time.Hour)) {
		t.Fatalf("successful activation cleanup mismatch: eligible=%s descriptor=%#v", retainedAt, retainedDescriptor)
	}

	accountVersion = authorized.ProviderAccount.Version
	deleteOwner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.command.provider-accounts.delete",
	}, "control-api-gateway")
	revoked, err := service.Execute(ctx, command.Command{Kind: command.DeleteProviderAccount, Principal: deleteOwner,
		Mutation: value.Mutation{IdempotencyKey: "provider-cleanup-delete-api-key", ExpectedVersion: &accountVersion},
		Payload:  command.ProviderAccountInput{AccountRef: accountRef},
	})
	if err != nil || revoked.ProviderAccount == nil || revoked.ProviderAccount.State != "DELETING" || revoked.ProviderAccount.Deletion == nil ||
		revoked.ProviderAccount.Deletion.PendingCleanup != 3 || len(revoked.ProviderAccount.Deletion.Blockers) != 6 {
		t.Fatalf("delete API-key provider cleanup account: account=%#v err=%v", revoked.ProviderAccount, err)
	}
	var scheduledCount, acceleratedCount int
	if err := pool.QueryRow(ctx, `
		SELECT count(*)::int,
		       count(*) FILTER (WHERE eligible_at <= clock_timestamp())::int
		FROM control_plane.provider_credential_cleanup_tasks
		WHERE provider_account_id = $1::uuid
	`, accountID).Scan(&scheduledCount, &acceleratedCount); err != nil {
		t.Fatalf("read deleted provider cleanup tasks: %v", err)
	}
	if scheduledCount != 3 || acceleratedCount != 3 {
		t.Fatalf("delete cleanup schedule = %d/%d, want 3/3", scheduledCount, acceleratedCount)
	}

	claimed, err := repository.ClaimProviderCredentialCleanupTasks(ctx, "provider-cleanup-component", 2)
	if err != nil || len(claimed) != 2 {
		t.Fatalf("claim provider cleanup tasks: tasks=%#v err=%v", claimed, err)
	}
	claimedByName := make(map[string]platformrepo.ProviderCredentialCleanupTask, len(claimed))
	for _, task := range claimed {
		claimedByName[task.Credential.SecretName] = task
	}
	firstTask := claimedByName[firstDescriptor.SecretName]
	secondTask := claimedByName[secondDescriptor.SecretName]
	if firstTask.Ref == "" || secondTask.Ref == "" || firstTask.Credential != firstDescriptor ||
		secondTask.Credential != secondDescriptor || firstTask.Generation != 1 || secondTask.Generation != 1 {
		t.Fatalf("claimed cleanup lost exact descriptors or generations: %#v", claimed)
	}
	completeProviderAuthorizationCleanupFixture(t, ctx, repository, accountRef)
	if _, err := pool.Exec(ctx, `
		UPDATE control_plane.provider_credential_cleanup_tasks
		SET lease_expires_at = clock_timestamp() - interval '1 second'
		WHERE ref = $1
	`, secondTask.Ref); err != nil {
		t.Fatalf("expire provider cleanup claim: %v", err)
	}
	reclaimed, err := repository.ClaimProviderCredentialCleanupTasks(ctx, "provider-cleanup-component", 1)
	if err != nil || len(reclaimed) != 1 || reclaimed[0].Ref != secondTask.Ref ||
		reclaimed[0].Generation != 2 || reclaimed[0].Attempt != 2 || reclaimed[0].Credential != secondDescriptor {
		t.Fatalf("reclaim expired provider cleanup task: task=%#v err=%v", reclaimed, err)
	}
	if _, err := repository.CompleteProviderCredentialCleanupTask(ctx, secondTask.Ref,
		"provider-cleanup-component", secondTask.Generation, entity.ProviderAuthorizationCleanupResult{TerminalReceipt: "cleanup-stale-receipt"}); !errors.Is(err, domainerrs.ErrConflict) {
		t.Fatalf("stale provider cleanup completion was not fenced: %v", err)
	}
	const cleanupReceipt = "provider-cleanup-component-receipt"
	completed, err := repository.CompleteProviderCredentialCleanupTask(ctx, secondTask.Ref,
		"provider-cleanup-component", reclaimed[0].Generation, entity.ProviderAuthorizationCleanupResult{TerminalReceipt: cleanupReceipt})
	if err != nil || completed.State != "COMPLETED" || completed.TerminalReceipt != cleanupReceipt {
		t.Fatalf("complete provider cleanup task: result=%#v err=%v", completed, err)
	}
	repeatedComplete, err := repository.CompleteProviderCredentialCleanupTask(ctx, secondTask.Ref,
		"provider-cleanup-component", reclaimed[0].Generation, entity.ProviderAuthorizationCleanupResult{TerminalReceipt: cleanupReceipt})
	if err != nil || repeatedComplete != completed {
		t.Fatalf("repeat provider cleanup completion: result=%#v err=%v", repeatedComplete, err)
	}

	failed, err := repository.FailProviderCredentialCleanupTask(ctx, firstTask.Ref,
		"provider-cleanup-component", firstTask.Generation, "PROVIDER_CREDENTIAL_CLEANUP_UNAVAILABLE")
	if err != nil || failed.State != "PENDING" || !failed.RetryScheduled {
		t.Fatalf("fail provider cleanup task: result=%#v err=%v", failed, err)
	}
	repeatedFail, err := repository.FailProviderCredentialCleanupTask(ctx, firstTask.Ref,
		"provider-cleanup-component", firstTask.Generation, "PROVIDER_CREDENTIAL_CLEANUP_UNAVAILABLE")
	if err != nil || repeatedFail != failed {
		t.Fatalf("repeat provider cleanup failure: result=%#v err=%v", repeatedFail, err)
	}
	lastGeneration := firstTask.Generation
	for attempt := int32(2); attempt <= providerCredentialCleanupMaxAttempts; attempt++ {
		if _, err := pool.Exec(ctx, `
			UPDATE control_plane.provider_credential_cleanup_tasks
			SET eligible_at = clock_timestamp() - interval '1 second'
			WHERE ref = $1
		`, firstTask.Ref); err != nil {
			t.Fatalf("make provider cleanup retry %d eligible: %v", attempt, err)
		}
		retry, claimErr := repository.ClaimProviderCredentialCleanupTasks(ctx, "provider-cleanup-component", 1)
		if claimErr != nil || len(retry) != 1 || retry[0].Ref != firstTask.Ref || retry[0].Attempt != attempt ||
			retry[0].Generation <= lastGeneration || retry[0].Credential != firstDescriptor {
			t.Fatalf("claim provider cleanup retry %d: task=%#v err=%v", attempt, retry, claimErr)
		}
		lastGeneration = retry[0].Generation
		failed, err = repository.FailProviderCredentialCleanupTask(ctx, firstTask.Ref,
			"provider-cleanup-component", retry[0].Generation, "PROVIDER_CREDENTIAL_CLEANUP_UNAVAILABLE")
		if err != nil {
			t.Fatalf("fail provider cleanup retry %d: %v", attempt, err)
		}
	}
	if failed.State != "DEAD_LETTER" || failed.RetryScheduled || failed.TerminalReceipt == "" {
		t.Fatalf("provider cleanup did not enter dead letter: %#v", failed)
	}
	repeatedDeadLetter, err := repository.FailProviderCredentialCleanupTask(ctx, firstTask.Ref,
		"provider-cleanup-component", lastGeneration, "PROVIDER_CREDENTIAL_CLEANUP_UNAVAILABLE")
	if err != nil || repeatedDeadLetter != failed {
		t.Fatalf("repeat provider cleanup dead letter: result=%#v err=%v", repeatedDeadLetter, err)
	}
	testProviderDeletionTerminalReadback(t, ctx, repository, service, deleteOwner)
}

// testProviderAuthRejectionLifecycle pins an initial runtime credential, rotates only fixture
// descriptor metadata and proves that a stale authentication rejection cannot disable the new
// revision. Rejection of the current revision must require reauthorization while a fresh agent
// selection uses another eligible account. Device reauthorization keeps the old descriptor pending
// until the exact attempt installs a new one, advances versions and restores AUTHORIZED. The test
// delays pending cleanup and temporarily disables/restores the fallback to verify exact restored
// selection; it does not call a device provider, read secret payloads or infer authority from the
// rotation inputs.
// testProviderAuthRejectionLifecycle закрепляет исходный runtime credential, ротирует только
// метаданные тестового descriptor и проверяет, что устаревший отказ аутентификации не выключает
// новую revision. Отказ текущей revision должен потребовать reauthorization, а свежий выбор
// account агента использует другой допустимый account. Device reauthorization сохраняет старый
// descriptor в ожидании, пока точный attempt не установит новый, повысит versions и вернёт
// AUTHORIZED. Тест откладывает pending cleanup и временно выключает/восстанавливает fallback для
// проверки точного restored selection; не обращается к device provider, не читает secret payloads
// и не выводит полномочия из rotation inputs.
func testProviderAuthRejectionLifecycle(t *testing.T, ctx context.Context, repository *Repository, pool *pgxpool.Pool) {
	t.Helper()
	owner, worker := resolveExecutionLifecycleTestPrincipals(t, ctx, repository)
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct provider rejection service: %v", err)
	}
	project, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "provider-rejection-project"}, Payload: command.ProjectInput{
			Name: "Provider rejection", Purpose: "Verify exact provider credential failure isolation", Language: "en",
		}})
	if err != nil || project.Project == nil {
		t.Fatalf("create provider rejection project: project=%#v err=%v", project.Project, err)
	}
	agent := createLifecycleAgent(t, ctx, service, owner, project.Project.Ref, "provider-rejection-agent", "Provider rejection specialist")

	launchAndClaim := func(key string) map[string]any {
		t.Helper()
		launched, launchErr := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: key + "-launch"}, Payload: command.LaunchRunInput{
				ProjectRef: project.Project.Ref, Title: "Provider rejection " + key,
				Task: "Verify provider credential isolation.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref},
			}})
		if launchErr != nil || launched.Run == nil {
			t.Fatalf("launch %s provider rejection run: run=%#v err=%v", key, launched.Run, launchErr)
		}
		claimed, claimErr := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
			Mutation: value.Mutation{IdempotencyKey: key + "-claim"}, Payload: command.LeaseInput{WorkloadInstance: "runtime-provider-rejection", Limit: 1}})
		if claimErr != nil || len(claimed.RuntimeItems) != 1 || stringMap(claimed.RuntimeItems[0], "runRef") != launched.Run.Ref {
			t.Fatalf("claim %s provider rejection run: claims=%#v err=%v", key, claimed.RuntimeItems, claimErr)
		}
		return claimed.RuntimeItems[0]
	}
	completeRejected := func(key string, lease map[string]any) {
		t.Helper()
		completed, completeErr := service.Execute(ctx, command.Command{Kind: command.CompleteExecution, Principal: worker,
			Mutation: value.Mutation{IdempotencyKey: key + "-complete"}, Payload: command.CompleteExecutionInput{
				LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: lease["generation"].(int64),
				Success: false, SafeErrorCode: "PROVIDER_AUTH_REJECTED", ResultSummary: "Provider authentication was rejected.",
				Usage: turnUsageFixture(),
			}})
		if completeErr != nil || completed.Run == nil || completed.Run.State != "FAILED" {
			t.Fatalf("complete %s rejected provider run: run=%#v err=%v", key, completed.Run, completeErr)
		}
	}
	providerForRevision := func(runtimeRevisionRef string) (string, string) {
		t.Helper()
		var accountID, credentialID string
		if readErr := pool.QueryRow(ctx, bootstrapComponentRuntimeProviderReadbackQuery, runtimeRevisionRef).Scan(&accountID, &credentialID); readErr != nil {
			t.Fatalf("read runtime provider revision: %v", readErr)
		}
		return accountID, credentialID
	}
	accountState := func(accountID string) (string, string, int64) {
		t.Helper()
		var state string
		var credentialID *string
		var version int64
		if readErr := pool.QueryRow(ctx, bootstrapComponentProviderAccountReadbackQuery, accountID).Scan(&state, &credentialID, &version); readErr != nil {
			t.Fatalf("read provider account state: %v", readErr)
		}
		if credentialID == nil {
			return state, "", version
		}
		return state, *credentialID, version
	}
	rotate := func(accountID, secretUID, resourceVersion, digest string) string {
		t.Helper()
		var credentialID string
		if rotateErr := pool.QueryRow(ctx, bootstrapComponentRotateProviderCredentialQuery,
			accountID, secretUID, resourceVersion, digest).Scan(&credentialID); rotateErr != nil {
			t.Fatalf("rotate provider credential: %v", rotateErr)
		}
		return credentialID
	}

	staleLease := launchAndClaim("stale")
	accountID, staleCredentialID := providerForRevision(stringMap(staleLease, "runtimeRevisionRef"))
	_, currentCredentialID, versionBeforeRotation := accountState(accountID)
	if currentCredentialID != staleCredentialID {
		t.Fatalf("runtime revision did not pin the current credential: runtime=%s current=%s", staleCredentialID, currentCredentialID)
	}
	rotatedCredentialID := rotate(accountID, "40000000-0000-4000-8000-000000000001", "reauth-1", strings.Repeat("d", 64))
	completeRejected("stale", staleLease)
	state, currentCredentialID, versionAfterStale := accountState(accountID)
	if state != "AUTHORIZED" || currentCredentialID != rotatedCredentialID || versionAfterStale != versionBeforeRotation+1 {
		t.Fatalf("stale rejection disabled a rotated credential: state=%s credential=%s version=%d", state, currentCredentialID, versionAfterStale)
	}

	seedObservedCatalogFixture(t, ctx, repository)
	currentLease := launchAndClaim("current")
	currentAccountID, runtimeCredentialID := providerForRevision(stringMap(currentLease, "runtimeRevisionRef"))
	if currentAccountID != accountID || runtimeCredentialID != rotatedCredentialID {
		t.Fatalf("new runtime did not pin the rotated credential: account=%s credential=%s", currentAccountID, runtimeCredentialID)
	}
	completeRejected("current", currentLease)
	state, currentCredentialID, rejectedVersion := accountState(accountID)
	if state != "REAUTHORIZATION_REQUIRED" || currentCredentialID != rotatedCredentialID || rejectedVersion != versionAfterStale+1 {
		t.Fatalf("current rejection did not require reauthorization: state=%s credential=%s version=%d", state, currentCredentialID, rejectedVersion)
	}
	var rejectedAccountRef string
	if err := pool.QueryRow(ctx, `SELECT ref FROM control_plane.provider_accounts WHERE id = $1::uuid`, accountID).Scan(&rejectedAccountRef); err != nil {
		t.Fatalf("read rejected provider account ref: %v", err)
	}
	resolvedOwner, err := repository.ResolvePrincipal(ctx, owner)
	if err != nil {
		t.Fatalf("resolve provider rejection owner: %v", err)
	}
	ownerScope, err := repository.resolveScope(ctx, resolvedOwner)
	if err != nil {
		t.Fatalf("resolve provider rejection owner scope: %v", err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin rejected provider selection: %v", err)
	}
	fallbackAccountID, selectErr := repository.selectProviderAccountForAgent(ctx, tx, ownerScope.organizationID, agent.Ref)
	if rollbackErr := tx.Rollback(ctx); rollbackErr != nil {
		t.Fatalf("rollback rejected provider selection: %v", rollbackErr)
	}
	if selectErr != nil || fallbackAccountID == "" || fallbackAccountID == accountID {
		t.Fatalf("rejected provider did not fail over to another authorized account: account=%s err=%v", fallbackAccountID, selectErr)
	}

	deviceReauthorizeOwner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.command.provider-accounts.device-reauthorize",
	}, "control-api-gateway")
	deviceAuthorizationRef := "pauth_provider_rejection_reauthorize"
	materializerAttemptRef := "provider-rejection-reauthorize-attempt"
	expiresAt := time.Now().UTC().Add(5 * time.Minute)
	pending, err := service.Execute(ctx, command.Command{Kind: command.StartProviderDeviceAuth, Principal: deviceReauthorizeOwner,
		Mutation: value.Mutation{IdempotencyKey: "provider-rejection-device-reauthorize", ExpectedVersion: &rejectedVersion},
		Payload: command.ProviderAccountInput{AccountRef: rejectedAccountRef, AuthorizationRef: deviceAuthorizationRef,
			AuthorizationMethod: "DEVICE_CODE", AuthorizationState: "PENDING", MaterializerAttemptRef: materializerAttemptRef,
			VerificationURI: "https://provider.invalid/device", UserCode: "TEST-CODE", AuthorizationExpiresAt: &expiresAt},
	})
	state, currentCredentialID, pendingVersion := accountState(accountID)
	if err != nil || pending.ProviderAccount == nil || state != "PENDING_AUTHORIZATION" || currentCredentialID != rotatedCredentialID || pendingVersion != rejectedVersion+1 {
		t.Fatalf("device reauthorize retained credential: account=%#v state=%s credential=%s version=%d err=%v",
			pending.ProviderAccount, state, currentCredentialID, pendingVersion, err)
	}
	// До атомарной замены новый attempt не удаляет прежнюю credential.
	deviceVerifyOwner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.command.provider-accounts.authorization.verify",
	}, "control-api-gateway")
	finalDescriptor := entity.ProviderCredentialDescriptor{
		SecretName: "runtime-provider-rejection-reauthorized",
		SecretUID:  "40000000-0000-4000-8000-000000000002", SecretResourceVersion: "reauth-2",
		ContentSHA256: strings.Repeat("e", 64),
	}
	reauthorized, err := service.Execute(ctx, command.Command{Kind: command.RefreshProviderAuthorization, Principal: deviceVerifyOwner,
		Mutation: value.Mutation{IdempotencyKey: "provider-rejection-device-verify", ExpectedVersion: &pendingVersion},
		Payload: command.ProviderAccountInput{AccountRef: rejectedAccountRef, AuthorizationRef: deviceAuthorizationRef,
			AuthorizationMethod: "DEVICE_CODE", AuthorizationState: "AUTHORIZED", MaterializerAttemptRef: materializerAttemptRef,
			ExternalAccountMasked: "Reauthorized account", Credential: &finalDescriptor},
	})
	if err != nil || reauthorized.ProviderAccount == nil {
		t.Fatalf("verify device reauthorization: account=%#v err=%v", reauthorized.ProviderAccount, err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE control_plane.provider_credential_cleanup_tasks
		SET eligible_at = clock_timestamp() + interval '1 day', updated_at = clock_timestamp()
		WHERE provider_account_id = $1::uuid AND state = 'PENDING'
	`, accountID); err != nil {
		t.Fatalf("isolate device reauthorization cleanup fixture: %v", err)
	}
	state, currentCredentialID, finalVersion := accountState(accountID)
	if state != "AUTHORIZED" || currentCredentialID == "" || finalVersion != pendingVersion+1 {
		t.Fatalf("new credential did not restore provider account: state=%s credential=%s version=%d", state, currentCredentialID, finalVersion)
	}
	if _, err := pool.Exec(ctx, `UPDATE control_plane.provider_accounts SET state = 'DISABLED', enabled = false WHERE id = $1::uuid`, fallbackAccountID); err != nil {
		t.Fatalf("disable fallback provider for exact restored selection: %v", err)
	}
	defer func() {
		if _, restoreErr := pool.Exec(context.WithoutCancel(ctx), `UPDATE control_plane.provider_accounts SET state = 'AUTHORIZED', enabled = true WHERE id = $1::uuid`, fallbackAccountID); restoreErr != nil {
			t.Errorf("restore fallback provider account: %v", restoreErr)
		}
	}()
	tx, err = pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin restored provider selection: %v", err)
	}
	selectedAccountID, selectErr := repository.selectProviderAccountForAgent(ctx, tx, ownerScope.organizationID, agent.Ref)
	if rollbackErr := tx.Rollback(ctx); rollbackErr != nil {
		t.Fatalf("rollback restored provider selection: %v", rollbackErr)
	}
	if selectErr != nil || selectedAccountID != accountID {
		t.Fatalf("reauthorized provider was not selected: account=%s err=%v", selectedAccountID, selectErr)
	}
}

// createLifecycleAgent creates a project-scoped fixture agent through CreateAgent with the caller
// principal/key/name, fixed bounded-task purpose/instructions and the name as role description. It
// fails the test on command error or a missing Agent and returns a value copy of the server
// result; it does not publish instructions, claim work or deep-copy nested data.
// createLifecycleAgent создаёт тестового агента проекта через CreateAgent с переданными
// principal/key/name, фиксированными purpose/instructions ограниченной задачи и name как role
// description. Завершает тест при ошибке команды или отсутствии Agent и возвращает копию значения
// серверного результата; не публикует instructions, не claim работу и не копирует вложенные данные
// глубоко.
func createLifecycleAgent(t *testing.T, ctx context.Context, service *platformservice.Service, owner value.Principal, projectRef, key, name string) entity.Agent {
	t.Helper()
	result, err := service.Execute(ctx, command.Command{Kind: command.CreateAgent, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: key}, Payload: command.AgentInput{
			ProjectRef: projectRef, Name: name, Purpose: "Complete a bounded business task", RoleDescription: name,
			Instructions: "Complete only the assigned task and return a concise, verifiable result.\n\n{{task_message}}",
		}})
	if err != nil || result.Agent == nil {
		t.Fatalf("create %s: result=%#v err=%v", key, result.Agent, err)
	}
	return *result.Agent
}

// testDirectRunLifecycle creates an agent and clean/quarantined artifact fixtures, checks
// filtered/keyset catalogs and canonical source-group cursors, then requires Files capability for
// bindings and attachment launches. It verifies immutable revision/idempotency, VFS projections, a
// materialized run graph, session FIFO and preservation of a user-edited title. Exact lease-bound
// artifact reads reject a wrong fence; successful completion closes the root with synthetic usage
// and a downloadable one-time-grant result. A stable prospective preview has no fabricated runtime
// identity, invalid/stale context pins are rejected and exact continuation input reuse preserves
// producer RESULT classification. Cancel/retry retains lineage with attempt two and authoritative
// monotonic event deltas. Delegated checks and storage reads are fixture operations, not live
// provider execution.
// testDirectRunLifecycle создаёт агента и clean/quarantined artifact fixtures, проверяет
// filtered/keyset catalogs и canonical source-group cursors, затем требует Files capability для
// bindings и launch с attachments. Проверяет immutable revision/idempotency, VFS projections,
// materialized run graph, FIFO session и сохранение пользовательского заголовка. Artifact reads по
// точному lease отклоняют неверный fence; успешное завершение закрывает root с синтетическим usage
// и результатом для скачивания по одноразовому grant. Устойчивый prospective preview не выдумывает
// runtime identity, неправильные/устаревшие context pins запрещены, повторное использование
// точного continuation input сохраняет классификацию producer RESULT. Cancel/retry сохраняет
// lineage со второй attempt и авторитетными монотонными event deltas. Делегированные проверки и
// storage reads являются операциями оснастки, а не исполнением живого provider.
func testDirectRunLifecycle(t *testing.T, ctx context.Context, repository *Repository) {
	t.Helper()
	seedObservedCatalogFixture(t, ctx, repository)
	owner, worker := resolveExecutionLifecycleTestPrincipals(t, ctx, repository)
	runtimeReader := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.artifact.read",
	}, "runtime-controller")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct lifecycle service: %v", err)
	}
	project, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "lifecycle-project-1"}, Payload: command.ProjectInput{
			Name: "Customer support", Purpose: "Resolve customer requests", Language: "en",
		}})
	if err != nil || project.Project == nil {
		t.Fatalf("create lifecycle project: result=%#v err=%v", project.Project, err)
	}
	agent, err := service.Execute(ctx, command.Command{Kind: command.CreateAgent, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "lifecycle-agent-1"}, Payload: command.AgentInput{
			ProjectRef: project.Project.Ref, Name: "Support specialist", Purpose: "Prepare customer responses",
			RoleDescription: "Customer support specialist", Instructions: "Analyze the request and prepare a clear, safe customer response.\n\n{{task_message}}",
		}})
	if err != nil || agent.Agent == nil {
		t.Fatalf("create lifecycle agent: result=%#v err=%v", agent.Agent, err)
	}
	uploaded, err := service.UploadArtifact(ctx, owner, value.Mutation{IdempotencyKey: "artifact-upload-1"}, platformrepo.ArtifactUpload{
		ProjectRef: project.Project.Ref, FolderPath: "/projects/" + project.Project.Ref + "/files", FileName: "support-policy.md", MediaType: "application/octet-stream",
		SizeBytes: int64(len("# Support policy\n")), Reader: strings.NewReader("# Support policy\n"),
	})
	if err != nil || uploaded.ScanState != "CLEAN" || uploaded.MediaType != "text/markdown" || uploaded.Revision != 1 || uploaded.Source != "CONTROL_CENTER" {
		t.Fatalf("upload knowledge artifact: artifact=%#v err=%v", uploaded, err)
	}
	uploadedSetRef := finalizedAttachmentSetRef(t, ctx, service, owner, project.Project.Ref,
		"RUN_INPUT", "lifecycle-attachment-set-without-capability", uploaded.Ref)
	if _, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "lifecycle-launch-without-files"}, Payload: command.LaunchRunInput{
			ProjectRef: project.Project.Ref, Title: "Answer with attachment", Task: "Use the attached support policy.",
			Target: entity.RunTarget{Type: "AGENT", Ref: agent.Agent.Ref}, AttachmentSetRef: uploadedSetRef,
		}}); !errors.Is(err, domainerrs.ErrCapabilityRequired) {
		t.Fatalf("launch agent with artifact without Files capability: %v", err)
	}
	preview, err := service.DownloadArtifact(ctx, owner, uploaded.Ref, "PREVIEW")
	if err != nil || preview.GrantRef == "" {
		t.Fatalf("open safe artifact preview: grant=%q err=%v", preview.GrantRef, err)
	}
	previewBody, previewReadErr := io.ReadAll(preview.Reader)
	previewCloseErr := preview.Reader.Close()
	if previewReadErr != nil || previewCloseErr != nil || string(previewBody) != "# Support policy\n" {
		t.Fatalf("read safe artifact preview: body=%q read_err=%v close_err=%v", string(previewBody), previewReadErr, previewCloseErr)
	}
	quarantined, err := service.UploadArtifact(ctx, owner, value.Mutation{IdempotencyKey: "artifact-quarantine-1"}, platformrepo.ArtifactUpload{
		ProjectRef: project.Project.Ref, FileName: "unsafe.exe", MediaType: "application/octet-stream",
		SizeBytes: 2, Reader: strings.NewReader("MZ"),
	})
	if err != nil || quarantined.ScanState != "QUARANTINED" {
		t.Fatalf("quarantine executable artifact: artifact=%#v err=%v", quarantined, err)
	}
	cleanArtifacts, cleanTotal, cleanNext, err := service.ListArtifacts(ctx, owner, query.Filter{
		ProjectRef: project.Project.Ref, Query: "support-policy", ArtifactType: "TEXT", ScanState: "CLEAN",
		SourceKind: "CONTROL_CENTER", Page: query.Page{Size: 1},
	})
	if err != nil || cleanTotal != 1 || cleanNext != "" || len(cleanArtifacts) != 1 || cleanArtifacts[0].Ref != uploaded.Ref {
		t.Fatalf("server-side artifact filters were not applied before limit: artifacts=%#v next=%q err=%v", cleanArtifacts, cleanNext, err)
	}
	firstPage, firstTotal, nextPageToken, err := service.ListArtifacts(ctx, owner, query.Filter{
		ProjectRef: project.Project.Ref, Page: query.Page{Size: 1},
	})
	firstRef, secondRef := quarantined.Ref, uploaded.Ref
	if uploaded.CreatedAt.After(quarantined.CreatedAt) || uploaded.CreatedAt.Equal(quarantined.CreatedAt) && uploaded.Ref > quarantined.Ref {
		firstRef, secondRef = uploaded.Ref, quarantined.Ref
	}
	if err != nil || firstTotal != 2 || len(firstPage) != 1 || firstPage[0].Ref != firstRef || nextPageToken == "" {
		t.Fatalf("first artifact cursor page is unstable: artifacts=%#v next=%q err=%v", firstPage, nextPageToken, err)
	}
	secondPage, secondTotal, finalPageToken, err := service.ListArtifacts(ctx, owner, query.Filter{
		ProjectRef: project.Project.Ref, Page: query.Page{Size: 1, Token: nextPageToken},
	})
	if err != nil || secondTotal != 2 || len(secondPage) != 1 || secondPage[0].Ref != secondRef || finalPageToken != "" {
		t.Fatalf("second artifact cursor page is unstable: artifacts=%#v next=%q err=%v", secondPage, finalPageToken, err)
	}
	group := query.Filter{ProjectRef: project.Project.Ref, SourceKinds: []string{"INTEGRATION_RESULT", "CONTROL_CENTER"}, Page: query.Page{Size: 1}}
	groupFirst, groupTotal, groupCursor, groupErr := service.ListArtifacts(ctx, owner, group)
	if groupErr != nil || groupTotal != 2 || len(groupFirst) != 1 || groupCursor == "" {
		t.Fatalf("artifact source group count/page: %v", groupErr)
	}
	group.SourceKinds = []string{"CONTROL_CENTER", "INTEGRATION_RESULT"}
	group.Page.Token = groupCursor
	groupSecond, groupTotal, groupEnd, groupErr := service.ListArtifacts(ctx, owner, group)
	if groupErr != nil || groupTotal != 2 || len(groupSecond) != 1 || groupSecond[0].Ref == groupFirst[0].Ref || groupEnd != "" {
		t.Fatalf("artifact source group canonical cursor: %v", groupErr)
	}
	group.SourceKinds = []string{"CONTROL_CENTER"}
	if _, _, _, groupErr = service.ListArtifacts(ctx, owner, group); !errors.Is(groupErr, domainerrs.ErrInvalid) {
		t.Fatalf("artifact source group cursor accepted changed filter: %v", groupErr)
	}
	for _, invalid := range []query.Filter{
		{SourceKind: "CONTROL_CENTER", SourceKinds: []string{"CONTROL_CENTER"}},
		{SourceKinds: []string{"CONTROL_CENTER", "CONTROL_CENTER"}},
		{SourceKinds: []string{"UNKNOWN"}},
		{SourceKinds: []string{""}},
	} {
		if _, _, _, groupErr = service.ListArtifacts(ctx, owner, invalid); !errors.Is(groupErr, domainerrs.ErrInvalid) {
			t.Fatalf("artifact source group invalid filter accepted: %v", groupErr)
		}
	}
	if _, _, _, err := service.ListArtifacts(ctx, owner, query.Filter{
		ProjectRef: project.Project.Ref, ArtifactType: "EXECUTABLE", Page: query.Page{Size: 1},
	}); !errors.Is(err, domainerrs.ErrInvalid) {
		t.Fatalf("unknown artifact type was accepted: %v", err)
	}
	if _, err := service.DownloadArtifact(ctx, owner, quarantined.Ref, "DOWNLOAD"); !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("download quarantined artifact must be forbidden: %v", err)
	}
	testArtifactCatalogTotals(t, ctx, service, owner, project.Project.Ref)
	testVFSEligibility(t, ctx, repository, service, owner)
	uploadedVersion := uploaded.Version
	if _, err := service.Execute(ctx, command.Command{Kind: command.ChangeArtifactBinding, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "artifact-binding-without-capability", ExpectedVersion: &uploadedVersion},
		Payload:  command.ArtifactBindingInput{ArtifactRef: uploaded.Ref, AgentRef: agent.Agent.Ref, Enabled: true},
	}); !errors.Is(err, domainerrs.ErrConflict) {
		t.Fatalf("bind knowledge artifact without Files capability: %v", err)
	}
	agentVersion := agent.Agent.Version
	filesCapability, err := service.Execute(ctx, command.Command{Kind: command.ChangeAgentCapability, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "lifecycle-agent-files-capability", ExpectedVersion: &agentVersion},
		Payload:  command.AgentBindingInput{AgentRef: agent.Agent.Ref, BindingRef: runtimecontract.ArtifactCapability, Enabled: true},
	})
	if err != nil || filesCapability.Agent == nil || !contains(filesCapability.Agent.Capabilities, runtimecontract.ArtifactCapability) {
		t.Fatalf("grant Files capability: agent=%#v err=%v", filesCapability.Agent, err)
	}
	agent.Agent = filesCapability.Agent
	bound, err := service.Execute(ctx, command.Command{Kind: command.ChangeArtifactBinding, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "artifact-binding-1", ExpectedVersion: &uploadedVersion},
		Payload:  command.ArtifactBindingInput{ArtifactRef: uploaded.Ref, AgentRef: agent.Agent.Ref, Enabled: true},
	})
	if err != nil || bound.Artifact == nil || bound.Artifact.FileName != uploaded.FileName || len(bound.Artifact.Bindings) != 1 || bound.Artifact.Bindings[0] != agent.Agent.Ref {
		t.Fatalf("bind knowledge artifact: artifact=%#v err=%v", bound.Artifact, err)
	}
	boundAgent, err := service.GetAgent(ctx, owner, agent.Agent.Ref)
	if err != nil || len(boundAgent.KnowledgeArtifactRefs) != 1 || boundAgent.KnowledgeArtifactRefs[0] != uploaded.Ref || boundAgent.Version != agent.Agent.Version+1 {
		t.Fatalf("read normalized knowledge binding: agent=%#v err=%v", boundAgent, err)
	}
	workspaceFiles, workspaceTotal, _, err := service.ListVFSNodes(ctx, owner, query.Filter{ProjectRef: project.Project.Ref,
		ResourceRef: "/projects/" + project.Project.Ref + "/agents/" + agent.Agent.Ref + "/workspace/inputs"})
	if err != nil || workspaceTotal != 1 || len(workspaceFiles) != 1 || workspaceFiles[0].EntityRef != uploaded.Ref || workspaceFiles[0].Revision != uploaded.Revision || workspaceFiles[0].Selectable || workspaceFiles[0].SelectionReason != "IMMUTABLE_CONTEXT" {
		t.Fatalf("agent workspace source projection: total=%d err=%v", workspaceTotal, err)
	}
	secondRevision, err := service.UploadArtifact(ctx, owner, value.Mutation{IdempotencyKey: "artifact-upload-2"}, platformrepo.ArtifactUpload{
		ProjectRef: project.Project.Ref, FolderPath: "/projects/" + project.Project.Ref + "/files", FileName: "support-policy.md", MediaType: "text/markdown",
		SizeBytes: int64(len("# Updated policy\n")), Reader: strings.NewReader("# Updated policy\n"),
	})
	if err != nil || secondRevision.Revision != 2 {
		t.Fatalf("create second artifact revision: artifact=%#v err=%v", secondRevision, err)
	}
	if _, err := service.UploadArtifact(ctx, owner, value.Mutation{IdempotencyKey: "artifact-content-conflict"}, platformrepo.ArtifactUpload{
		ProjectRef: project.Project.Ref, FileName: "same.txt", MediaType: "text/plain", SizeBytes: 5, Reader: strings.NewReader("alpha"),
	}); err != nil {
		t.Fatalf("create artifact idempotency baseline: %v", err)
	}
	if _, err := service.UploadArtifact(ctx, owner, value.Mutation{IdempotencyKey: "artifact-content-conflict"}, platformrepo.ArtifactUpload{
		ProjectRef: project.Project.Ref, FileName: "same.txt", MediaType: "text/plain", SizeBytes: 5, Reader: strings.NewReader("bravo"),
	}); !errors.Is(err, domainerrs.ErrIdempotencyReuse) {
		t.Fatalf("same artifact key with different content: %v", err)
	}
	runAttachmentSetRef := finalizedAttachmentSetRef(t, ctx, service, owner, project.Project.Ref,
		"RUN_INPUT", "lifecycle-run-attachment-set", secondRevision.Ref)
	testReadonlyArtifactClaim(t, ctx, repository, service, owner, worker, runtimeReader, project.Project.Ref, agent.Agent.Ref, runAttachmentSetRef, secondRevision.Ref)
	ctx = value.WithPresentationLocale(ctx, "ru")
	launch, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "lifecycle-launch-1"}, Payload: command.LaunchRunInput{
			ProjectRef: project.Project.Ref, Title: "Answer customer", TitleSource: "USER_EDITED", Task: "Prepare an answer about delivery status.",
			Target: entity.RunTarget{Type: "AGENT", Ref: agent.Agent.Ref}, Input: map[string]any{"ticket": "SUP-42", "userLocale": "en"},
			AttachmentSetRef: runAttachmentSetRef,
		}})
	if err != nil || launch.Run == nil || launch.Graph == nil || launch.Run.State != "RUNNING" || launch.Run.TitleSource != "USER_EDITED" || len(launch.Graph.Nodes) != 2 {
		t.Fatalf("launch direct run: run=%#v graph=%#v err=%v", launch.Run, launch.Graph, err)
	}
	readRun, readGraph, err := service.GetRunGraph(ctx, owner, launch.Run.Ref)
	if err != nil || readRun.Ref != launch.Run.Ref || len(readGraph.Nodes) != 2 {
		t.Fatalf("read materialized run graph: run=%#v graph=%#v err=%v", readRun, readGraph, err)
	}
	for _, node := range readGraph.Nodes {
		if node.MaterializationState != "MATERIALIZED" {
			t.Fatalf("read run graph node without materialization state: %#v", node)
		}
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.LaunchRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "lifecycle-concurrent-session"}, Payload: command.LaunchRunInput{
			ProjectRef: project.Project.Ref, SessionRef: launch.Run.SessionRef, Title: "Concurrent answer",
			Task: "This turn must wait for the current one.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Agent.Ref},
		}}); !errors.Is(err, domainerrs.ErrConflict) {
		t.Fatalf("active Session accepted a concurrent turn: %v", err)
	}
	claimed, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "lifecycle-first-claim"}, Payload: command.LeaseInput{WorkloadInstance: "runtime-test", Limit: 1}})
	if err != nil || len(claimed.RuntimeItems) != 1 {
		t.Fatalf("claim lifecycle execution: claims=%d err=%v", len(claimed.RuntimeItems), err)
	}
	lease := claimed.RuntimeItems[0]
	metadata, err := service.Execute(ctx, command.Command{Kind: command.ProposeRunMetadata, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "lifecycle-run-metadata"}, Payload: command.ProposeRunMetadataInput{
			LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: lease["generation"].(int64),
			Title: "Agent-proposed support run", ActivitySummary: "Preparing the support response",
		}})
	if err != nil || metadata.Run == nil || metadata.Run.Title != launch.Run.Title ||
		metadata.Run.TitleSource != "USER_EDITED" || metadata.Run.ActivitySummary != "Preparing the support response" {
		t.Fatalf("propose run metadata without overriding user title: run=%#v err=%v", metadata.Run, err)
	}
	viewer, err := repository.ResolvePrincipal(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	readbackCtx := value.WithPresentationLocale(ctx, "en")
	initial, err := repository.GetPromptMaterializationSnapshot(readbackCtx, viewer, "RUN", launch.Run.Ref)
	if err != nil || initial.Variables["user.locale"] != "ru" || initial.Variables["project.locale"] != "en" {
		t.Fatalf("request language did not survive claim and readback: %v", err)
	}
	current, err := repository.resolveScope(readbackCtx, viewer)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := repository.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	err = repository.hydrateRuntimePromptContext(readbackCtx, tx, current, initial.Variables["node.ref"], &initial, runtimecontract.RuntimeEnvironmentPolicy{}, 0)
	if err != nil || initial.Variables["user.locale"] != "ru" {
		t.Fatalf("activity summary overwrote the root language: %v", err)
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	catalog, ok := lease["artifacts"].([]map[string]any)
	if !ok || len(catalog) != 2 {
		t.Fatalf("runtime artifact catalog = %#v, want input and knowledge artifacts", lease["artifacts"])
	}
	testRuntimeFileQueries(t, ctx, repository, service, owner, lease)
	runtimeDownload, err := service.ReadExecutionArtifact(ctx, runtimeReader, stringMap(lease, "leaseRef"), stringMap(lease, "fence"), lease["generation"].(int64), secondRevision.Ref)
	if err != nil {
		t.Fatalf("read lease-bound runtime artifact: %v", err)
	}
	runtimeBody, runtimeReadErr := io.ReadAll(runtimeDownload.Reader)
	runtimeCloseErr := runtimeDownload.Reader.Close()
	if runtimeReadErr != nil || runtimeCloseErr != nil || string(runtimeBody) != "# Updated policy\n" || runtimeDownload.Artifact.Digest != secondRevision.Digest {
		t.Fatalf("runtime artifact body=%q artifact=%#v read_err=%v close_err=%v", string(runtimeBody), runtimeDownload.Artifact, runtimeReadErr, runtimeCloseErr)
	}
	if _, err := service.ReadExecutionArtifact(ctx, runtimeReader, stringMap(lease, "leaseRef"), "wrong-fence", lease["generation"].(int64), secondRevision.Ref); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("runtime artifact accepted a stale fence: %v", err)
	}
	completed := completeClaimedExecution(t, ctx, service, worker, lease, "lifecycle-first", true)
	if completed.Run == nil || completed.Run.State != "SUCCEEDED" || len(completed.CreatedRefs) != 1 || completed.Run.Usage != turnUsageFixture() {
		t.Fatalf("complete direct run: run=%#v artifacts=%v", completed.Run, completed.CreatedRefs)
	}
	if completed.Graph == nil || graphNodeState(completed.Graph.Nodes, "ROOT_PROCESS") != "SUCCEEDED" {
		t.Fatalf("completed run left the root graph active: %#v", completed.Graph)
	}
	download, err := service.DownloadArtifact(ctx, owner, completed.CreatedRefs[0], "DOWNLOAD")
	if err != nil {
		t.Fatalf("open generated artifact download: %v", err)
	}
	if download.GrantRef == "" {
		t.Fatal("download must materialize a one-time grant")
	}
	body, readErr := io.ReadAll(download.Reader)
	closeErr := download.Reader.Close()
	if readErr != nil || closeErr != nil || string(body) != "Customer response is ready.\n" {
		t.Fatalf("download generated artifact: body=%q read_err=%v close_err=%v", string(body), readErr, closeErr)
	}
	outputAttachmentSetRef := finalizedAttachmentSetRef(t, ctx, service, owner, project.Project.Ref,
		"SESSION_TURN", "lifecycle-output-reuse-set", completed.CreatedRefs[0])
	continuationContext := query.PromptPreviewContext{Task: "Add a concise follow-up for the customer.", AttachmentSetRef: outputAttachmentSetRef}
	prospective, err := service.PreviewPromptTemplateWithContext(ctx, owner, defaultContinuationTemplate,
		"SESSION_CONTINUATION", launch.Run.SessionRef, false, continuationContext, "")
	if err != nil || prospective.RuntimeDiff == nil || prospective.ContextPin.Digest == "" {
		t.Fatalf("prospective continuation preview missing: %v", err)
	}
	if prospective.RuntimeDiff.CurrentRevisionRef != "" || prospective.RuntimeDiff.TurnRef != "" || prospective.RuntimeDiff.Attempt != 0 {
		t.Fatal("prelaunch continuation fabricated runtime identity")
	}
	previewAgain, err := service.PreviewPromptTemplateWithContext(ctx, owner, defaultContinuationTemplate,
		"SESSION_CONTINUATION", launch.Run.SessionRef, false, continuationContext, prospective.ContextPin.Digest)
	if err != nil || previewAgain.RuntimeDiff == nil || previewAgain.RuntimeDiff.Digest != prospective.RuntimeDiff.Digest {
		t.Fatalf("prospective continuation preview changed without mutation: %v", err)
	}
	for _, rejected := range []struct {
		pin      string
		expected error
	}{{"malformed", domainerrs.ErrInvalid}, {strings.Repeat("f", 64), domainerrs.ErrVersionMismatch}} {
		_, err := service.Execute(ctx, command.Command{Kind: command.AddSessionTurn, Principal: owner,
			Mutation: value.Mutation{IdempotencyKey: "lifecycle-rejected-preview-" + rejected.pin[:3]}, Payload: command.SessionTurnInput{
				SessionRef: launch.Run.SessionRef, Task: continuationContext.Task, AttachmentSetRef: outputAttachmentSetRef, ExpectedPromptContextDigest: rejected.pin}})
		if !errors.Is(err, rejected.expected) {
			t.Fatalf("invalid continuation preview pin accepted: %v", err)
		}
	}
	continued, err := service.Execute(ctx, command.Command{Kind: command.AddSessionTurn, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "lifecycle-continuation-1"}, Payload: command.SessionTurnInput{
			SessionRef: launch.Run.SessionRef, RunRef: launch.Run.Ref, Task: "Add a concise follow-up for the customer.",
			AttachmentSetRef:            outputAttachmentSetRef,
			ExpectedPromptContextDigest: prospective.ContextPin.Digest,
		}})
	if err != nil || continued.Run == nil || continued.Graph == nil || continued.Run.State != "RUNNING" {
		t.Fatalf("continue session: run=%#v graph=%#v err=%v", continued.Run, continued.Graph, err)
	}
	resultPath := "/projects/" + project.Project.Ref + "/runs/" + launch.Run.Ref + "/workspace/results"
	inputPath := "/projects/" + project.Project.Ref + "/runs/" + continued.Run.Ref + "/workspace/inputs"
	results, resultTotal, _, err := service.ListVFSNodes(ctx, owner, query.Filter{
		ProjectRef: project.Project.Ref, ResourceRef: resultPath, Page: query.Page{Size: 20},
	})
	if err != nil || resultTotal != 1 || len(results) != 1 || results[0].EntityRef != completed.CreatedRefs[0] || results[0].Kind != "RESULT" {
		t.Fatalf("VFS lost producer Run output classification: nodes=%#v total=%d err=%v", results, resultTotal, err)
	}
	inputs, inputTotal, _, err := service.ListVFSNodes(ctx, owner, query.Filter{
		ProjectRef: project.Project.Ref, ResourceRef: inputPath, Page: query.Page{Size: 20},
	})
	if err != nil || inputTotal != 1 || len(inputs) != 1 || inputs[0].EntityRef != completed.CreatedRefs[0] || inputs[0].Kind != "INPUT" {
		t.Fatalf("VFS did not resolve exact continuation AttachmentSet input: nodes=%#v total=%d err=%v", inputs, inputTotal, err)
	}
	results, resultTotal, _, err = service.ListVFSNodes(ctx, owner, query.Filter{
		ProjectRef: project.Project.Ref, ResourceRef: resultPath, Page: query.Page{Size: 20},
	})
	if err != nil || resultTotal != 1 || len(results) != 1 || results[0].Kind != "RESULT" {
		t.Fatalf("VFS input reuse changed producer classification: nodes=%#v total=%d err=%v", results, resultTotal, err)
	}
	continuedVersion := continued.Run.Version
	cancelled, err := service.Execute(ctx, command.Command{Kind: command.CancelRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "lifecycle-cancel-1", ExpectedVersion: &continuedVersion},
		Payload:  command.RunCommandInput{RunRef: continued.Run.Ref, Reason: "No longer needed"},
	})
	if err != nil || cancelled.Run == nil || cancelled.Run.State != "CANCELLED" {
		t.Fatalf("cancel continued run: run=%#v err=%v", cancelled.Run, err)
	}
	cancelledVersion := cancelled.Run.Version
	retried, err := service.Execute(ctx, command.Command{Kind: command.RetryRun, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "lifecycle-retry-1", ExpectedVersion: &cancelledVersion},
		Payload:  command.RunCommandInput{RunRef: cancelled.Run.Ref, Reason: "Retry with the same bounded input"},
	})
	if err != nil || retried.Run == nil || retried.Graph == nil || retried.Run.Attempt != 2 || retried.Run.RetryOfRunRef != cancelled.Run.Ref {
		t.Fatalf("retry cancelled run: run=%#v graph=%#v err=%v", retried.Run, retried.Graph, err)
	}
	completedRetry := claimAndCompleteRun(t, ctx, service, worker, retried.Run.Ref, "lifecycle-retry", false)
	assertContinuationNoticeReadback(t, ctx, repository, retried.Run.Ref)
	events, currentSequence, complete, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: completedRetry.Run.Ref, Limit: 100})
	if err != nil || !complete || len(events) == 0 || currentSequence != events[len(events)-1].Sequence {
		t.Fatalf("read retry event stream: events=%d sequence=%d complete=%v err=%v", len(events), currentSequence, complete, err)
	}
	for index, event := range events {
		if event.Sequence != int64(index+1) {
			t.Fatalf("non-monotonic event sequence at %d: %d", index, event.Sequence)
		}
		if event.Delta.Run == nil || event.Delta.Run.Ref != event.RunRef || event.Delta.Run.EventSequence != event.Sequence || event.Delta.Run.GraphRevision != event.GraphRevision {
			t.Fatalf("event %d does not carry an authoritative run delta: %#v", event.Sequence, event.Delta.Run)
		}
		if event.NodeRef != "" && (event.Delta.Node == nil || event.Delta.Node.Ref != event.NodeRef) {
			t.Fatalf("event %d lost its node delta: node_ref=%s delta=%#v", event.Sequence, event.NodeRef, event.Delta.Node)
		}
		if event.EdgeRef != "" && (event.Delta.Edge == nil || event.Delta.Edge.Ref != event.EdgeRef) {
			t.Fatalf("event %d lost its edge delta: edge_ref=%s delta=%#v", event.Sequence, event.EdgeRef, event.Delta.Edge)
		}
	}
}

// claimAndCompleteRun claims at most one execution for the fixed fixture workload using the
// derived claim key, requires exactly one item for expectedRunRef and delegates
// progress/completion with the same worker, context, key and artifact option. Any mismatch fails
// the test; the helper does not launch a run or choose a different claim.
// claimAndCompleteRun claim не более одного execution для фиксированного тестового workload с
// производным claim key, требует ровно один item для expectedRunRef и делегирует
// progress/completion с теми же worker, context, key и artifact option. Любое несовпадение
// завершает тест; helper не запускает run и не выбирает другой claim.
func claimAndCompleteRun(t *testing.T, ctx context.Context, service *platformservice.Service, worker value.Principal, expectedRunRef, key string, artifact bool) command.Result {
	t.Helper()
	return completeClaimedExecution(t, ctx, service, worker, claimComponentExecution(t, ctx, service, worker, expectedRunRef, key), key, artifact)
}

// claimComponentExecution requires one exact fixture execution and never logs claim bodies, fences or provider metadata.
// It preserves the original claim key, workload, limit and failure behavior for completion and workflow fixtures.
// claimComponentExecution требует один exact fixture execution и не логирует claim bodies, fences либо provider metadata.
// Сохраняет прежние claim key, workload, limit и failure behavior для completion и workflow fixtures.
func claimComponentExecution(t *testing.T, ctx context.Context, service *platformservice.Service, worker value.Principal, expectedRunRef, key string) map[string]any {
	t.Helper()
	claimed, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: key + "-claim"}, Payload: command.LeaseInput{WorkloadInstance: "runtime-test", Limit: 1}})
	if err != nil || len(claimed.RuntimeItems) != 1 || stringMap(claimed.RuntimeItems[0], "runRef") != expectedRunRef {
		t.Fatalf("claim %s execution: expected_run=%s count=%d error_nil=%t", key, expectedRunRef, len(claimed.RuntimeItems), err == nil)
	}
	return claimed.RuntimeItems[0]
}

// completeClaimedExecution forwards the supplied fixture lease, context, worker, key and artifact
// flag to the summary-aware completion helper with its fixed customer-response summary. It adds no
// independent command, validation, usage accounting or test-helper marking.
// completeClaimedExecution передаёт тестовые lease, context, worker, key и artifact flag в helper
// завершения с фиксированным резюме ответа клиенту. Не добавляет самостоятельную команду,
// валидацию, учёт usage или пометку test helper.
func completeClaimedExecution(t *testing.T, ctx context.Context, service *platformservice.Service, worker value.Principal, lease map[string]any, key string, artifact bool) command.Result {
	return completeClaimedExecutionWithSummary(t, ctx, service, worker, lease, key, artifact, "Customer response prepared")
}

// completeClaimedExecutionWithSummary reports progress and then completes the exact
// lease/fence/generation successfully using separate derived idempotency keys and synthetic usage.
// If requested, it attaches fixed text bytes with matching SHA-256, size, filename and media type;
// otherwise the artifact slice is empty. It fails on either command error and returns the
// completion result without asserting a particular run state or executing a provider.
// completeClaimedExecutionWithSummary сообщает progress, затем успешно завершает точные
// lease/fence/generation с разными производными idempotency keys и синтетическим usage. По запросу
// прикладывает фиксированные текстовые байты с совпадающими SHA-256, size, filename и media type;
// иначе artifact slice пуст. Завершает тест при ошибке любой команды и возвращает completion
// result без требования конкретного run state или исполнения provider.
func completeClaimedExecutionWithSummary(t *testing.T, ctx context.Context, service *platformservice.Service, worker value.Principal, lease map[string]any, key string, artifact bool, resultSummary string) command.Result {
	t.Helper()
	if _, err := service.Execute(ctx, command.Command{Kind: command.ReportExecutionProgress, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: key + "-progress"}, Payload: command.LeaseInput{
			LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: lease["generation"].(int64), Progress: "Preparing the result",
		}}); err != nil {
		t.Fatalf("report %s progress: %v", key, err)
	}
	artifacts := []completionFileFixture{}
	if artifact {
		content := []byte("Customer response is ready.\n")
		digest := sha256.Sum256(content)
		artifacts = append(artifacts, completionFileFixture{FileName: "customer-response.txt", MediaType: "text/plain",
			SHA256: hex.EncodeToString(digest[:]), SizeBytes: int64(len(content)), Content: content})
	}
	completed, err := service.Execute(ctx, command.Command{Kind: command.CompleteExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: key + "-complete"}, Payload: withCompletionFiles(command.CompleteExecutionInput{
			LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: lease["generation"].(int64),
			Success: true, ResultSummary: resultSummary, NativeSession: nativeCheckpointForClaimFixture(lease),
			Usage: turnUsageFixture(),
		}, artifacts)})
	if err != nil {
		t.Fatalf("complete %s execution: %v", key, err)
	}
	return completed
}

// turnUsageFixture returns fixed internally related token counters and a model context window for
// component completion accounting: total input/output plus cached/cache-write and reasoning
// subsets. These synthetic observations are reusable values and are not measured provider
// consumption or billing evidence.
// turnUsageFixture возвращает фиксированные связанные token counters и model context window для
// компонентного учёта завершения: total input/output с cached/cache-write и reasoning subsets. Эти
// синтетические наблюдения являются повторно используемыми значениями, а не измеренным расходом
// provider или доказательством биллинга.
func turnUsageFixture() entity.TokenUsage {
	return entity.TokenUsage{
		TotalTokens: 120, InputTokens: 100, CachedInputTokens: 40,
		CacheWriteInputTokens: 10, OutputTokens: 20, ReasoningOutputTokens: 5,
		ModelContextWindow: 200000,
	}
}

// testSystemAssistantTypedPlan checks effect-free repeated warm heartbeats and exact operation
// permissions, then queues a system conversation without keyword-generated plans and preserves its
// meaningful title. A queued immutable attachment survives soft deletion for its captured runtime
// while new turns/ordinary reads reject it and active purge is blocked. Lease-bound
// resource/schema search enforces fence/generation/permission and stops after completion. The
// worker proposes a typed draft, the owner edits/validates/applies the exact revision, tool events
// reach outbox and the final conversation retains the exact operation receipt. Terminal purge and
// organization-scoped output download are checked independently. READY reports, synthetic
// execution output and persisted APPLIED do not imply an external model or live assistant ran.
// testSystemAssistantTypedPlan проверяет отсутствие новых эффектов при повторных warm heartbeats и
// точные operation permissions, затем ставит system conversation в очередь без планов по ключевым
// словам и сохраняет содержательный заголовок. Queued immutable attachment переживает soft
// deletion для captured runtime, но новые turns/обычное чтение запрещены, active purge
// заблокирован. Поиск ресурсов/схем по lease требует fence/generation/permission и прекращается
// после completion. Worker предлагает typed draft, владелец редактирует/валидирует/применяет
// точную revision, tool events попадают в outbox, итоговая conversation сохраняет точный operation
// receipt. Terminal purge и скачивание organization-scoped output проверяются отдельно. READY
// reports, синтетический execution output и сохранённый APPLIED не означают запуск внешней модели
// или живого ассистента.
func testSystemAssistantTypedPlan(t *testing.T, ctx context.Context, repository *Repository) {
	t.Helper()
	owner := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.assistant.turns.add",
	}, "control-api-gateway")
	worker := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "runtime-controller", Operation: "platform.runtime.assistant.plan.propose",
	}, "runtime-controller")
	runtimeReader := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.artifact.read",
	}, "runtime-controller")
	searchReader := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "runtime-controller", Operation: "platform.runtime.assistant.resources.search",
	}, "runtime-controller")
	toolWorker := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "runtime-controller", Operation: "platform.runtime.tool-call.record",
	}, "runtime-controller")
	warmWorker := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation",
		CallerWorkload: "runtime-controller", Operation: "platform.runtime.warm.report",
	}, "runtime-controller")
	service, err := platformservice.New(repository)
	if err != nil {
		t.Fatalf("construct platform service: %v", err)
	}
	assistantReadback, err := service.GetSystemAssistant(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	firstHeartbeat, err := service.ReportWarmRuntime(ctx, warmWorker, command.WarmRuntimeInput{
		WorkloadInstance: "catalog-observed-warm-fixture", RuntimeRevision: assistantReadback.DesiredRuntimeRevision, State: "READY",
	})
	if err != nil {
		t.Fatalf("report assistant readiness: %v", err)
	}
	var firstAuditCount, firstOutboxCount int
	if err := repository.pool.QueryRow(ctx, bootstrapComponentWarmHeartbeatCountsQuery).Scan(&firstAuditCount, &firstOutboxCount); err != nil {
		t.Fatalf("read first warm heartbeat effects: %v", err)
	}
	time.Sleep(2 * time.Millisecond)
	secondHeartbeat, err := service.ReportWarmRuntime(ctx, warmWorker, command.WarmRuntimeInput{
		WorkloadInstance: "catalog-observed-warm-fixture", RuntimeRevision: assistantReadback.DesiredRuntimeRevision, State: "READY",
	})
	if err != nil {
		t.Fatalf("repeat assistant heartbeat: %v", err)
	}
	var secondAuditCount, secondOutboxCount int
	if err := repository.pool.QueryRow(ctx, bootstrapComponentWarmHeartbeatCountsQuery).Scan(&secondAuditCount, &secondOutboxCount); err != nil {
		t.Fatalf("read repeated warm heartbeat effects: %v", err)
	}
	if firstHeartbeat.LastHeartbeatAt == nil || secondHeartbeat.LastHeartbeatAt == nil ||
		!secondHeartbeat.LastHeartbeatAt.After(*firstHeartbeat.LastHeartbeatAt) ||
		secondHeartbeat.Version != firstHeartbeat.Version || firstAuditCount != secondAuditCount || firstOutboxCount != secondOutboxCount {
		t.Fatalf("repeated warm heartbeat was not effect-free: first=%#v second=%#v audit=%d/%d outbox=%d/%d", firstHeartbeat, secondHeartbeat, firstAuditCount, secondAuditCount, firstOutboxCount, secondOutboxCount)
	}
	if _, err := service.ReportWarmRuntime(ctx, worker, command.WarmRuntimeInput{
		WorkloadInstance: "runtime-test", RuntimeRevision: systemassistant.CorePromptRevision, State: "READY",
	}); !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("non-heartbeat operation reported warm runtime: %v", err)
	}
	created, err := service.Execute(ctx, command.Command{Kind: command.CreateAssistantConversation, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "assistant-conversation-1"}, Payload: command.AssistantConversationInput{AssistantScope: "SYSTEM"}})
	if err != nil {
		t.Fatalf("create assistant conversation: %v", err)
	}
	assistantInputBody := "Approved organization policy\n"
	assistantInput, err := service.UploadArtifact(ctx, owner, value.Mutation{IdempotencyKey: "assistant-artifact-upload-1"}, platformrepo.ArtifactUpload{
		FileName: "organization-policy.txt", MediaType: "text/plain",
		SizeBytes: int64(len(assistantInputBody)), Reader: strings.NewReader(assistantInputBody),
	})
	if err != nil || assistantInput.ProjectRef != "" || assistantInput.ScanState != "CLEAN" {
		t.Fatalf("upload organization-scoped assistant artifact: artifact=%#v err=%v", assistantInput, err)
	}
	assistantAttachmentSetRef := finalizedAttachmentSetRef(t, ctx, service, owner, "",
		"ASSISTANT_MESSAGE", "assistant-attachment-set", assistantInput.Ref)
	organizationArtifacts, _, _, err := service.ListArtifacts(ctx, owner, query.Filter{
		Query: "organization-policy", ArtifactType: "TEXT", ScanState: "CLEAN", SourceKind: "CONTROL_CENTER", Page: query.Page{Size: 10},
	})
	if err != nil || len(organizationArtifacts) != 1 || organizationArtifacts[0].Ref != assistantInput.Ref || organizationArtifacts[0].ProjectRef != "" {
		t.Fatalf("list organization-scoped artifacts: artifacts=%#v err=%v", organizationArtifacts, err)
	}
	resolvedOwner, err := repository.ResolvePrincipal(ctx, owner)
	if err != nil {
		t.Fatalf("resolve owner readback: %v", err)
	}
	ownerScope, err := repository.resolveScope(ctx, resolvedOwner)
	if err != nil {
		t.Fatalf("resolve owner scope readback: %v", err)
	}
	var conversationID, sessionID, sessionRef, projectID, projectRef string
	var contextRoute, contextKind, contextRef string
	var conversationVersion int64
	if err := repository.pool.QueryRow(ctx, queryConfigurationAddassistantturncommandSelectAssistantConversationsOrganizationIdRefState,
		ownerScope.organizationID, created.Conversation.Ref,
	).Scan(&conversationID, &sessionID, &sessionRef, &projectID, &projectRef, &conversationVersion,
		&contextRoute, &contextKind, &contextRef); err != nil {
		t.Fatalf("read assistant conversation before turn: %v", err)
	}
	turn, err := service.Execute(ctx, command.Command{Kind: command.AddAssistantTurn, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "assistant-turn-1"}, Payload: command.AssistantTurnInput{
			ConversationRef: created.Conversation.Ref, Content: "Create a sales project", AttachmentSetRef: assistantAttachmentSetRef, DeliveryMode: "QUEUE",
		}})
	if err != nil || turn.Plan != nil {
		t.Fatalf("queue assistant turn without keyword fallback: plan=%#v err=%v", turn.Plan, err)
	}
	if turn.Conversation == nil || turn.Conversation.TitleSource != "SERVER_DEFAULT" ||
		turn.Conversation.Title != "Create a sales project" || turn.Conversation.TitleRevision != 2 || turn.Conversation.Context.Route != "" ||
		!reflect.DeepEqual(turn.Conversation.Context.AllowedOperations, []string{
			"CREATE_PROJECT", "CREATE_INTEGRATION_CONNECTION", "PUBLISH_INTEGRATION_DEFINITION",
			"CREATE_PROJECT_ASSISTANT",
			"CHANGE_SYSTEM_ASSISTANT_INTEGRATION_GRANT",
		}) {
		t.Fatalf("assistant turn returned incomplete conversation: %#v", turn.Conversation)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.ArchiveAssistantConversation, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "assistant-busy-archive", ExpectedVersion: &turn.Conversation.Version},
		Payload:  command.AssistantConversationArchiveInput{ConversationRef: created.Conversation.Ref}}); !errors.Is(err, domainerrs.ErrConflict) {
		t.Fatalf("archived active assistant execution: %v", err)
	}
	queuedInputVersion := assistantInput.Version
	var queuedRunRef, queuedRunTitle, queuedRunState string
	if err := repository.pool.QueryRow(ctx, `
		SELECT ref, title, state
		FROM control_plane.runs
		WHERE organization_id = $1::uuid AND session_id = $2::uuid
		ORDER BY created_at DESC, ref DESC
		LIMIT 1
	`, ownerScope.organizationID, sessionID).Scan(&queuedRunRef, &queuedRunTitle, &queuedRunState); err != nil {
		t.Fatalf("read queued assistant run descriptor: %v", err)
	}
	queuedImpact, err := service.GetArtifactImpact(ctx, owner, assistantInput.Ref, "DELETE")
	if err != nil || !queuedImpact.Permitted || queuedImpact.ActiveRuntimeCount != 1 || queuedImpact.ActiveRunsTruncated ||
		len(queuedImpact.ActiveRuns) != 1 || queuedImpact.ActiveRuns[0].RunRef != queuedRunRef ||
		queuedImpact.ActiveRuns[0].Title != queuedRunTitle || queuedImpact.ActiveRuns[0].State != queuedRunState ||
		len(queuedImpact.Blockers) != 0 {
		t.Fatalf("queued assistant input impact: impact=%#v err=%v", queuedImpact, err)
	}
	deletedInput, err := service.Execute(ctx, command.Command{Kind: command.DeleteArtifact, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "assistant-artifact-delete-before-claim-1", ExpectedVersion: &queuedInputVersion},
		Payload:  command.ArtifactLifecycleInput{ArtifactRef: assistantInput.Ref, ImpactDigest: queuedImpact.Digest},
	})
	if err != nil || deletedInput.Artifact == nil || deletedInput.Artifact.LifecycleState != "DELETED" {
		t.Fatalf("soft-delete queued assistant input: artifact=%#v err=%v", deletedInput.Artifact, err)
	}
	if _, err := service.DownloadArtifact(ctx, owner, assistantInput.Ref, "DOWNLOAD"); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("ordinary download exposed soft-deleted assistant input: %v", err)
	}
	rejectedConversation, err := service.Execute(ctx, command.Command{Kind: command.CreateAssistantConversation, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "assistant-conversation-deleted-input-1"}, Payload: command.AssistantConversationInput{AssistantScope: "SYSTEM"}})
	if err != nil || rejectedConversation.Conversation == nil {
		t.Fatalf("create assistant conversation for deleted input rejection: conversation=%#v err=%v", rejectedConversation.Conversation, err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.AddAssistantTurn, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "assistant-turn-deleted-input-1"}, Payload: command.AssistantTurnInput{
			ConversationRef: rejectedConversation.Conversation.Ref, Content: "Must not bind deleted input", AttachmentSetRef: assistantAttachmentSetRef, DeliveryMode: "QUEUE",
		}}); !errors.Is(err, domainerrs.ErrConflict) {
		t.Fatalf("new assistant turn accepted soft-deleted attachment snapshot: %v", err)
	}
	activePurgeImpact, err := service.GetArtifactImpact(ctx, owner, assistantInput.Ref, "PURGE")
	if err != nil || activePurgeImpact.Permitted || activePurgeImpact.AttachmentCount < 1 ||
		activePurgeImpact.ActiveRuntimeCount != 1 || activePurgeImpact.ActiveRunsTruncated ||
		len(activePurgeImpact.ActiveRuns) != 1 || activePurgeImpact.ActiveRuns[0].RunRef != queuedRunRef ||
		!contains(activePurgeImpact.Blockers, "ACTIVE_RUN_USES_ARTIFACT") ||
		contains(activePurgeImpact.Blockers, "ARTIFACT_HAS_IMMUTABLE_ATTACHMENTS") {
		t.Fatalf("active assistant input purge impact: impact=%#v err=%v", activePurgeImpact, err)
	}
	if _, err := service.PurgeArtifact(ctx, owner,
		value.Mutation{IdempotencyKey: "assistant-artifact-purge-active-1", ExpectedVersion: &deletedInput.Artifact.Version},
		assistantInput.Ref, activePurgeImpact.Digest); !errors.Is(err, domainerrs.ErrConflict) {
		t.Fatalf("purge active assistant input returned %v", err)
	}
	claimed, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "assistant-claim-after-soft-delete-1"}, Payload: command.LeaseInput{WorkloadInstance: "runtime-test", Limit: 1}})
	if err != nil || len(claimed.RuntimeItems) != 1 {
		t.Fatalf("claim assistant execution after input soft delete: claims=%d err=%v", len(claimed.RuntimeItems), err)
	}
	lease := claimed.RuntimeItems[0]
	if stringMap(lease, "projectRef") != projectRef {
		t.Fatalf("assistant runtime lost project binding: got=%q want=%q", stringMap(lease, "projectRef"), projectRef)
	}
	projectCreator := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		CallerWorkload: "control-api-gateway", Operation: "platform.command.projects.create",
	}, "control-api-gateway")
	searchProject, err := service.Execute(ctx, command.Command{Kind: command.CreateProject, Principal: projectCreator,
		Mutation: value.Mutation{IdempotencyKey: "assistant-resource-search-project"},
		Payload:  command.ProjectInput{Name: "Assistant resource search project", Language: "en"}})
	if err != nil || searchProject.Project == nil {
		t.Fatalf("create owner-visible search project: project=%#v err=%v", searchProject.Project, err)
	}
	searchLeaseRef, searchFence, searchGeneration := stringMap(lease, "leaseRef"), stringMap(lease, "fence"), lease["generation"].(int64)
	results, truncated, err := service.SearchAssistantResources(ctx, searchReader, searchLeaseRef, searchFence, searchGeneration, searchProject.Project.Name)
	if err != nil || truncated {
		t.Fatalf("search owner-visible project through assistant lease: results=%#v truncated=%v err=%v", results, truncated, err)
	}
	foundProject := false
	for _, result := range results {
		if result.Kind == "PROJECT" && result.Ref == searchProject.Project.Ref && result.ProjectRef == searchProject.Project.Ref {
			foundProject = true
		}
	}
	if !foundProject {
		t.Fatalf("assistant search omitted owner-visible project: %#v", results)
	}
	searchConnection, err := service.Execute(ctx, command.Command{Kind: command.CreateConnection, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "assistant-resource-search-connection"},
		Payload: command.ConnectionInput{DefinitionKey: "synthetic", Name: "Assistant search integration connection",
			PublicConfiguration: map[string]any{"journal": "assistant-search"}}})
	if err != nil || searchConnection.Connection == nil {
		t.Fatalf("create searchable integration connection: connection=%#v err=%v", searchConnection.Connection, err)
	}
	connectionResults, _, err := service.SearchAssistantResources(ctx, searchReader, searchLeaseRef, searchFence, searchGeneration, searchConnection.Connection.Name)
	if err != nil || len(connectionResults) != 1 || connectionResults[0].Kind != "INTEGRATION" ||
		connectionResults[0].Ref != searchConnection.Connection.Ref || connectionResults[0].ProjectRef != "" {
		t.Fatalf("assistant search lost organization-scoped integration: results=%#v err=%v", connectionResults, err)
	}
	definitions, nextDefinition, err := service.ListAssistantIntegrationDefinitions(ctx, searchReader, searchLeaseRef, searchFence, searchGeneration, "https-json", 0)
	if err != nil || nextDefinition != 0 || len(definitions) != 1 || definitions[0].Key != "https-json" ||
		definitions[0].CredentialSecretKey != "token" || len(definitions[0].ConfigurationFields) != 2 {
		t.Fatalf("assistant integration catalog lost verified public schema: count=%d next=%d err=%v", len(definitions), nextDefinition, err)
	}
	if _, _, err := service.ListAssistantIntegrationDefinitions(ctx, searchReader, searchLeaseRef, "wrong-fence", searchGeneration, "https-json", 0); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("assistant integration catalog accepted wrong fence: %v", err)
	}
	if _, _, err := service.ListAssistantIntegrationDefinitions(ctx, runtimeReader, searchLeaseRef, searchFence, searchGeneration, "https-json", 0); !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("assistant integration catalog accepted another runtime permission: %v", err)
	}
	if _, _, err := service.SearchAssistantResources(ctx, searchReader, searchLeaseRef, "wrong-fence", searchGeneration, searchProject.Project.Name); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("assistant search accepted wrong fence: %v", err)
	}
	if _, _, err := service.SearchAssistantResources(ctx, searchReader, searchLeaseRef, searchFence, searchGeneration+1, searchProject.Project.Name); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("assistant search accepted wrong generation: %v", err)
	}
	if _, _, err := service.SearchAssistantResources(ctx, runtimeReader, searchLeaseRef, searchFence, searchGeneration, searchProject.Project.Name); !errors.Is(err, domainerrs.ErrForbidden) {
		t.Fatalf("assistant search accepted another runtime permission: %v", err)
	}
	artifactCatalog, ok := lease["artifacts"].([]map[string]any)
	if !ok || len(artifactCatalog) != 1 || stringMap(artifactCatalog[0], "ref") != assistantInput.Ref {
		t.Fatalf("assistant runtime lost soft-deleted organization attachment snapshot: %#v", lease["artifacts"])
	}
	runtimeInput, err := service.ReadExecutionArtifact(ctx, runtimeReader, stringMap(lease, "leaseRef"), stringMap(lease, "fence"), lease["generation"].(int64), assistantInput.Ref)
	if err != nil {
		t.Fatalf("read soft-deleted artifact from existing runtime snapshot: %v", err)
	}
	runtimeInputBody, readErr := io.ReadAll(runtimeInput.Reader)
	closeErr := runtimeInput.Reader.Close()
	if readErr != nil || closeErr != nil || string(runtimeInputBody) != assistantInputBody {
		t.Fatalf("read assistant snapshot body=%q read_err=%v close_err=%v", string(runtimeInputBody), readErr, closeErr)
	}
	planResult, err := service.Execute(ctx, command.Command{Kind: command.ProposeAssistantPlan, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "assistant-plan-1"}, Payload: command.ProposeAssistantPlanInput{
			LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: lease["generation"].(int64),
			Summary: "Create project Sales", Operations: []entity.AssistantPlanOperation{{Key: "operation-001", Type: "CREATE_PROJECT", Action: "CREATE",
				Title: "Sales", Summary: "Create sales project", Target: entity.AssistantPlanTarget{Kind: "PROJECT", Name: "Sales"},
				Parameters: map[string]any{"name": "Sales", "purpose": "Qualify and convert leads", "language": "en"},
				Before:     map[string]any{}, After: map[string]any{"name": "Sales", "purpose": "Qualify and convert leads", "language": "en"}, Selected: true}},
		}})
	if err != nil || planResult.Plan == nil || planResult.Plan.State != "DRAFT" {
		t.Fatalf("propose assistant plan: result=%#v err=%v", planResult.Plan, err)
	}
	planVersion := planResult.Plan.Version
	editedPlan, err := service.Execute(ctx, command.Command{Kind: command.UpdateAssistantPlan, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "assistant-plan-edit-1", ExpectedVersion: &planVersion},
		Payload: command.AssistantPlanDraftInput{PlanRef: planResult.Plan.Ref, Summary: "Create project Sales after review",
			Operations: planResult.Plan.Operations}})
	if err != nil || editedPlan.Plan == nil || editedPlan.Plan.State != "DRAFT" || editedPlan.Plan.Revision != 2 {
		t.Fatalf("edit assistant plan exact revision: plan=%#v err=%v", editedPlan.Plan, err)
	}
	planResult.Plan = editedPlan.Plan
	toolCall, err := service.Execute(ctx, command.Command{Kind: command.RecordRunToolCall, Principal: toolWorker,
		Mutation: value.Mutation{IdempotencyKey: "assistant-tool-call-1"}, Payload: command.RunToolCallInput{
			LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: lease["generation"].(int64),
			CallRef: "tcl_assistant_plan_001", Tool: "propose_configuration_plan",
			CapabilityRef: "platform.configuration.plan", State: "SUCCEEDED", Revision: 2, SafeResult: "propose_configuration_plan:completed",
			SafeParameters: map[string]any{"operation_count": 1},
		}})
	if err != nil || toolCall.Event == nil || toolCall.Event.ToolCall == nil ||
		toolCall.Event.ToolCall.Tool != "propose_configuration_plan" || toolCall.Event.ToolCall.State != "SUCCEEDED" {
		t.Fatalf("record assistant tool call: event=%#v err=%v", toolCall.Event, err)
	}
	var outboxTool string
	if err := repository.pool.QueryRow(ctx, bootstrapComponentToolCallOutboxReadbackQuery, toolCall.Event.Ref).Scan(&outboxTool); err != nil || outboxTool != "propose_configuration_plan" {
		t.Fatalf("read assistant tool call outbox projection: tool=%q err=%v", outboxTool, err)
	}
	assistantOutputBody := []byte("Assistant result\n")
	assistantOutputDigest := sha256.Sum256(assistantOutputBody)
	completed, err := service.Execute(ctx, command.Command{Kind: command.CompleteExecution, Principal: worker,
		Mutation: value.Mutation{IdempotencyKey: "assistant-complete-1"}, Payload: withCompletionFiles(command.CompleteExecutionInput{NativeSession: nativeCheckpointForClaimFixture(lease),
			LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: lease["generation"].(int64),
			Success: true, ResultSummary: "The configuration plan is ready for review."}, []completionFileFixture{{
			FileName: "assistant-result.txt", MediaType: "text/plain", SHA256: hex.EncodeToString(assistantOutputDigest[:]),
			SizeBytes: int64(len(assistantOutputBody)), Content: assistantOutputBody,
		}})})
	if err != nil || completed.Run == nil || completed.Run.State != "SUCCEEDED" || len(completed.CreatedRefs) != 1 {
		t.Fatalf("complete direct assistant execution: run=%#v err=%v", completed.Run, err)
	}
	if _, _, err := service.SearchAssistantResources(ctx, searchReader, searchLeaseRef, searchFence, searchGeneration, searchProject.Project.Name); !errors.Is(err, domainerrs.ErrNotFound) {
		t.Fatalf("assistant search accepted completed lease: %v", err)
	}
	conversations, _, err := service.ListAssistantConversations(ctx, owner, query.AssistantConversationFilter{Filter: query.Filter{Page: query.Page{Size: 100}}})
	if err != nil {
		t.Fatalf("list assistant conversations after completion: %v", err)
	}
	var completedConversation *entity.AssistantConversation
	for index := range conversations {
		if conversations[index].Ref == created.Conversation.Ref {
			completedConversation = &conversations[index]
			break
		}
	}
	if completedConversation == nil || completedConversation.Title != "Create a sales project" ||
		completedConversation.TitleSource != "SERVER_DEFAULT" || completedConversation.TitleRevision != 2 {
		t.Fatalf("assistant completion overwrote the meaningful user title: %#v", completedConversation)
	}
	purgeImpact, err := service.GetArtifactImpact(ctx, owner, assistantInput.Ref, "PURGE")
	if err != nil || !purgeImpact.Permitted || purgeImpact.AttachmentCount < 1 ||
		purgeImpact.ActiveRuntimeCount != int64(len(purgeImpact.ActiveRuns)) || purgeImpact.ActiveRunsTruncated ||
		len(purgeImpact.Blockers) != 0 {
		t.Fatalf("terminal assistant attachment purge impact: impact=%#v err=%v", purgeImpact, err)
	}
	purgedState, err := service.PurgeArtifact(ctx, owner,
		value.Mutation{IdempotencyKey: "assistant-artifact-purge-terminal-1", ExpectedVersion: &deletedInput.Artifact.Version},
		assistantInput.Ref, purgeImpact.Digest)
	if err != nil || purgedState != "PURGED" {
		t.Fatalf("purge terminal assistant attachment: state=%q err=%v", purgedState, err)
	}
	assistantOutput, err := service.DownloadArtifact(ctx, owner, completed.CreatedRefs[0], "DOWNLOAD")
	if err != nil {
		t.Fatalf("download organization-scoped assistant result: %v", err)
	}
	downloadedOutput, readErr := io.ReadAll(assistantOutput.Reader)
	closeErr = assistantOutput.Reader.Close()
	if readErr != nil || closeErr != nil || !bytes.Equal(downloadedOutput, assistantOutputBody) {
		t.Fatalf("read assistant result body=%q read_err=%v close_err=%v", string(downloadedOutput), readErr, closeErr)
	}
	expectedPlanVersion := planResult.Plan.Version
	validated, err := service.Execute(ctx, command.Command{Kind: command.ValidateAssistantPlan, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "assistant-validate-1", ExpectedVersion: &expectedPlanVersion},
		Payload:  command.AssistantPlanInput{PlanRef: planResult.Plan.Ref, Revision: planResult.Plan.Revision}})
	if err != nil || validated.Plan == nil || validated.Plan.State != "VALID" {
		t.Fatalf("validate assistant plan: result=%#v err=%v", validated.Plan, err)
	}
	expectedPlanVersion = validated.Plan.Version
	applied, err := service.Execute(ctx, command.Command{Kind: command.ApplyAssistantPlan, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "assistant-apply-1", ExpectedVersion: &expectedPlanVersion},
		Payload:  command.AssistantPlanInput{PlanRef: planResult.Plan.Ref, Revision: planResult.Plan.Revision}})
	if err != nil || applied.Plan == nil || applied.Plan.State != "APPLIED" || applied.PlanReceipt == nil || len(applied.CreatedRefs) != 1 {
		t.Fatalf("apply assistant plan: result=%#v refs=%v err=%v", applied.Plan, applied.CreatedRefs, err)
	}
	readback, _, err := service.ListAssistantConversations(ctx, owner, query.AssistantConversationFilter{Filter: query.Filter{Page: query.Page{Size: 100}}})
	if err != nil {
		t.Fatalf("list assistant conversations after plan application: %v", err)
	}
	var appliedReadback *entity.AssistantPlan
	for index := range readback {
		if readback[index].Ref == created.Conversation.Ref {
			appliedReadback = readback[index].LatestPlan
			break
		}
	}
	if appliedReadback == nil || appliedReadback.Receipt == nil ||
		appliedReadback.Receipt.Ref != applied.PlanReceipt.Ref ||
		appliedReadback.Receipt.PlanRevision != appliedReadback.Revision ||
		len(appliedReadback.Receipt.Operations) != 1 ||
		appliedReadback.Receipt.Operations[0].ResourceRef != applied.CreatedRefs[0] {
		t.Fatalf("assistant conversation lost exact applied receipt: plan=%#v", appliedReadback)
	}
}

// resolvedTestPrincipal enables OwnerClaim on a copy of the proof input when the supplied workload
// is control-api-gateway, resolves authority through the repository and fails the test on error.
// It builds a fixture Principal from the authoritative actor/organization, input operation,
// derived correlation, supplied workload and credential revision one. The injected owner-claim
// flag is fixture behavior, not a production bearer/signature or permission inferred from payload
// identity.
// resolvedTestPrincipal включает OwnerClaim в копии proof input, когда переданный workload равен
// control-api-gateway, разрешает authority через repository и завершает тест при ошибке. Строит
// тестовый Principal из авторитетных actor/organization, input operation, производной correlation,
// переданного workload и credential revision один. Добавленный owner-claim flag является
// поведением оснастки, а не production bearer/signature или полномочием, выведенным из identity
// payload.
func resolvedTestPrincipal(t *testing.T, ctx context.Context, repository *Repository, input platformrepo.ProofPrincipalInput, workload string) value.Principal {
	t.Helper()
	if workload == "control-api-gateway" {
		input.OwnerClaim = true
	}
	authority, err := repository.ResolveProofAuthority(ctx, input)
	if err != nil {
		t.Fatalf("resolve test proof authority: %v", err)
	}
	return value.Principal{ActorID: authority.ActorID, AuthorityTenant: authority.OrganizationID,
		Permission: input.Operation, CorrelationRef: input.Operation + "-component", CallerWorkload: workload, CredentialRevision: 1}
}

// assertBootstrapReadback reads the shared bootstrap aggregate and requires the initial fixture
// cardinalities: one organization, pending owner contract, ready system assistant, published core
// prompt, starting runtime, provider definition/account/first credential revision and completed
// installation, plus all ten expected capability keys and the exact current closed shipped catalog size of enabled optional integration definitions. Query
// errors or any count mismatch fail the test. Database READY/STARTING rows do not prove a running
// assistant or external provider readiness.
// assertBootstrapReadback читает общий bootstrap aggregate и требует начальные cardinalities
// оснастки: по одной organization, pending owner contract, ready system assistant, published core
// prompt, starting runtime, provider definition/account/first credential revision и completed
// installation, плюс все десять ожидаемых ключей возможностей и точный текущий размер закрытого shipped каталога включённых optional integration definitions.
// Ошибка запроса или несовпадение любого счётчика завершает тест. Строки READY/STARTING в БД не
// доказывают работу ассистента или готовность внешнего provider.
func assertBootstrapReadback(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	shipped, err := integrationpackage.LoadShipped()
	if err != nil {
		t.Fatal("load exact shipped bootstrap catalog", err)
	}
	var organizationCount, ownerContractCount, systemAssistantCount, corePromptCount int
	var assistantRuntimeCount, integrationDefinitionCount int
	var capabilityKeys []string
	expectedKeys := []string{
		"platform.agent.manage", "platform.artifact.manage", "platform.gate.request", "platform.gate.resolve",
		"platform.integration.grant", "platform.project.manage", "platform.run.delegate", "platform.run.launch",
		"platform.schedule.manage", "platform.stt.use",
	}
	var providerDefinitionCount, providerAccountCount, providerCredentialRevisionCount, completedBootstrapCount int
	if err := pool.QueryRow(ctx, bootstrapComponentReadbackQuery).Scan(
		&organizationCount, &ownerContractCount, &systemAssistantCount, &corePromptCount,
		&assistantRuntimeCount, &capabilityKeys, &integrationDefinitionCount,
		&providerDefinitionCount, &providerAccountCount, &providerCredentialRevisionCount,
		&completedBootstrapCount,
	); err != nil {
		t.Fatalf("read bootstrap state: %v", err)
	}
	if organizationCount != 1 || ownerContractCount != 1 || systemAssistantCount != 1 ||
		corePromptCount != 1 || assistantRuntimeCount != 1 || !reflect.DeepEqual(capabilityKeys, expectedKeys) ||
		integrationDefinitionCount != len(shipped) || providerDefinitionCount != 1 || providerAccountCount != 1 ||
		providerCredentialRevisionCount != 1 || completedBootstrapCount != 1 {
		t.Fatalf("unexpected bootstrap state: organization=%d owner_contract=%d assistant=%d core_prompt=%d runtime=%d capabilities=%v integrations=%d provider_definitions=%d provider_accounts=%d provider_credentials=%d completed=%d",
			organizationCount, ownerContractCount, systemAssistantCount, corePromptCount,
			assistantRuntimeCount, capabilityKeys, integrationDefinitionCount, providerDefinitionCount,
			providerAccountCount, providerCredentialRevisionCount, completedBootstrapCount)
	}
}
