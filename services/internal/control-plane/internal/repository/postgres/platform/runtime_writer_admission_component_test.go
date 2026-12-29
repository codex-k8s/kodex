package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth/transportprofile"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestRuntimePreparedWriterAdmissionComponent proves the claim-to-credential handoff against the
// real owner and a disposable database, including a physically prepared workspace binding.
// TestRuntimePreparedWriterAdmissionComponent проверяет передачу аренды брокеру в настоящем
// владельце на одноразовой базе, включая привязку подготовленного рабочего каталога.
func TestRuntimePreparedWriterAdmissionComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, service, owner, worker, err := newRunComponentFixture(t, ctx, pool, true)
	if err != nil {
		t.Fatal(err)
	}
	reportReadyUsingWorkerFixture(t, ctx, service, owner, worker)
	images := repository.roleImages
	images.RoleRuntimeContractRevision = runtimecontract.WorkspaceStorageRuntimeContractRevision
	images.WorkspaceStorageProfile = runtimecontract.WorkspaceStorageProfile
	if err := repository.ConfigureRoleImages(images); err != nil {
		t.Fatal("configure the prepared workspace ABI", err)
	}
	execute := func(kind command.Kind, actor value.Principal, key string, payload any) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: actor,
			Mutation: value.Mutation{IdempotencyKey: "prepared-writer-" + key}, Payload: payload})
		if err != nil {
			t.Fatalf("execute fixture %s: %v", key, err)
		}
		return result
	}
	project := execute(command.CreateProject, owner, "project", command.ProjectInput{Name: "Prepared writer custody", Language: "en"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "prepared-writer-agent", "Prepared employee")
	granted, err := service.Execute(ctx, command.Command{Kind: command.ChangeAgentCapability, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "prepared-agent-artifact", ExpectedVersion: &agent.Version},
		Payload:  command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: runtimecontract.ArtifactCapability, Enabled: true}})
	if err != nil || granted.Agent == nil {
		t.Fatal("grant managed workspace capability", err)
	}
	run := execute(command.LaunchRun, owner, "launch", command.LaunchRunInput{ProjectRef: project.Ref,
		Task: "Write a synthetic result.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}).Run
	const workerInstance = "prepared-writer-component"
	prepareWorkspaceComponentVolume(t, ctx, repository, service, worker, workerInstance, run.Ref, execute)
	retained := exercisePreparedWriterProjection(t, ctx, pool, repository, service, worker, workerInstance, run.Ref, run.SessionRef, "EMPTY")
	var ignoredExpiry time.Time
	leaseRef := stringMap(retained, "leaseRef")
	if err := pool.QueryRow(ctx, queryAssistantCurrentConfigurationExpire, leaseRef).Scan(&ignoredExpiry); err != nil {
		t.Fatal("expire fixture after admission", err)
	}
	if later := execute(command.ClaimExecution, worker, "after-admitted-expiry", command.LeaseInput{
		WorkloadInstance: workerInstance, Limit: 1, ImagePreparationSupported: true,
	}); len(later.RuntimeItems) != 0 || later.ImagePreparation != nil {
		t.Fatal("expiry permitted another writer without a positive stop witness")
	}
	var state, phase string
	var nativeRetained, workspaceRetained bool
	if err := pool.QueryRow(ctx, `SELECT l.state, l.writer_admission, n.native_writer_lease_ref=l.ref,
		w.writer_lease_id=l.id AND w.state='WRITER_PENDING'
		FROM control_plane.runtime_leases l JOIN control_plane.runtime_revisions r ON r.id=l.runtime_revision_id
		JOIN control_plane.session_storage n ON n.session_id=r.session_id AND n.organization_id=r.organization_id
		JOIN control_plane.session_workspace_storage w ON w.session_id=r.session_id AND w.organization_id=r.organization_id
		WHERE l.ref=$1`, leaseRef).Scan(&state, &phase, &nativeRetained, &workspaceRetained); err != nil || state != "EXPIRED" ||
		phase != "ADMITTED" || !nativeRetained || !workspaceRetained {
		t.Fatal("expiry erased prior credential admission or writer custody", err)
	}
}

// exercisePreparedWriterProjection verifies that expiry before metadata issuance leaves all custody
// available, while a later admitted lease cannot be reclaimed without a stop or checkpoint witness.
// exercisePreparedWriterProjection проверяет доступность хранилищ после срока до выдачи метаданных
// и удержание допущенного писателя до отдельного доказательства остановки либо снимка.
func exercisePreparedWriterProjection(t *testing.T, ctx context.Context, pool *pgxpool.Pool, repository *Repository, service *platformservice.Service,
	worker value.Principal, instance, runRef, sessionRef, initialWorkspaceState string,
) map[string]any {
	t.Helper()
	trusted, broker, handoff := preparedWriterHandoff(t, ctx, repository, service, worker, instance, runRef, sessionRef)
	read := func(ref string) (state, phase, writer, workspaceState, workspaceWriter, checkpoint string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT l.state,COALESCE(l.writer_admission,''),COALESCE(n.native_writer_lease_ref,''),
			COALESCE(w.state,''),COALESCE(w.writer_lease_id::text,''),COALESCE(n.native_checkpoint::text,'')
			FROM control_plane.runtime_leases l JOIN control_plane.runtime_revisions r ON r.id=l.runtime_revision_id
			LEFT JOIN control_plane.session_storage n ON n.session_id=r.session_id AND n.organization_id=r.organization_id
			LEFT JOIN control_plane.session_workspace_storage w ON w.session_id=r.session_id AND w.organization_id=r.organization_id
			WHERE l.ref=$1`, ref).Scan(&state, &phase, &writer, &workspaceState, &workspaceWriter, &checkpoint); err != nil {
			t.Fatal("read isolated admission state", err)
		}
		return
	}
	type noticeReadback struct {
		count                           int
		previousRef, currentRef, digest string
	}
	readNotice := func(lease string) noticeReadback {
		t.Helper()
		var notice noticeReadback
		if err := pool.QueryRow(ctx, `SELECT count(n.id),COALESCE(max(previous.ref),''),COALESCE(max(current.ref),''),
			COALESCE(max(n.materialization_digest),'')
			FROM control_plane.runtime_leases l JOIN control_plane.runtime_revisions r ON r.id=l.runtime_revision_id
			LEFT JOIN control_plane.session_continuation_notices n ON n.organization_id=r.organization_id
				AND n.session_id=r.session_id AND n.turn_id=r.turn_id AND n.node_id=r.node_id AND n.attempt=r.attempt
			LEFT JOIN control_plane.runtime_revisions previous ON previous.id=n.previous_runtime_revision_id
			LEFT JOIN control_plane.runtime_revisions current ON current.id=n.current_runtime_revision_id
			WHERE l.ref=$1`, lease).Scan(&notice.count, &notice.previousRef, &notice.currentRef, &notice.digest); err != nil {
			t.Fatal("read isolated continuation notice identity", err)
		}
		return notice
	}
	first := handoff(1)
	firstInput := preparedWriterProjectionInput(first, instance)
	state, phase, writer, workspaceState, workspaceWriter, checkpoint := read(firstInput.LeaseRef)
	if state != "CLAIMED" || phase != "PENDING" || writer != "" || workspaceState != initialWorkspaceState || workspaceWriter != "" {
		t.Fatal("prepared claim acquired a writer before credential resolution")
	}
	if notice := readNotice(firstInput.LeaseRef); notice.count != 0 {
		t.Fatal("pending preparation consumed the immutable continuation notice index")
	}
	testClaimedRuntimeMaterializationProof(t, ctx, repository, first, instance, true)
	assertPreparedWriterValidationUnavailable(t, ctx, trusted, broker, firstInput)
	foreign := firstInput
	foreign.Fence += "-different"
	if _, err := trusted.ResolveRuntimeCredentialProjection(ctx, broker, foreign); !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("foreign fence did not fail before admission", err)
	}
	if _, err := trusted.ResolveRuntimeCredentialProjection(ctx, worker, firstInput); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("runtime controller acquired broker-only credential admission", err)
	}
	t.Run("expiry_wins_while_broker_waits_for_owner_lock", func(t *testing.T) {
		testPreparedWriterExpiryRace(t, ctx, pool, trusted, broker, firstInput)
	})
	if t.Failed() {
		t.FailNow()
	}
	second := handoff(2)
	secondInput := preparedWriterProjectionInput(second, instance)
	if firstInput.LeaseRef == secondInput.LeaseRef || firstInput.RuntimeRevisionDigest == secondInput.RuntimeRevisionDigest || firstInput.Generation >= secondInput.Generation {
		t.Fatal("pre-credential expiry did not issue fresh execution authority")
	}
	state, phase, writer, workspaceState, workspaceWriter, prior := read(firstInput.LeaseRef)
	if state != "EXPIRED" || phase != "PENDING" || writer != "" || workspaceState != initialWorkspaceState || workspaceWriter != "" || prior != checkpoint {
		t.Fatal("expired pending admission changed original storage state")
	}
	if _, err := trusted.ResolveRuntimeCredentialProjection(ctx, broker, firstInput); !errors.Is(err, errs.ErrNotFound) {
		t.Fatal("expired predecessor supplied credential bindings", err)
	}
	if notice := readNotice(secondInput.LeaseRef); notice.count != 0 {
		t.Fatal("fresh pending preparation published its continuation notice before admission")
	}
	projection, err := trusted.ResolveRuntimeCredentialProjection(ctx, broker, secondInput)
	if err != nil || projection.ProviderCredential.AccountRef == "" {
		t.Fatal("resolve exact prepared lease", err)
	}
	state, phase, writer, workspaceState, workspaceWriter, retained := read(secondInput.LeaseRef)
	if state != "CLAIMED" || phase != "ADMITTED" || writer != secondInput.LeaseRef || retained != checkpoint ||
		(initialWorkspaceState != "" && (workspaceState != "WRITER_PENDING" || workspaceWriter == "")) {
		t.Fatal("credential descriptor escaped before exact writers were committed")
	}
	notice := readNotice(secondInput.LeaseRef)
	if checkpoint != "" && (notice.count != 1 || notice.currentRef != secondInput.RuntimeRevisionRef ||
		notice.previousRef == "" || notice.previousRef == firstInput.RuntimeRevisionRef || notice.digest != stringMap(second, "continuationNoticeDigest")) {
		t.Fatal("credential resolve did not commit exactly one notice against the admitted predecessor")
	}
	replay, err := trusted.ResolveRuntimeCredentialProjection(ctx, broker, secondInput)
	if err != nil || !sameProviderBinding(replay.ProviderCredential, projection.ProviderCredential) || readNotice(secondInput.LeaseRef) != notice {
		t.Fatal("credential admission replay rewrote the frozen continuation notice or binding", err)
	}
	validator := broker
	validator.Permission = "platform.credential-projections.runtime.validate"
	readback := secondInput
	readback.Fence, readback.Authority = "", projection.Authority
	readback.ProviderCredential, readback.RuntimeSecrets = projection.ProviderCredential, projection.RuntimeSecrets
	if valid, err := trusted.ValidateRuntimeCredentialProjection(ctx, validator, readback); err != nil || !valid {
		t.Fatal("credential recovery could not validate the actual admitted projection", err)
	}
	return second
}

// preparedWriterProjectionInput uses only the exact existing cold-runtime broker contract.
// preparedWriterProjectionInput использует точный действующий контракт брокера для холодного запуска.
func preparedWriterProjectionInput(item map[string]any, instance string) platformrepo.RuntimeCredentialProjectionInput {
	return platformrepo.RuntimeCredentialProjectionInput{Authority: platformrepo.CredentialProjectionAuthority{RPCProfile: transportprofile.TrustedCluster,
		CallerWorkloadID: "runtime-controller", CallerFullMethod: runtimeProjectionMethod}, WorkloadInstance: instance,
		LeaseRef: stringMap(item, "leaseRef"), Fence: stringMap(item, "fence"), Generation: runtimeRevisionMapInt64(item, "generation"),
		RuntimeRevisionRef: stringMap(item, "runtimeRevisionRef"), RuntimeRevisionDigest: stringMap(item, "revisionDigest"),
		SessionRef: stringMap(item, "sessionRef"), TurnRef: stringMap(item, "turnRef"),
		Attempt: int32(runtimeRevisionMapInt64(item, "attempt")), InputDigest: stringMap(item, "inputDigest")}
}

// preparedWriterLockTrace observes the actual authorization query start without keeping any SQL arguments.
// preparedWriterLockTrace отмечает начало запроса допуска без сохранения его параметров.
type preparedWriterLockTrace struct{ started chan struct{} }

// TraceQueryStart identifies the point after broker eligibility and before the owner can acquire the lease.
// TraceQueryStart отмечает прохождение eligibility брокера перед захватом аренды владельцем.
func (trace preparedWriterLockTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if data.SQL == runtimeWriterAdmissionLockSQL {
		select {
		case trace.started <- struct{}{}:
		default:
		}
	}
	return ctx
}

// TraceQueryEnd intentionally retains no scope or credential information from the observed transaction.
// TraceQueryEnd оставляет сведения об области полномочий и реквизитах вне трассировки.
func (preparedWriterLockTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// testPreparedWriterExpiryRace commits expiry while the broker reads the previous live MVCC view.
// testPreparedWriterExpiryRace фиксирует истечение срока, пока брокер читает прежний действующий снимок MVCC.
func testPreparedWriterExpiryRace(t *testing.T, parent context.Context, pool *pgxpool.Pool, trusted Repository, broker value.Principal,
	input platformrepo.RuntimeCredentialProjectionInput,
) {
	t.Helper()
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	clockWriter, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal("lock fixture lease for expiry", err)
	}
	defer func() { _ = clockWriter.Rollback(ctx) }()
	var ignoredExpiry time.Time
	if err := clockWriter.QueryRow(ctx, queryAssistantCurrentConfigurationExpire, input.LeaseRef).Scan(&ignoredExpiry); err != nil {
		t.Fatal("stage fixture expiry before credential admission", err)
	}
	trace := preparedWriterLockTrace{started: make(chan struct{}, 1)}
	config := pool.Config()
	config.ConnConfig.Tracer = trace
	resolverPool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal("prepare isolated broker credentials connection", err)
	}
	defer resolverPool.Close()
	trusted.pool = resolverPool
	type response struct {
		binding string
		err     error
	}
	result := make(chan response, 1)
	go func() {
		projection, err := trusted.ResolveRuntimeCredentialProjection(ctx, broker, input)
		result <- response{binding: projection.ProviderCredential.AccountRef, err: err}
	}()
	select {
	case <-trace.started:
	case premature := <-result:
		t.Fatal("credential resolve exited before waiting for exact owner lock", premature.err)
	case <-ctx.Done():
		t.Fatal("credential resolve never waited for exact owner lock", ctx.Err())
	}
	if err := clockWriter.Commit(ctx); err != nil {
		t.Fatal("commit fixture expiry race", err)
	}
	select {
	case checked := <-result:
		if !errors.Is(checked.err, errs.ErrNotFound) || checked.binding != "" {
			t.Fatal("expired lease obtained a credential or skipped owner reauthorization", checked.err)
		}
	case <-ctx.Done():
		t.Fatal("credential resolve did not finish after fixture expiry", ctx.Err())
	}
}

// assertPreparedWriterValidationUnavailable supplies exact owner-derived readback pins without
// running a credential resolve, and checks that validation grants no pending execution access.
// assertPreparedWriterValidationUnavailable получает точные привязки чтения от владельца без
// вызова выдачи реквизитов и проверяет отказ допуска ожидающей попытки при Validate.
func assertPreparedWriterValidationUnavailable(t *testing.T, ctx context.Context, trusted Repository, broker value.Principal,
	input platformrepo.RuntimeCredentialProjectionInput,
) {
	t.Helper()
	current, err := trusted.resolveScope(ctx, broker)
	if err != nil {
		t.Fatal("resolve broker fixture scope", err)
	}
	tx, err := trusted.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal("read fixture metadata", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	authority, err := trusted.resolveTrustedProjectionAuthority(ctx, tx, current.organizationID, input)
	if err != nil {
		t.Fatal("derive exact readback authority", err)
	}
	var rawSecrets []byte
	var expiry time.Time
	var admission string
	if err := scanProviderCredentialProjection(tx.QueryRow(ctx, queryCredentialProjectionResolveRuntime, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "actor_id": authority.ActorID, "project_id": authority.ProjectID,
		"lease_ref": input.LeaseRef, "system_assistant": false, "workload_instance": input.WorkloadInstance, "generation": input.Generation,
		"fence": input.Fence, "runtime_revision_ref": input.RuntimeRevisionRef, "runtime_revision_digest": input.RuntimeRevisionDigest,
		"attempt": input.Attempt, "input_digest": input.InputDigest, "session_ref": input.SessionRef, "turn_ref": input.TurnRef,
	}), &input.ProviderCredential, &rawSecrets, &expiry, &admission); err != nil || admission != "PENDING" {
		t.Fatal("read only the exact pending fixture pins", err)
	}
	var secrets []runtimecontract.RuntimeSecretProjection
	if err := json.Unmarshal(rawSecrets, &secrets); err != nil || len(secrets) != 0 {
		t.Fatal("pending fixture unexpectedly requires runtime secrets", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal("close read-only fixture query", err)
	}
	input.Fence, input.Authority = "", authority
	broker.Permission = "platform.credential-projections.runtime.validate"
	if valid, err := trusted.ValidateRuntimeCredentialProjection(ctx, broker, input); err != nil || valid {
		t.Fatal("pending lease was accepted by credential validation", err)
	}
}

// preparedWriterHandoff obtains a real pending lease for the requested run and a broker principal
// for the separate admission call. The preparation observation is synthetic and contains no credentials.
// preparedWriterHandoff получает настоящую ожидающую аренду запуска и субъекта брокера для
// отдельного допуска. Наблюдение подготовки синтетическое и не содержит учётных данных.
func preparedWriterHandoff(t *testing.T, ctx context.Context, repository *Repository, service *platformservice.Service,
	worker value.Principal, instance, runRef, sessionRef string,
) (Repository, value.Principal, func(int) map[string]any) {
	t.Helper()
	trusted := *repository
	if err := trusted.ConfigureRPCProfile(transportprofile.TrustedCluster); err != nil {
		t.Fatal(err)
	}
	broker := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{ExternalActorID: "kodex-system-subject",
		ExternalTenantID: "kodex-installation", CallerWorkload: "secret-broker", Operation: "platform.credential-projections.runtime.resolve"}, "secret-broker")
	broker, err := repository.ResolvePrincipal(ctx, broker)
	if err != nil {
		t.Fatal(err)
	}
	claim := func(key string, lease command.LeaseInput) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
			Mutation: value.Mutation{IdempotencyKey: "prepared-writer-claim-" + runRef + key}, Payload: lease})
		if err != nil {
			t.Fatalf("claim %s: %v", key, err)
		}
		return result
	}
	request := command.LeaseInput{WorkloadInstance: instance, Limit: 1, ImagePreparationSupported: true}
	handoff := func(index int) map[string]any {
		t.Helper()
		offer := claim(fmt.Sprintf("-offer-%d", index), request)
		if offer.ImagePreparation == nil || offer.ImagePreparation.RunRef != runRef || len(offer.RuntimeItems) != 0 {
			t.Fatal("owner did not offer the exact image preparation")
		}
		work := offer.ImagePreparation
		report := request
		report.PreviousImagePreparationRef, report.ImagePreparationFence = work.TaskRef, offer.ImagePreparationFence
		report.ImagePreparation = &runtimecontract.RuntimeImagePreparationObservation{RuntimeImagePreparationReceipt: runtimecontract.RuntimeImagePreparationReceipt{
			TaskRef: work.TaskRef, TaskAttempt: work.TaskAttempt, InputDigest: work.InputDigest, ObservedAtUnix: time.Now().Unix(),
			PodUID: "30000000-0000-4000-8000-000000000001", NodeUID: "30000000-0000-4000-8000-000000000002",
			NodeName: "prepared.fixture.invalid", RoleImage: work.RoleImage, RelayImage: work.RelayImage,
		}}
		result := claim(fmt.Sprintf("-handoff-%d", index), report)
		if len(result.RuntimeItems) != 1 || stringMap(result.RuntimeItems[0], "sessionRef") != sessionRef {
			t.Fatal("owner did not hand off one exact execution")
		}
		return result.RuntimeItems[0]
	}
	return trusted, broker, handoff
}
