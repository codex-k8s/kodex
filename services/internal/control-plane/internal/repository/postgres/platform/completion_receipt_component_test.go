package platform

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"testing"
	"time"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/objectstorage"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"
)

// queryCompletionReceiptProof observes only synthetic cardinalities and immutable identity checks.
// queryCompletionReceiptProof читает только synthetic cardinalities и immutable identity checks.
//
//go:embed testdata/sql/completion_receipt_proof.sql
var queryCompletionReceiptProof string

// completionReceiptProof contains safe result counts and booleans without authority locators.
// completionReceiptProof содержит безопасные result counts и bool без authority locators.
type completionReceiptProof struct {
	RootState, LeaseState                                                                         string
	Artifacts, Revisions, Content, Receipts, Audit, Turns, ArtifactEvents, Callbacks, Invocations int64
	AgentCapability, RevisionCapability, ActorActive, FenceMatches, GenerationMatches             bool
}

// completionCallbackOutcome retains one owner result privately and exposes only a closed error class.
// completionCallbackOutcome хранит один owner result приватно и раскрывает только closed error class.
type completionCallbackOutcome struct {
	result command.Result
	err    error
}

// completionOutcomeClass never formats arbitrary database or application error text.
// completionOutcomeClass никогда не форматирует произвольный database/application error text.
func completionOutcomeClass(err error) string {
	switch {
	case err == nil:
		return "SUCCEEDED"
	case errors.Is(err, errs.ErrForbidden):
		return "FORBIDDEN"
	case errors.Is(err, errs.ErrNotFound):
		return "NOT_FOUND"
	case errors.Is(err, errs.ErrIdempotencyReuse):
		return "INTENT_REUSE"
	case errors.Is(err, errs.ErrConflict):
		return "CONFLICT"
	default:
		return "OTHER_ERROR"
	}
}

