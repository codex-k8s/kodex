package platform

import (
	"context"
	_ "embed"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	serviceplatform "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5/pgxpool"
)

// expireImagePreparationFixtureClaim releases only the reporter for a disposable database restart scenario.
// expireImagePreparationFixtureClaim завершает только срок отчёта в сценарии рестарта одноразовой базы.
//
//go:embed testdata/sql/runtime_image_preparation_expire_claim.sql
var expireImagePreparationFixtureClaim string

// expireImagePreparationFixtureBudget moves an exact disposable preparation beyond its deadline.
// expireImagePreparationFixtureBudget переводит точную подготовку одноразовой базы за пределы её срока.
//
//go:embed testdata/sql/runtime_image_preparation_expire_budget.sql
var expireImagePreparationFixtureBudget string

// pauseImagePreparationFixtureTime places a suspended fixture in the past with a known active time remaining.
// pauseImagePreparationFixtureTime переносит остановленную тестовую подготовку в прошлое с известным остатком времени.
//
//go:embed testdata/sql/runtime_image_preparation_pause_time.sql
var pauseImagePreparationFixtureTime string

// queryImagePreparationPurgeReadback compares the state and digest of an exact preparation in an isolated database.
// queryImagePreparationPurgeReadback сверяет состояние и отпечаток точной подготовки в одноразовой базе.
//
//go:embed testdata/sql/runtime_image_preparation_purge_readback.sql
var queryImagePreparationPurgeReadback string

// lockWorkMessagePreparationFixture holds the same exact message row as an in-progress cancellation.
// lockWorkMessagePreparationFixture блокирует ту же строку сообщения, что и незавершённая отмена.
//
//go:embed testdata/sql/work_message_lock_fixture.sql
var lockWorkMessagePreparationFixture string

// TestRuntimeImagePreparationWorkMessageComponent proves bounded retries and one terminal receipt for a delivery never issued to OpenCode.
// TestRuntimeImagePreparationWorkMessageComponent проверяет ограниченные повторы и единственный итог для доставки, не выданной OpenCode.
func TestRuntimeImagePreparationWorkMessageComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	_, service, owner, worker, err := newRunComponentFixture(t, ctx, pool, true)
	if err != nil {
		t.Fatal(err)
	}
	reportReadyUsingWorkerFixture(t, ctx, service, owner, worker)
	execute := func(kind command.Kind, actor value.Principal, key string, payload any) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: actor,
			Mutation: value.Mutation{IdempotencyKey: "image-work-message-" + key}, Payload: payload})
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		return result
	}
	project := execute(command.CreateProject, owner, "project", command.ProjectInput{Name: "Synthetic preparation delivery", Language: "en"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "preparation-delivery-agent", "Synthetic employee")
	root := execute(command.LaunchRun, owner, "launch", command.LaunchRunInput{ProjectRef: project.Ref,
		Task: "Initial conversation", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}).Run
	lease := claimComponentExecution(t, ctx, service, worker, root.Ref, "image-work-message-initial")
	completeClaimedExecution(t, ctx, service, worker, lease, "image-work-message-initial-done", false)
	intent := platformrepo.WorkMessageInput{RunRef: root.Ref, Mode: "STEER", Text: "Continue with retained context.", SessionRefs: []string{root.SessionRef}}
	mutation := value.Mutation{IdempotencyKey: "image-work-message-send"}
	accepted, err := service.SendWorkMessage(ctx, owner, mutation, intent)
	if err != nil || len(accepted.Recipients) != 1 || accepted.Recipients[0].State != "ACCEPTED" {
		t.Fatalf("expected one accepted continuation: %v", err)
	}
	read := func(state, reason string, version int64) {
		t.Helper()
		rows, err := service.ListWorkMessages(ctx, owner, query.Filter{ResourceRef: root.Ref, AfterSequence: accepted.Sequence - 1, Limit: 1})
		if err != nil || len(rows) != 1 || rows[0].Ref != accepted.Ref || rows[0].Version != version || len(rows[0].Recipients) != 1 {
			t.Fatalf("load expected message version %d: %+v, %v", version, rows, err)
		}
		current := rows[0].Recipients[0]
		if current.SessionRef != accepted.Recipients[0].SessionRef || current.State != state || current.Reason != reason {
			t.Fatalf("unexpected recipient after preparation: %+v", current)
		}
	}
	request := command.LeaseInput{WorkloadInstance: "image-work-message-controller", Limit: 1, ImagePreparationSupported: true}
	prepared := execute(command.ClaimExecution, worker, "prepare", request)
	for attempt := 1; attempt <= 3; attempt++ {
		if prepared.ImagePreparation == nil || prepared.ImagePreparation.TaskAttempt != int32(attempt) || len(prepared.RuntimeItems) != 0 {
			t.Fatal("expected bounded preparation without any runtime lease", attempt)
		}
		read("ACCEPTED", "", accepted.Version)
		work := prepared.ImagePreparation
		request.PreviousImagePreparationRef, request.ImagePreparationFence = work.TaskRef, prepared.ImagePreparationFence
		request.ImagePreparation = &runtimecontract.RuntimeImagePreparationObservation{
			RuntimeImagePreparationReceipt: runtimecontract.RuntimeImagePreparationReceipt{
				TaskRef: work.TaskRef, TaskAttempt: work.TaskAttempt, InputDigest: work.InputDigest, ObservedAtUnix: time.Now().Unix(),
			},
			Failure: runtimecontract.RuntimeImagePreparationNodeChanged,
		}
		prepared = execute(command.ClaimExecution, worker, "replace-"+strconv.Itoa(attempt), request)
	}
	if prepared.ImagePreparation != nil || len(prepared.RuntimeItems) != 0 {
		t.Fatal("terminal preparation issued work or scheduled another attempt")
	}
	request.PreviousImagePreparationRef, request.ImagePreparationFence, request.ImagePreparation = "", "", nil
	locked, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = locked.Rollback(ctx) }()
	var lockedRef string
	if err := locked.QueryRow(ctx, lockWorkMessagePreparationFixture, accepted.Ref).Scan(&lockedRef); err != nil || lockedRef != accepted.Ref {
		t.Fatal("lock the exact message row", err)
	}
	contended := execute(command.ClaimExecution, worker, "sweep-with-concurrent-message", request)
	if contended.ImagePreparation != nil || len(contended.RuntimeItems) != 0 {
		t.Fatal("concurrent message mutation triggered a new execution")
	}
	read("ACCEPTED", "", accepted.Version)
	if err := locked.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	for attempt := 1; attempt <= 2; attempt++ {
		sweep := execute(command.ClaimExecution, worker, "sweep-"+strconv.Itoa(attempt), request)
		if sweep.ImagePreparation != nil || len(sweep.RuntimeItems) != 0 {
			t.Fatal("terminal delivery resurrected the failed continuation")
		}
		read("FAILED", "DELIVERY_UNAVAILABLE", accepted.Version+1)
	}
	replayed, err := service.SendWorkMessage(ctx, owner, mutation, intent)
	if err != nil || replayed.Ref != accepted.Ref || replayed.Sequence != accepted.Sequence || len(replayed.Recipients) != 1 || replayed.Recipients[0].SessionRef != accepted.Recipients[0].SessionRef {
		t.Fatal("replay changed message or recipient identity", err)
	}
}