// TestCompletionReceiptComponent reproduces the common preflight receipt/lease race with two
// independent native payloads and actual ordinary-agent authority. It never runs DAG/SSH/integration
// continuations, creates a fake lease, or changes any production guard to arrange its schedule.
// TestCompletionReceiptComponent воспроизводит общую preflight receipt/lease гонку двумя
// независимыми native payloads и настоящей authority обычного агента. Не запускает DAG/SSH/integration
// continuations, не создаёт fake lease и не меняет production guards ради расписания.
func TestCompletionReceiptComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	config, err := pgxpool.ParseConfig(isolatedAssistantComponentDSN(t))
	if err != nil {
		t.Fatal("parse isolated completion fixture")
	}
	trace := newCompletionReceiptTrace()
	defer trace.release()
	config.ConnConfig.Tracer = trace
	config.MaxConns = 8
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal("open isolated completion fixture")
	}
	defer pool.Close()
	repository, service, owner, worker, _ := newReadyAssistantComponentService(t, ctx, pool)
	configureComponentArtifactScanner(t, repository)
	store := &completionTrackedStore{Store: repository.objects, trace: trace}
	repository.objects = store
	execute := func(kind command.Kind, key string, version *int64, payload any) command.Result {
		t.Helper()
		actor := owner
		if kind == command.ClaimExecution {
			actor = worker
		}
		result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: actor, Mutation: value.Mutation{IdempotencyKey: "completion-fixture-" + key, ExpectedVersion: version}, Payload: payload})
		if err != nil {
			t.Fatalf("completion fixture command failed: kind=%s outcome=%s", kind, completionOutcomeClass(err))
		}
		return result
	}
	project := execute(command.CreateProject, "project", nil, command.ProjectInput{Name: "Completion receipt", Language: "ru"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "completion-fixture-agent", "Исполнитель")
	agent = *execute(command.ChangeAgentCapability, "artifact-cap", &agent.Version, command.AgentBindingInput{AgentRef: agent.Ref, BindingRef: runtimecontract.ArtifactCapability, Enabled: true}).Agent
	run := execute(command.LaunchRun, "launch", nil, command.LaunchRunInput{ProjectRef: project.Ref, Task: "Создать результат больше 16 МиБ.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}).Run
	items := execute(command.ClaimExecution, "claim", nil, command.LeaseInput{WorkloadInstance: "completion-receipt-fixture", Limit: 1}).RuntimeItems
	if len(items) != 1 || stringMap(items[0], "runRef") != run.Ref {
		t.Fatal("actual ordinary-agent claim missing")
	}
	claimed := items[0]
	body := bytes.Repeat([]byte("a"), (16<<20)+1)
	body[len(body)-1] = 'b'
	sum := sha256.Sum256(body)
	digest := hex.EncodeToString(sum[:])
	usage := turnUsageFixture()
	request := &controlplanev1.CompleteExecutionManifest{Mutation: &controlplanev1.MutationContext{IdempotencyKey: "completion-receipt-exact"}, LeaseRef: stringMap(claimed, "leaseRef"), Fence: stringMap(claimed, "fence"), Generation: runtimeRevisionMapInt64(claimed, "generation"), Success: true, ResultSummary: "Verified completion fixture", Artifacts: []*controlplanev1.CompletedArtifactInput{{FolderPath: "Папка №1/Часть..2", FileName: "report.md", MediaType: "text/markdown", SizeBytes: int64(len(body)), Sha256: digest}}, Usage: &controlplanev1.TokenUsage{TotalTokens: usage.TotalTokens, InputTokens: usage.InputTokens, CachedInputTokens: usage.CachedInputTokens, CacheWriteInputTokens: usage.CacheWriteInputTokens, OutputTokens: usage.OutputTokens, ReasoningOutputTokens: usage.ReasoningOutputTokens, ModelContextWindow: usage.ModelContextWindow}}
	checkpoint := nativeCheckpointForClaimFixture(claimed)
	request.NativeSession = &controlplanev1.NativeSessionCheckpoint{SessionId: checkpoint.SessionID, Version: checkpoint.Version, Generation: checkpoint.Generation, RelativePath: checkpoint.RelativePath, Sha256: checkpoint.SHA256, SizeBytes: checkpoint.SizeBytes}
	wire, err := proto.Marshal(request)
	if err != nil {
		t.Fatal("encode native completion fixture")
	}
	a, keyA := completionPayloadFromWire(t, wire, body)
	b, keyB := completionPayloadFromWire(t, wire, body)
	if keyA != keyB || &a.Artifacts[0] == &b.Artifacts[0] || a.Stream == b.Stream {
		t.Fatal("native completion payloads are not independent")
	}
	// readProof checks a specific lease and callback, including refusals before commit.
	// readProof проверяет конкретную аренду и вызов, включая отказы до фиксации.
	readProof := func(runRef, leaseRef, fenceValue, key string, generation int64) completionReceiptProof {
		t.Helper()
		var proof completionReceiptProof
		fence := sha256.Sum256([]byte(fenceValue))
		if err := pool.QueryRow(ctx, queryCompletionReceiptProof, pgx.StrictNamedArgs{"run_ref": runRef, "lease_ref": leaseRef, "receipt_key": key, "artifact_digest": "sha256:" + digest, "fence_digest": hex.EncodeToString(fence[:]), "generation": generation}).Scan(&proof.RootState, &proof.LeaseState, &proof.Artifacts, &proof.Revisions, &proof.Content, &proof.Receipts, &proof.Audit, &proof.Turns, &proof.ArtifactEvents, &proof.Callbacks, &proof.Invocations, &proof.AgentCapability, &proof.RevisionCapability, &proof.ActorActive, &proof.FenceMatches, &proof.GenerationMatches); err != nil {
			t.Fatal("read synthetic completion proof")
		}
		return proof
	}
	// proof retains the first receipt coordinates for the concurrent replay assertions.
	// proof закрепляет данные первой квитанции для проверки конкурентных повторов.
	proof := func() completionReceiptProof {
		return readProof(run.Ref, request.LeaseRef, request.Fence, keyA, request.Generation)
	}
	call := func(callback string, payload command.CompleteExecutionInput, key string, actor value.Principal) completionCallbackOutcome {
		callbackContext := context.WithValue(ctx, completionCallbackKey{}, callback)
		result, err := service.Execute(callbackContext, command.Command{Kind: command.CompleteExecution, Principal: actor, Mutation: value.Mutation{IdempotencyKey: key}, Payload: payload})
		return completionCallbackOutcome{result: result, err: err}
	}
	aResult, bResult := make(chan completionCallbackOutcome, 1), make(chan completionCallbackOutcome, 1)
	go func() { aResult <- call("A", a, keyA, worker) }()
	select {
	case <-trace.aHeld:
	case <-ctx.Done():
		trace.release()
		t.Fatal("first completion did not reach main lease lock")
	}
	go func() { bResult <- call("B", b, keyB, worker) }()
	select {
	case <-trace.bWindow:
	case <-ctx.Done():
		trace.release()
		t.Fatal("second completion did not reach deterministic preflight window")
	}
	trace.release()
	var first, second completionCallbackOutcome
	select {
	case first = <-aResult:
	case <-ctx.Done():
		t.Fatal("first completion did not finish")
	}
	select {
	case second = <-bResult:
	case <-ctx.Done():
		t.Fatal("second completion did not finish")
	}
	stored := proof()
	trace.mu.Lock()
	events := append([]completionTraceEvent(nil), trace.events...)
	windowMode := trace.windowMode
	trace.mu.Unlock()
	report, _ := json.Marshal(map[string]any{"callbackA": completionOutcomeClass(first.err), "callbackB": completionOutcomeClass(second.err), "window": windowMode, "proof": stored, "puts": store.puts.Load(), "objectStoreInsideTransaction": store.insideTx.Load(), "stages": events})
	t.Log("COMPLETION_RECEIPT_PROOF " + string(report))
	if first.err != nil || second.err != nil {
		t.Fatalf("same completion must return one receipt: first=%s second=%s", completionOutcomeClass(first.err), completionOutcomeClass(second.err))
	}
	if first.result.Run == nil || second.result.Run == nil || first.result.Run.Ref != second.result.Run.Ref || len(first.result.CreatedRefs) != 1 || !reflect.DeepEqual(first.result.CreatedRefs, second.result.CreatedRefs) {
		t.Fatal("concurrent callbacks returned different owner outcomes")
	}
	if stored.RootState != "SUCCEEDED" || stored.LeaseState != "COMPLETED" || stored.Artifacts != 1 || stored.Revisions != 1 || stored.Content != 1 || stored.Receipts != 1 || stored.Audit != 1 || stored.Turns != 1 || stored.ArtifactEvents != 1 || stored.Callbacks != 0 || stored.Invocations != 0 || !stored.AgentCapability || !stored.RevisionCapability || !stored.ActorActive || !stored.FenceMatches || !stored.GenerationMatches || store.puts.Load() != 1 || store.insideTx.Load() {
		t.Fatal("completion receipt cardinality, pins or external-effect transaction boundary changed")
	}
	filter := query.Filter{ProjectRef: project.Ref, ResourceRef: run.Ref, Page: query.Page{Size: 10}}
	itemsList, _, _, listErr := service.ListArtifacts(ctx, owner, filter)
	if listErr != nil || len(itemsList) != 1 || itemsList[0].FolderPath != request.Artifacts[0].FolderPath {
		t.Fatalf("missing result folder in list: %v", listErr)
	}
	document, getErr := service.GetArtifact(ctx, owner, itemsList[0].Ref)
	if getErr != nil || document.FolderPath != itemsList[0].FolderPath || document.CurrentRevisionRef == "" {
		t.Fatalf("missing result metadata: %v", getErr)
	}
	download, err := service.DownloadArtifactRevision(ctx, owner, document.Ref, document.CurrentRevisionRef, "DOWNLOAD")
	if err != nil {
		t.Fatal("read immutable streamed version", err)
	}
	full := sha256.New()
	n, readErr := io.Copy(full, io.LimitReader(download.Reader, int64(len(body))+1))
	closeErr := download.Reader.Close()
	if readErr != nil || closeErr != nil || n != int64(len(body)) || document.SizeBytes != n || hex.EncodeToString(full.Sum(nil)) != digest {
		t.Fatal("streamed completion was truncated or modified")
	}
	filter.ResourceRef = "/projects/" + project.Ref + "/runs/" + run.Ref + "/workspace/results"
	for _, name := range []string{"Папка №1", "Часть..2"} {
		nodes, total, _, err := service.ListVFSNodes(ctx, owner, filter)
		if err != nil || total != 1 || len(nodes) != 1 || nodes[0].Name != name || !nodes[0].Directory || nodes[0].Path != filter.ResourceRef+"/dir:"+name {
			t.Fatalf("missing result directory: %v %v", nodes, err)
		}
		filter.ResourceRef = nodes[0].Path
	}
	children, total, _, listErr := service.ListVFSNodes(ctx, owner, filter)
	if listErr != nil || total != 1 || len(children) != 1 || children[0].EntityRef != document.Ref {
		t.Fatalf("missing folder content: %v %v", children, listErr)
	}
	filter.Query = "report"
	filter.VFSKinds = []string{"RESULT"}
	nodes, total, _, findErr := service.SearchVFS(ctx, owner, filter)
	if findErr != nil || total != 1 || len(nodes) != 1 || nodes[0].EntityRef != document.Ref || nodes[0].ParentPath != filter.ResourceRef || nodes[0].RevisionRef != document.CurrentRevisionRef || nodes[0].Digest != document.Digest {
		t.Fatalf("lost published version: %v %v", nodes, findErr)
	}
	// Lost ACK: ещё один независимо decoded запрос того же intent не повторяет persistence/PUT.
	replayed, key := completionPayloadFromWire(t, wire, body)
	replay := call("REPLAY", replayed, key, worker)
	if replay.err != nil || replay.result.Run == nil || replay.result.Run.Ref != first.result.Run.Ref || proof() != stored || store.puts.Load() != 1 {
		t.Fatal("fresh sequential receipt replay duplicated or lost committed outcome")
	}
	incomplete, key := completionPayloadFromWire(t, wire, body)
	incomplete.Stream.(*completionFixtureStream).finishErr = io.ErrUnexpectedEOF
	if got := call("NEGATIVE", incomplete, key, worker); !errors.Is(got.err, io.ErrUnexpectedEOF) {
		t.Fatal("receipt bypassed stream commit")
	}
	tampered, key := completionPayloadFromWire(t, wire, body)
	tampered.Stream.(*completionFixtureStream).bodies[0][len(body)-1] = 'c'
	if got := call("NEGATIVE", tampered, key, worker); !errors.Is(got.err, errs.ErrInvalid) {
		t.Fatal("receipt bypassed complete file digest")
	}
	changed, key := completionPayloadFromWire(t, wire, body)
	changed.Artifacts[0].FolderPath = "Другая"
	if got := call("NEGATIVE", changed, key, worker); !errors.Is(got.err, errs.ErrIdempotencyReuse) {
		t.Fatal("receipt did not bind folder")
	}
	changed, key = completionPayloadFromWire(t, wire, body)
	changed.ResultSummary = "Different semantic completion"
	if got := call("NEGATIVE", changed, key, worker); !errors.Is(got.err, errs.ErrIdempotencyReuse) {
		t.Fatal("same receipt key accepted another semantic intent")
	}
	wrongLease, key := completionPayloadFromWire(t, wire, body)
	wrongLease.Fence += "invalid"
	if got := call("NEGATIVE", wrongLease, key+"-fresh", worker); !errors.Is(got.err, errs.ErrForbidden) {
		t.Fatal("fresh invalid lease bypassed completion guards")
	}
	foreign, key := completionPayloadFromWire(t, wire, body)
	foreignWorker := worker
	foreignWorker.AuthorityTenant = "00000000-0000-4000-8000-000000000000"
	if got := call("NEGATIVE", foreign, key, foreignWorker); got.err == nil {
		t.Fatal("foreign tenant obtained another completion receipt")
	}
	if proof() != stored || store.puts.Load() != 1 {
		t.Fatal("closed completion negatives persisted state or repeated ObjectStore effect")
	}
	read, err := service.GetRun(ctx, owner, run.Ref)
	if err != nil || read.Usage != usage {
		t.Fatal("receipt replay lost the original usage")
	}

	t.Run("folder transaction", func(t *testing.T) {
		environment, err := service.GetAgentRuntimeConfiguration(ctx, owner, agent.Ref)
		if err != nil {
			t.Fatal(err)
		}
		limits := runtimecontract.DefaultRuntimeEnvironmentPolicy()
		limits.Resources.WorkspaceLimits = &runtimecontract.RuntimeWorkspaceLimits{
			MaxFiles: 100, MaxBytes: 1 << 24, ResultCount: 2, ResultFileBytes: 6, ResultTotalBytes: 11, ResultExtensions: "md,html",
		}
		restricted := execute(command.CreateRuntimeEnvironment, "folder-quota-environment", nil, command.RuntimeEnvironmentInput{
			ProjectRef: project.Ref, Name: "Result folder limits", ImageArtifactRef: environment.Environment.CurrentVersion.Image.ArtifactRef, Policy: limits,
		}).RuntimeEnvironment
		execute(command.BindAgentRuntimeEnvironment, "folder-quota-bind", &agent.Version, command.RuntimeEnvironmentBindingInput{
			AgentRef: agent.Ref, EnvironmentRef: restricted.Ref, VersionRef: restricted.CurrentVersion.Ref,
		})
		for _, test := range []struct {
			mode, file, reason string
			scans              int
		}{
			{"infected", "report.md", "RESULT_PUBLICATION_BLOCKED", 2},
			{"limit", "report.md", "RESULT_ARCHIVE_FILE_LIMIT", 2},
			{"quarantine", "active.html", "RESULT_PUBLICATION_BLOCKED", 1},
		} {
			t.Run(test.mode, func(t *testing.T) {
				key := "folder-refused-" + test.mode
				next := execute(command.LaunchRun, key+"-launch", nil, command.LaunchRunInput{ProjectRef: project.Ref, Task: "Проверка отклонения папки.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}).Run
				rows := execute(command.ClaimExecution, key+"-claim", nil, command.LeaseInput{WorkloadInstance: "completion-folder-fixture", Limit: 1}).RuntimeItems
				if len(rows) != 1 || stringMap(rows[0], "runRef") != next.Ref {
					t.Fatal("missing claim for rejected content")
				}
				lease := rows[0]
				originalStore, originalScanner := repository.objects, repository.artifactScanner
				defer func() { repository.objects, repository.artifactScanner = originalStore, originalScanner }()
				fault := &resultFolderFault{Store: originalStore, mode: test.mode}
				repository.objects, repository.artifactScanner = fault, fault
				first := workflowCaptureProgressArtifact("report.md", []byte("first"))
				second := workflowCaptureProgressArtifact(test.file, []byte("second"))
				first.FolderPath, second.FolderPath = "Сводка/A", "Сводка/B"
				input := command.CompleteExecutionInput{NativeSession: nativeCheckpointForClaimFixture(lease), LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), Success: true, Usage: turnUsageFixture(), ResultSummary: "Сводка по группам"}
				for attempt := range 2 {
					got := call("FOLDER", withCompletionFiles(input, []completionFileFixture{first, second}), key, worker)
					if got.err != nil || got.result.Run == nil || got.result.Run.State != "FAILED" {
						t.Fatalf("refusal %d not acknowledged: err=%v", attempt, got.err)
					}
					saved, err := service.GetRun(ctx, owner, next.Ref)
					if err != nil || saved.ResultSummary != "i18n:"+test.reason || saved.SafeErrorCode != test.reason || saved.Usage != input.Usage {
						t.Fatalf("incorrect refusal: err=%v summary=%q code=%q usage=%v", err, saved.ResultSummary, saved.SafeErrorCode, saved.Usage)
					}
				}
				proof := readProof(next.Ref, input.LeaseRef, input.Fence, key, input.Generation)
				if proof.LeaseState != "COMPLETED" || proof.Turns != 1 || proof.Receipts != 1 || proof.Artifacts != 0 || proof.Revisions != 0 || proof.ArtifactEvents != 0 || fault.first.Key == "" || fault.scans != test.scans {
					t.Fatalf("partial or repeated result: %+v scans=%d", proof, fault.scans)
				}
				if _, err := originalStore.Head(ctx, fault.first.Key, fault.first.VersionID); !errors.Is(err, objectstorage.ErrNotFound) {
					t.Fatalf("first object survived: %v", err)
				}
				tree := query.Filter{ProjectRef: project.Ref, ResourceRef: "/projects/" + project.Ref + "/runs/" + next.Ref + "/workspace/results", Page: query.Page{Size: 1}}
				if nodes, total, _, err := service.ListVFSNodes(ctx, owner, tree); err != nil || total != 0 || len(nodes) != 0 {
					t.Fatalf("partial folder exposed: %v %v", nodes, err)
				}
			})
		}
		// Проверяем выдачу и отзыв доступа на общем результате поручения помощника.
		// Результат личного диалога остаётся закрытым даже с отдельным доступом к файлу.
		next := execute(command.LaunchRun, "folder-launch", nil, command.LaunchRunInput{ProjectRef: project.Ref, Source: "SYSTEM_ASSISTANT", Task: "Опубликовать две части.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}).Run
		rows := execute(command.ClaimExecution, "folder-claim", nil, command.LeaseInput{WorkloadInstance: "completion-folder-fixture", Limit: 1}).RuntimeItems
		if len(rows) != 1 || stringMap(rows[0], "runRef") != next.Ref {
			t.Fatal("missing second claim")
		}
		lease := rows[0]
		// send submits a fresh set for the same lease without using a runner-side quota check.
		// send передаёт новый набор по одной аренде в обход предварительной проверки исполнителя.
		send := func(key string, files ...completionFileFixture) error {
			payload := withCompletionFiles(command.CompleteExecutionInput{NativeSession: nativeCheckpointForClaimFixture(lease), LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), Success: true, Usage: turnUsageFixture(), ResultSummary: "Сводка по группам"}, files)
			return call("FOLDER", payload, key, worker).err
		}
		for _, test := range []struct {
			key           string
			names, bodies []string
		}{
			{"count", []string{"a.md", "b.md", "c.md"}, []string{"a", "b", "c"}},
			{"total", []string{"a.md", "b.md"}, []string{"123456", "123456"}},
			{"size", []string{"a.md"}, []string{"1234567"}},
			{"format", []string{"a.md", "b.pdf"}, []string{"a", "b"}},
			{"duplicate", []string{"a.md", "a.md"}, []string{"a", "b"}},
			{"nested-reserved", []string{"a.md", "b.md", "result.md"}, []string{"a", "b", "c"}},
		} {
			files := make([]completionFileFixture, len(test.names))
			for i, name := range test.names {
				files[i] = workflowCaptureProgressArtifact(name, []byte(test.bodies[i]))
				files[i].FolderPath = "Сводка"
			}
			before := store.puts.Load()
			if err := send("folder-quota-"+test.key, files...); !errors.Is(err, errs.ErrInvalid) || store.puts.Load() != before {
				t.Fatalf("folder quota %s bypassed before object write: %v", test.key, err)
			}
		}
		// publish fixes every coordinate except the final filename, whose bytes are scanned second.
		// publish фиксирует все параметры, кроме имени второго проверяемого файла.
		publish := func(key, secondName string) error {
			firstFile := workflowCaptureProgressArtifact("report.md", []byte("first"))
			secondFile := workflowCaptureProgressArtifact(secondName, []byte("second"))
			firstFile.FolderPath, secondFile.FolderPath = "Сводка/A", "Сводка/B"
			return send(key, firstFile, secondFile)
		}
		tree := query.Filter{ProjectRef: project.Ref, ResourceRef: "/projects/" + project.Ref + "/runs/" + next.Ref + "/workspace/results", Page: query.Page{Size: 1}}
		if nodes, total, _, err := service.ListVFSNodes(ctx, owner, tree); err != nil || total != 0 || len(nodes) != 0 {
			t.Fatalf("partial folder exposed: %v %v", nodes, err)
		}
		checkResultFolderRollback(t, ctx, repository, publish, func(key string) completionReceiptProof {
			return readProof(next.Ref, stringMap(lease, "leaseRef"), stringMap(lease, "fence"), key, runtimeRevisionMapInt64(lease, "generation"))
		})
		if err := publish("two-files", "report.md"); err != nil {
			t.Fatal(err)
		}
		reader := contextProjectReader(t, ctx, repository, service, owner, project.Ref, "RESULT")
		if nodes, total, _, err := service.ListVFSNodes(ctx, reader, tree); err != nil || total != 0 || len(nodes) != 0 {
			t.Fatalf("unauthorized folder exposed: %v %v", nodes, err)
		}
		tree.ResourceRef += "/dir:Сводка"
		for i, name := range []string{"A", "B"} {
			nodes, total, token, err := service.ListVFSNodes(ctx, owner, tree)
			if err != nil || total != 2 || len(nodes) != 1 || nodes[0].Name != name || (token == "") != (i == 1) {
				t.Fatalf("folder pagination lost a branch: %v %v", nodes, err)
			}
			tree.Page.Token = token
		}
		tree.Query = "report"
		tree.VFSKinds = []string{"RESULT"}
		tree.Page.Size = 10
		leaves, total, _, err := service.SearchVFS(ctx, owner, tree)
		if err != nil || total != 2 || len(leaves) != 2 || leaves[0].EntityRef == leaves[1].EntityRef || leaves[0].Name != leaves[1].Name || leaves[0].ParentPath == leaves[1].ParentPath || leaves[0].Digest == leaves[1].Digest {
			t.Fatalf("sibling leaves collapsed: %v %v", leaves, err)
		}
		resolved, err := repository.ResolvePrincipal(ctx, reader)
		if err != nil {
			t.Fatal(err)
		}
		previewAuthorityGrant(t, ctx, service, owner, "private-file-reader", resolved.ActorID,
			[]string{"artifact.view", "artifact.download"}, entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "ARTIFACT", ResourceRef: document.Ref, ProjectRef: project.Ref})
		if _, err := service.GetArtifact(ctx, reader, document.Ref); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("private chat result unexpectedly readable by explicit artifact grant: %v", err)
		}
		if files, count, cursor, err := service.ListArtifacts(ctx, reader, query.Filter{ProjectRef: project.Ref, ResourceRef: run.Ref}); err != nil || count != 0 || len(files) != 0 || cursor != "" {
			t.Fatalf("private result list or count disclosed: entries=%d count=%d err=%v", len(files), count, err)
		}
		if _, err := service.DownloadArtifactRevision(ctx, reader, document.Ref, document.CurrentRevisionRef, "DOWNLOAD"); !errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("private result download not denied: %v", err)
		}
		checkResultFolderVisibility(t, ctx, repository, service, owner, reader, tree, leaves)
	})
}