// TestRuntimeImagePreparationComponent covers the queue, fences, handoff, expiry and project purge without external effects.
// TestRuntimeImagePreparationComponent проверяет очередь, барьеры, передачу, истечение срока и удаление проекта без внешних эффектов.
func TestRuntimeImagePreparationComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository, service, owner, worker, err := newRunComponentFixture(t, ctx, pool, true)
	if err != nil {
		t.Fatal(err)
	}
	reportReadyUsingWorkerFixture(t, ctx, service, owner, worker)
	execute := func(kind command.Kind, actor value.Principal, key string, version *int64, payload any) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: actor,
			Mutation: value.Mutation{IdempotencyKey: "image-preparation-" + key, ExpectedVersion: version}, Payload: payload})
		if err != nil {
			t.Fatalf("%s %s: %v", kind, key, err)
		}
		return result
	}
	project := execute(command.CreateProject, owner, "project", nil,
		command.ProjectInput{Name: "Synthetic image preparation", Language: "en"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "image-preparation-agent", "Synthetic employee")
	configuration, err := service.GetAgentRuntimeConfiguration(ctx, owner, agent.Ref)
	if err != nil {
		t.Fatal(err)
	}
	budget := int64(1200)
	policy := runtimecontract.DefaultRuntimeEnvironmentPolicy()
	policy.Resources.ImagePreparationSeconds = &budget
	environment := execute(command.CreateRuntimeEnvironment, owner, "long-preparation", nil, command.RuntimeEnvironmentInput{ProjectRef: project.Ref, Name: "Synthetic long preparation", ImageArtifactRef: configuration.Environment.CurrentVersion.Image.ArtifactRef, Policy: policy}).RuntimeEnvironment
	execute(command.BindAgentRuntimeEnvironment, owner, "long-bind", &agent.Version, command.RuntimeEnvironmentBindingInput{AgentRef: agent.Ref, EnvironmentRef: environment.Ref, VersionRef: environment.CurrentVersion.Ref})
	launch := func(key string) entity.Run {
		return *execute(command.LaunchRun, owner, key, nil, command.LaunchRunInput{ProjectRef: project.Ref,
			Task: "Synthetic image preparation test", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}).Run
	}
	claim := func(key, instance, fence string, observation *runtimecontract.RuntimeImagePreparationObservation) command.Result {
		payload := command.LeaseInput{WorkloadInstance: instance, Limit: 1,
			ImagePreparationSupported: true, ImagePreparationScheduling: true, ImagePreparation: observation, ImagePreparationFence: fence}
		if observation != nil {
			payload.PreviousImagePreparationRef = observation.TaskRef
		}
		return execute(command.ClaimExecution, worker, key, nil, payload)
	}
	const primary, successor = "controller-fixture-primary", "controller-fixture-successor"
	run := launch("original-run")
	first := claim("prepare", primary, "", nil)
	if first.ImagePreparation == nil || first.ImagePreparation.Validate() != nil || len(first.RuntimeItems) != 0 ||
		first.ImagePreparationFence == "" || !first.ImagePreparationExpiresAt.After(time.Now()) {
		t.Fatal("expected only an exact preparation with a short report fence")
	}
	if first.ImagePreparation.ImagePreparationSeconds != budget || first.ImagePreparation.DeadlineUnix < time.Now().Unix()+budget-10 {
		t.Fatal("custom preparation budget was ignored")
	}
	verifyPreparationHasNoAuthority(t, ctx, service, owner, pool, run.Ref)
	sibling := claim("other-controller", successor, "", nil)
	if sibling.ImagePreparation != nil || len(sibling.RuntimeItems) != 0 {
		t.Fatal("another controller acquired an active preparation")
	}
	legacy := execute(command.ClaimExecution, worker, "legacy-claim", nil, command.LeaseInput{WorkloadInstance: successor, Limit: 1})
	if len(legacy.RuntimeItems) != 0 {
		t.Fatal("legacy controller bypassed pending preparation")
	}
	work := *first.ImagePreparation
	observed := runtimecontract.RuntimeImagePreparationObservation{RuntimeImagePreparationReceipt: runtimecontract.RuntimeImagePreparationReceipt{
		TaskRef: work.TaskRef, TaskAttempt: work.TaskAttempt, InputDigest: work.InputDigest,
		ObservedAtUnix: time.Now().Unix(),
	}}
	failedNode := observed
	failedNode.Failure = runtimecontract.RuntimeImagePreparationNodeChanged
	rejected := claim("wrong-fence", primary, "fnc_unrelated_fixture", &failedNode)
	if rejected.ImagePreparation == nil || *rejected.ImagePreparation != work || len(rejected.RuntimeItems) != 0 {
		t.Fatal("forged fence changed current preparation")
	}
	replacement := claim("node-changed", primary, rejected.ImagePreparationFence, &failedNode)
	if replacement.ImagePreparation == nil || replacement.ImagePreparation.TaskAttempt != work.TaskAttempt+1 ||
		replacement.ImagePreparation.TaskRef == work.TaskRef || replacement.ImagePreparation.DeadlineUnix != work.DeadlineUnix ||
		!replacement.PreviousImagePreparationRetired {
		t.Fatal("node change did not produce bounded replacement preparation")
	}
	verifyPreparationHasNoAuthority(t, ctx, service, owner, pool, run.Ref)
	replaced := *replacement.ImagePreparation
	if _, err := pool.Exec(ctx, expireImagePreparationFixtureClaim, replaced.TaskRef); err != nil {
		t.Fatal(err)
	}
	// После остановки существуют две претендующие реплики и старый отчёт.
	// Обе используют общий транзакционный путь владельца, без общей памяти контроллера.
	recovered, winner := racePreparationRecovery(t, ctx, service, worker, replaced, replacement.ImagePreparationFence)
	ready := runtimecontract.RuntimeImagePreparationObservation{RuntimeImagePreparationReceipt: runtimecontract.RuntimeImagePreparationReceipt{
		TaskRef: replaced.TaskRef, TaskAttempt: replaced.TaskAttempt, InputDigest: replaced.InputDigest, ObservedAtUnix: time.Now().Unix(),
		PodUID: "30000000-0000-4000-8000-000000000001", NodeUID: "30000000-0000-4000-8000-000000000002",
		NodeName: "replacement.fixture.invalid", RoleImage: replaced.RoleImage, RelayImage: replaced.RelayImage,
	}}
	if stale := claim("retired-controller", primary, replacement.ImagePreparationFence, &ready); stale.ImagePreparation != nil || len(stale.RuntimeItems) != 0 {
		t.Fatal("former leader recovered authority with an obsolete fence")
	}
	verifyPreparationHasNoAuthority(t, ctx, service, owner, pool, run.Ref)
	accepted := claim("handoff", winner, recovered.ImagePreparationFence, &ready)
	if accepted.ImagePreparation != nil || len(accepted.RuntimeItems) != 1 || stringMap(accepted.RuntimeItems[0], "runRef") != run.Ref ||
		accepted.RuntimeItems[0]["preparedImages"] != ready {
		t.Fatal("exact positive observation did not hand off one execution")
	}
	read, err := service.GetRun(ctx, owner, run.Ref)
	if err != nil || read.State != "RUNNING" || read.StartedAt == nil || read.QueueReason != "" {
		t.Fatal("execution did not start or retained image preparation state")
	}
	execute(command.CancelRun, owner, "cancel-admitted", &read.Version, command.RunCommandInput{RunRef: run.Ref})
	cancelled := launch("cancelled-run")
	pending := claim("prepare-cancelled", primary, "", nil)
	if pending.ImagePreparation == nil {
		t.Fatal("second run did not prepare")
	}
	read, err = service.GetRun(ctx, owner, cancelled.Ref)
	if err != nil {
		t.Fatal(err)
	}
	execute(command.CancelRun, owner, "cancel-queued", &read.Version, command.RunCommandInput{RunRef: cancelled.Ref})
	ready.TaskRef, ready.TaskAttempt, ready.InputDigest = pending.ImagePreparation.TaskRef, pending.ImagePreparation.TaskAttempt, pending.ImagePreparation.InputDigest
	ready.ObservedAtUnix = time.Now().Unix()
	after := claim("after-cancel", primary, pending.ImagePreparationFence, &ready)
	if after.ImagePreparation != nil || len(after.RuntimeItems) != 0 || !after.PreviousImagePreparationRetired {
		t.Fatal("delayed receipt revived cancelled work")
	}
	failedRun := launch("unavailable-registry")
	offer := claim("prepare-unavailable-registry", primary, "", nil)
	if offer.ImagePreparation == nil {
		t.Fatal("missing registry preparation fixture")
	}
	verifyPreparationHasNoAuthority(t, ctx, service, owner, pool, failedRun.Ref)
	pullFailure := runtimecontract.RuntimeImagePreparationObservation{RuntimeImagePreparationReceipt: runtimecontract.RuntimeImagePreparationReceipt{
		TaskRef: offer.ImagePreparation.TaskRef, TaskAttempt: offer.ImagePreparation.TaskAttempt,
		InputDigest: offer.ImagePreparation.InputDigest, ObservedAtUnix: time.Now().Unix(),
	}}
	pullFailure.Failure = runtimecontract.RuntimeImagePreparationRegistryUnavailable
	failed := claim("close-unavailable-registry", primary, offer.ImagePreparationFence, &pullFailure)
	read, err = service.GetRun(ctx, owner, failedRun.Ref)
	if err != nil || read.State != "FAILED" || read.SafeErrorCode != "RUNTIME_IMAGE_PREPARATION_REGISTRY_UNAVAILABLE" ||
		read.StartedAt != nil || !failed.PreviousImagePreparationRetired || len(failed.RuntimeItems) != 0 {
		t.Fatal("the unavailable registry case did not preserve the bounded failure and start boundary")
	}

	blockedRun := launch("expired-without-capacity")
	inProgress := claim("prepare-before-capacity-loss", primary, "", nil)
	if inProgress.ImagePreparation == nil {
		t.Fatal("missing preparation before capacity loss")
	}
	noCapacity := command.LeaseInput{
		WorkloadInstance: primary, Limit: 1, ImagePreparationSupported: true,
		PreviousImagePreparationRef: inProgress.ImagePreparation.TaskRef,
		SchedulingCapacity: &command.RuntimeSchedulingCapacity{
			ObservedAt: time.Now(), Overhead: command.RuntimeNodeCapacity{Pods: 1},
		},
	}
	waiting := execute(command.ClaimExecution, worker, "wait-without-capacity", nil, noCapacity)
	read, err = service.GetRun(ctx, owner, blockedRun.Ref)
	if err != nil || read.State != "QUEUED" || read.QueueReason != "WAITING_RESOURCES" || read.StartedAt != nil ||
		!waiting.PreviousImagePreparationRetired || waiting.ImagePreparation != nil || len(waiting.RuntimeItems) != 0 {
		t.Fatal("capacity loss did not suspend the exact preparation without granting execution")
	}
	administrator := evidenceRetentionAdministrator(t, ctx, pool.Config().ConnConfig)
	paused := *inProgress.ImagePreparation
	paused.DeadlineUnix = time.Now().Add(-15 * time.Minute).Unix()
	paused.InputDigest, err = paused.Digest()
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := json.Marshal(paused)
	if err != nil {
		t.Fatal(err)
	}
	if tag, err := administrator.Exec(ctx, pauseImagePreparationFixtureTime, paused.TaskRef, paused.DeadlineUnix, string(snapshot)); err != nil || tag.RowsAffected() != 1 {
		t.Fatal("could not advance suspended fixture time", err)
	}
	noCapacity.SchedulingCapacity.ObservedAt = time.Now()
	repeated := execute(command.ClaimExecution, worker, "pressure-remains", nil, noCapacity)
	queued, err := service.GetRun(ctx, owner, blockedRun.Ref)
	if err != nil || queued.Version != read.Version || queued.EventSequence != read.EventSequence || !repeated.PreviousImagePreparationRetired {
		t.Fatal("unchanged resource pressure expired the run or repeated the queue transition", err)
	}
	legacy = execute(command.ClaimExecution, worker, "legacy-while-paused", nil, command.LeaseInput{WorkloadInstance: primary, Limit: 1})
	if len(legacy.RuntimeItems) != 0 {
		t.Fatal("legacy controller bypassed the suspended preparation")
	}
	stale := ready
	stale.TaskRef, stale.TaskAttempt, stale.InputDigest = paused.TaskRef, paused.TaskAttempt, paused.InputDigest
	stale.RoleImage, stale.RelayImage = paused.RoleImage, paused.RelayImage
	stale.ObservedAtUnix = time.Now().Unix()
	resumed := claim("resumed-successor", successor, inProgress.ImagePreparationFence, &stale)
	if resumed.ImagePreparation == nil || !resumed.PreviousImagePreparationRetired || len(resumed.RuntimeItems) != 0 ||
		resumed.ImagePreparation.TaskAttempt != paused.TaskAttempt || resumed.ImagePreparation.TaskRef == paused.TaskRef ||
		resumed.ImagePreparation.InputDigest == paused.InputDigest || resumed.ImagePreparationFence == inProgress.ImagePreparationFence ||
		resumed.ImagePreparation.DeadlineUnix < time.Now().Unix()+55 || resumed.ImagePreparation.DeadlineUnix > time.Now().Unix()+65 {
		t.Fatal("resumption did not preserve the active budget under a new task identity and fence")
	}
	verifyPreparationHasNoAuthority(t, ctx, service, owner, pool, blockedRun.Ref)
	// Повторное исчезновение ёмкости не расходует попытки смены ноды.
	for retry := 0; retry < 4; retry++ {
		noCapacity.PreviousImagePreparationRef = resumed.ImagePreparation.TaskRef
		noCapacity.SchedulingCapacity.ObservedAt = time.Now()
		pause := execute(command.ClaimExecution, worker, "suspend-again-"+strconv.Itoa(retry), nil, noCapacity)
		if !pause.PreviousImagePreparationRetired || len(pause.RuntimeItems) != 0 {
			t.Fatal("suspended task retained its reporting authority")
		}
		resumed = claim("restart-again-"+strconv.Itoa(retry), successor, "", nil)
		if resumed.ImagePreparation == nil || resumed.ImagePreparation.TaskAttempt != paused.TaskAttempt ||
			resumed.ImagePreparation.TaskRef == noCapacity.PreviousImagePreparationRef || len(resumed.RuntimeItems) != 0 {
			t.Fatal("repeated capacity loss consumed a node replacement or admitted a task")
		}
	}
	noCapacity.PreviousImagePreparationRef = resumed.ImagePreparation.TaskRef
	expiredWork := *resumed.ImagePreparation
	expiredWork.DeadlineUnix = time.Now().Add(-time.Second).Unix()
	expiredWork.InputDigest, err = expiredWork.Digest()
	if err != nil {
		t.Fatal(err)
	}
	rawWork, err := json.Marshal(expiredWork)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := administrator.Exec(ctx, expireImagePreparationFixtureBudget, expiredWork.TaskRef, expiredWork.DeadlineUnix, string(rawWork))
	if err != nil {
		t.Fatal(err)
	}
	if changed.RowsAffected() != 1 {
		t.Fatal("the disposable fixture could not expire the exact open preparation")
	}
	noCapacity.SchedulingCapacity.ObservedAt = time.Now()
	expired := execute(command.ClaimExecution, worker, "expire-without-capacity", nil, noCapacity)
	read, err = service.GetRun(ctx, owner, blockedRun.Ref)
	if err != nil || read.State != "FAILED" || read.SafeErrorCode != "RUNTIME_IMAGE_PREPARATION_DEADLINE_EXCEEDED" ||
		read.StartedAt != nil || !expired.PreviousImagePreparationRetired ||
		expired.ImagePreparation != nil || len(expired.RuntimeItems) != 0 {
		t.Fatal("image preparation did not expire while all nodes were unavailable")
	}
	var leases, openTurns, revisions int64
	if err := pool.QueryRow(ctx, queryRuntimeClaimFixtureGraphCounts, blockedRun.Ref).Scan(&leases, &openTurns, &revisions); err != nil ||
		leases != 0 || revisions != 0 || openTurns != 0 {
		t.Fatal("expired preparation left execution authority or an open turn")
	}
	late := ready
	late.TaskRef, late.TaskAttempt, late.InputDigest = expiredWork.TaskRef, expiredWork.TaskAttempt, expiredWork.InputDigest
	late.ObservedAtUnix = time.Now().Unix()
	late.RoleImage, late.RelayImage = expiredWork.RoleImage, expiredWork.RelayImage
	replayed := claim("late-after-expiry", successor, resumed.ImagePreparationFence, &late)
	unchanged, err := service.GetRun(ctx, owner, blockedRun.Ref)
	if err != nil || unchanged.Version != read.Version || !replayed.PreviousImagePreparationRetired || len(replayed.RuntimeItems) != 0 {
		t.Fatal("late image receipt changed the terminal run or created execution authority")
	}

	schedulerRun := launch("scheduler-blocked")
	schedulerOffer := claim("scheduler-offer", primary, "", nil)
	if schedulerOffer.ImagePreparation == nil || schedulerOffer.ImagePreparation.ActiveBudgetSeconds != budget {
		t.Fatal("missing scheduler-aware offer")
	}
	// Проверка заняла последнее место. Без права выдачи аренды её можно довести до квитанции.
	lastSlot := command.LeaseInput{WorkloadInstance: primary, Limit: 1, ImagePreparationSupported: true, ImagePreparationScheduling: true,
		PreviousImagePreparationRef: schedulerOffer.ImagePreparation.TaskRef, SchedulingCapacity: &command.RuntimeSchedulingCapacity{
			ObservedAt: time.Now(), Overhead: command.RuntimeNodeCapacity{CPU: 50, Memory: 128 << 20, Pods: 1}, Nodes: []command.RuntimeNodeCapacity{
				{CPU: 8000, Memory: 8 << 30, Ephemeral: 20 << 30, Pods: 0, TotalCPU: 8000, TotalMemory: 8 << 30, TotalEphemeral: 20 << 30, TotalPods: 1},
			}}}
	continued := execute(command.ClaimExecution, worker, "probe-only-slot", nil, lastSlot)
	if continued.ImagePreparation == nil || *continued.ImagePreparation != *schedulerOffer.ImagePreparation || len(continued.RuntimeItems) != 0 {
		t.Fatal("the preparation occupied its own last slot")
	}
	unscheduled := runtimecontract.RuntimeImagePreparationObservation{RuntimeImagePreparationReceipt: runtimecontract.RuntimeImagePreparationReceipt{
		TaskRef: continued.ImagePreparation.TaskRef, TaskAttempt: continued.ImagePreparation.TaskAttempt, InputDigest: continued.ImagePreparation.InputDigest, ObservedAtUnix: time.Now().Unix(),
	}, Failure: runtimecontract.RuntimeImagePreparationSchedulingBlocked}
	denied := claim("scheduler-stale", primary, schedulerOffer.ImagePreparationFence, &unscheduled)
	if denied.ImagePreparation == nil || denied.PreviousImagePreparationRetired {
		t.Fatal("previous fence suspended the preparation")
	}
	// В одном опросе совпадают отказ квоты и потеря свободного места.
	// Только свежая точная квитанция сохраняет весь бюджет и отсрочку.
	refusal := lastSlot
	refusal.ImagePreparationFence, refusal.ImagePreparation = denied.ImagePreparationFence, &unscheduled
	refusal.SchedulingCapacity = &command.RuntimeSchedulingCapacity{ObservedAt: time.Now(), Overhead: command.RuntimeNodeCapacity{Pods: 1}}
	waiting = execute(command.ClaimExecution, worker, "scheduler-refused", nil, refusal)
	read, err = service.GetRun(ctx, owner, schedulerRun.Ref)
	if err != nil || read.State != "QUEUED" || read.QueueReason != "WAITING_RESOURCES" || !waiting.PreviousImagePreparationRetired || len(waiting.RuntimeItems) != 0 {
		t.Fatal("scheduler refusal was not suspended")
	}
	events, _, _, timingErr := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: schedulerRun.Ref, Limit: 100})
	if timingErr != nil || len(events) == 0 {
		t.Fatal("scheduler events unavailable", timingErr)
	}
	last := events[len(events)-1].Delta.StageTiming
	if last == nil || last.PausedSeconds == nil || int64(*last.PausedSeconds) != budget || last.DeadlineAt != nil {
		t.Fatal("scheduler pause did not retain the active preparation budget")
	}
	if immediate := claim("scheduler-backoff", successor, "", nil); immediate.ImagePreparation != nil || len(immediate.RuntimeItems) != 0 {
		t.Fatal("scheduler retry ignored backoff")
	}
	delayed := *continued.ImagePreparation
	delayed.DeadlineUnix = time.Now().Add(-15 * time.Minute).Unix()
	delayed.InputDigest, err = delayed.Digest()
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err = json.Marshal(delayed)
	if err != nil {
		t.Fatal(err)
	}
	if tag, err := administrator.Exec(ctx, pauseImagePreparationFixtureTime, delayed.TaskRef, delayed.DeadlineUnix, string(snapshot)); err != nil || tag.RowsAffected() != 1 {
		t.Fatal("failed to advance scheduler fixture")
	}

	// После задержки планировщика квитанции уже нет. Новый опрос без
	// свободного места не должен подменять остановленные часы дедлайном.
	pressure := lastSlot
	pressure.WorkloadInstance = successor
	pressure.SchedulingCapacity.ObservedAt = time.Now()
	pressure.SchedulingCapacity.Nodes[0].Pods = 1
	pressure.SchedulingCapacity.Nodes[0].Memory = 0
	pausedAgain := execute(command.ClaimExecution, worker, "pressure-after-scheduler-refusal", nil, pressure)
	if pausedAgain.ImagePreparation != nil || len(pausedAgain.RuntimeItems) != 0 || !pausedAgain.PreviousImagePreparationRetired {
		t.Fatal("fresh pressure revived a suspended preparation")
	}
	afterPressure, err := service.GetRun(ctx, owner, schedulerRun.Ref)
	if err != nil || afterPressure.EventSequence != read.EventSequence || afterPressure.QueueReason != "WAITING_RESOURCES" {
		t.Fatal("capacity observation replaced a suspended scheduling budget")
	}
	next := claim("scheduler-recovered", successor, "", nil)
	if next.ImagePreparation == nil || next.ImagePreparation.TaskRef == delayed.TaskRef || next.ImagePreparation.TaskAttempt != delayed.TaskAttempt || next.ImagePreparation.ActiveBudgetSeconds != budget || len(next.RuntimeItems) != 0 {
		t.Fatal("scheduler wait consumed the active preparation budget")
	}
	verifyPreparationHasNoAuthority(t, ctx, service, owner, pool, schedulerRun.Ref)
	// Отдельный отказ планировщика при достаточной ёмкости также сохраняет бюджет.
	unscheduled.TaskRef, unscheduled.InputDigest = next.ImagePreparation.TaskRef, next.ImagePreparation.InputDigest
	unscheduled.ObservedAtUnix = time.Now().Unix()
	blocked := claim("scheduler-refused-alone", successor, next.ImagePreparationFence, &unscheduled)
	if !blocked.PreviousImagePreparationRetired || blocked.ImagePreparation != nil || len(blocked.RuntimeItems) != 0 {
		t.Fatal("a scheduling refusal without capacity pressure was ignored")
	}
	read, err = service.GetRun(ctx, owner, schedulerRun.Ref)
	if err != nil || read.State != "QUEUED" || read.QueueReason != "WAITING_RESOURCES" || read.StartedAt != nil {
		t.Fatal("scheduler refusal did not pause the resumed run", err)
	}
	execute(command.CancelRun, owner, "cancel-scheduler-fixture", &read.Version, command.RunCommandInput{RunRef: schedulerRun.Ref})

	t.Run("project purge removes its preparation and preserves another project", func(t *testing.T) {
		prepareProject := func(key, instance string) (*entity.Project, runtimecontract.RuntimeImagePreparationWork) {
			t.Helper()
			project := execute(command.CreateProject, owner, key, nil, command.ProjectInput{Name: "Synthetic " + key, Language: "en"}).Project
			agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, key+"-agent", "Synthetic employee")
			run := execute(command.LaunchRun, owner, key+"-run", nil, command.LaunchRunInput{ProjectRef: project.Ref,
				Task: "Verify project purge with a queued preparation", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}).Run
			preparation := claim(key+"-prepare", instance, "", nil).ImagePreparation
			if preparation == nil || preparation.RunRef != run.Ref {
				t.Fatalf("queued run in fixture %s did not receive its exact preparation", key)
			}
			return project, *preparation
		}
		readPreparation := func(ref string) (string, string) {
			t.Helper()
			var state, digest string
			if err := pool.QueryRow(ctx, queryImagePreparationPurgeReadback, ref).Scan(&state, &digest); err != nil {
				t.Fatal("read disposable preparation", err)
			}
			return state, digest
		}
		project, ownPreparation := prepareProject("purge-owned-project", primary)
		if state, _ := readPreparation(ownPreparation.TaskRef); state != "OPEN" {
			t.Fatal("owned preparation is not open")
		}
		trashed := execute(command.TrashProject, owner, "trash-owned-project", &project.Version, command.ProjectLifecycleInput{Ref: project.Ref}).Project
		if state, _ := readPreparation(ownPreparation.TaskRef); state != "CANCELLED" {
			t.Fatal("project trash did not close the owned preparation")
		}
		_, foreignPreparation := prepareProject("purge-foreign-project", successor)
		foreignState, foreignDigest := readPreparation(foreignPreparation.TaskRef)
		if foreignState != "OPEN" || len(foreignDigest) != 32 {
			t.Fatal("the second project did not retain an open preparation")
		}
		execute(command.PurgeProject, owner, "finalize-owned-project", &trashed.Version, command.ProjectLifecycleInput{Ref: project.Ref})
		candidates, err := repository.ListPendingProjectPurges(ctx, 4)
		if err != nil || len(candidates) != 1 || candidates[0].ProjectRef != project.Ref {
			t.Fatalf("read exact pending project purge: %v", err)
		}
		candidate := candidates[0]
		inventory, err := repository.ProjectPurgeInventory(ctx, candidate)
		if err != nil || len(inventory) != 1 || inventory[0].Kind != "PVC" || inventory[0].Version != ownPreparation.Scope.SessionRef {
			t.Fatalf("expected only the computed PVC of the owned queued session: %v", err)
		}
		// The disposable worker never allocates a PVC. Verify the computed name and its owner before finalizing.
		// Одноразовый исполнитель не выделяет PVC. Перед завершением проверяем вычисленное имя и владельца.
		var unallocated bool
		if err := pool.QueryRow(ctx, queryFileOwnerUnallocatedPVC, candidate.OrganizationID, candidate.ProjectID,
			inventory[0].Version, inventory[0].Target).Scan(&unallocated); err != nil || !unallocated {
			t.Fatal("disposable workspace PVC tuple changed", err)
		}
		if err := repository.FinalizeProjectPurge(ctx, candidate, inventory); err != nil {
			t.Fatal("finalize project purge with image preparations", err)
		}
		if err := repository.FinalizeProjectPurge(ctx, candidate, inventory); err != nil {
			t.Fatal("replay completed project purge", err)
		}
		if state, _ := readPreparation(ownPreparation.TaskRef); state != "" {
			t.Fatal("purged project retained its preparation")
		}
		if state, digest := readPreparation(foreignPreparation.TaskRef); state != foreignState || digest != foreignDigest {
			t.Fatal("project purge changed a foreign preparation")
		}
	})
}

// verifyPreparationHasNoAuthority proves queue presentation, durable delta and absence of execution credentials.
// verifyPreparationHasNoAuthority проверяет статус очереди, устойчивую дельту и отсутствие полномочий исполнения.
func verifyPreparationHasNoAuthority(t *testing.T, ctx context.Context, service *serviceplatform.Service,
	owner value.Principal, pool *pgxpool.Pool, runRef string,
) {
	t.Helper()
	run, err := service.GetRun(ctx, owner, runRef)
	if err != nil || run.State != "QUEUED" || run.StartedAt != nil || run.QueueReason != "PREPARING_IMAGES" {
		t.Fatal("run does not show image preparation while queued")
	}
	var leases, turns, revisions int64
	if err := pool.QueryRow(ctx, queryRuntimeClaimFixtureGraphCounts, runRef).Scan(&leases, &turns, &revisions); err != nil ||
		leases != 0 || revisions != 0 || turns != 1 {
		t.Fatal("image preparation minted an execution lease or another turn")
	}
	events, _, _, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: runRef, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Delta.Run != nil && event.Delta.Run.QueueReason == "PREPARING_IMAGES" {
			timing := event.Delta.StageTiming
			if timing == nil || timing.Stage != "IMAGE_PREPARATION" || timing.DeadlineAt == nil || timing.PausedSeconds != nil {
				t.Fatal("active preparation deadline missing from durable event")
			}
			return
		}
	}
	t.Fatal("preparation not present in the durable realtime delta")
}

// racePreparationRecovery sends simultaneous machine commands after the former reporting claim
// expires. Exactly one replica may receive the original immutable preparation with a fresh fence.
// racePreparationRecovery одновременно отправляет машинные команды после истечения права отчёта.
// Только одна реплика может получить исходную неизменяемую подготовку с новым барьером.
func racePreparationRecovery(t *testing.T, ctx context.Context, service *serviceplatform.Service, worker value.Principal,
	work runtimecontract.RuntimeImagePreparationWork, oldFence string) (command.Result, string) {
	t.Helper()
	// attempt carries one independent result without calling testing.Fatal from a worker goroutine.
	// attempt передаёт независимый результат без вызова testing.Fatal из фонового обработчика.
	type attempt struct {
		instance string
		result   command.Result
		err      error
	}
	start := make(chan struct{})
	out := make(chan attempt, 2)
	for _, instance := range []string{"recovery-replica-a", "recovery-replica-b"} {
		go func() {
			<-start
			payload := command.LeaseInput{WorkloadInstance: instance, Limit: 1, ImagePreparationSupported: true,
				ImagePreparationScheduling: true, SchedulingCapacity: &command.RuntimeSchedulingCapacity{
					ObservedAt: time.Now(), Overhead: command.RuntimeNodeCapacity{CPU: 50, Memory: 128 << 20, Pods: 1},
					Nodes: []command.RuntimeNodeCapacity{{CPU: 8000, Memory: 8 << 30, Ephemeral: 20 << 30, Pods: 1,
						TotalCPU: 8000, TotalMemory: 8 << 30, TotalEphemeral: 20 << 30, TotalPods: 1}}}}
			result, err := service.Execute(ctx, command.Command{Kind: command.ClaimExecution, Principal: worker,
				Mutation: value.Mutation{IdempotencyKey: "image-preparation-" + instance}, Payload: payload})
			out <- attempt{instance, result, err}
		}()
	}
	close(start)
	var winner attempt
	for _, reply := range []attempt{<-out, <-out} {
		if reply.err != nil || len(reply.result.RuntimeItems) != 0 {
			t.Fatal("concurrent recovery returned a lease or failed", reply.err)
		}
		if reply.result.ImagePreparation == nil {
			continue
		}
		if winner.instance != "" || *reply.result.ImagePreparation != work || reply.result.ImagePreparationFence == "" ||
			reply.result.ImagePreparationFence == oldFence {
			t.Fatal("reporting authority was duplicated or reused")
		}
		winner = reply
	}
	if winner.instance == "" {
		t.Fatal("no replica recovered the pending preparation")
	}
	return winner.result, winner.instance
}
