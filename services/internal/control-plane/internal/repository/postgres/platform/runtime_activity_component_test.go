package platform

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	serviceplatform "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// diagnosticFixtureRequestRef ties the stored test parts to the exact protected reads.
// diagnosticFixtureRequestRef связывает части тестового снимка с точными защищёнными запросами.
const diagnosticFixtureRequestRef = "request_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// TestRuntimeActivityMessagesAndToolLifecycleComponent checks exact runtime message provenance,
// financial replay and tool start/finish history, rejecting activity after the terminal lease
// transition.
// TestRuntimeActivityMessagesAndToolLifecycleComponent проверяет точное происхождение сообщений
// исполнения, повтор финансовых данных и историю начала и завершения инструментов, отклоняя
// активность после закрытия аренды.
func TestRuntimeActivityMessagesAndToolLifecycleComponent(t *testing.T) {
	t.Run("private", func(t *testing.T) { verifyRuntimeActivity(t, "") })
	t.Run("shared", func(t *testing.T) { verifyRuntimeActivity(t, "SYSTEM_ASSISTANT") })
}

// verifyRuntimeActivity runs the same tool and model history in an isolated personal or delegated chat.
// verifyRuntimeActivity проверяет одинаковую историю инструментов и модели в отдельном личном или делегированном чате.
func verifyRuntimeActivity(t *testing.T, source string) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	var err error
	defer pool.Close()
	r := newSyntheticRuntimeComponentRepository(t, ctx, pool)
	observedMeasurements := 0
	r.ConfigureModelMeasurementObserver(func(runtimecontract.ModelMeasurement) { observedMeasurements++ })
	seedObservedCatalogFixture(t, ctx, r)
	principal := func(workload, operation, actor, tenant string) value.Principal {
		return resolvedTestPrincipal(t, ctx, r, port.ProofPrincipalInput{ExternalActorID: actor, ExternalTenantID: tenant, CallerWorkload: workload, Operation: operation}, workload)
	}
	owner := principal("control-api-gateway", "platform.runs.launch", "20000000-0000-4000-8000-000000000001", "20000000-0000-4000-8000-000000000002")
	worker := principal("runtime-controller", "platform.runtime.execution.claim", "kodex-system-subject", "kodex-installation")
	progress := principal("runtime-controller", "platform.runtime.execution.progress", "kodex-system-subject", "kodex-installation")
	tool := principal("runtime-controller", "platform.runtime.tool-call.record", "kodex-system-subject", "kodex-installation")
	service, err := serviceplatform.New(r)
	if err != nil {
		t.Fatal(err)
	}
	execute := func(kind command.Kind, actor value.Principal, key string, version *int64, payload any) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: actor, Mutation: value.Mutation{IdempotencyKey: "activity-" + key, ExpectedVersion: version}, Payload: payload})
		if err != nil {
			t.Fatalf("execute %s: %v", kind, err)
		}
		return result
	}
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Activity isolation", Language: "en"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "activity-agent", "Activity operator")
	run := execute(command.LaunchRun, owner, "run", nil, command.LaunchRunInput{ProjectRef: project.Ref, Source: source, Task: "Owner input must remain visible.", Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}}).Run
	claims := execute(command.ClaimExecution, worker, "claim", nil, command.LeaseInput{WorkloadInstance: "activity-runtime", Limit: 1}).RuntimeItems
	if len(claims) != 1 {
		t.Fatal("execution missing")
	}
	lease := command.LeaseInput{LeaseRef: stringMap(claims[0], "leaseRef"), Fence: stringMap(claims[0], "fence"), Generation: runtimeRevisionMapInt64(claims[0], "generation")}
	var turnState string
	if err := pool.QueryRow(ctx, `SELECT turn.state
      FROM control_plane.runtime_leases lease
      JOIN control_plane.runtime_revisions revision ON revision.id = lease.runtime_revision_id
      JOIN control_plane.session_turns turn ON turn.id = revision.turn_id
      WHERE lease.ref = $1`, lease.LeaseRef).Scan(&turnState); err != nil || turnState != "RUNNING" {
		t.Fatal("execution claim did not start its exact session turn")
	}
	// Полный callback replay обязан сохранить account, run, audit и outbox.
	balance := "59999.000000000000000001"
	lease.Financial = &entity.ProviderFinancialSummary{Observation: runtimecontract.ProviderFinancialObservation{Sequence: 1, State: "AVAILABLE", Windows: []runtimecontract.ProviderFinancialWindow{{UsedPercent: new(int32(100))}}, Credits: &runtimecontract.ProviderFinancialCredits{HasCredits: new(true), Balance: &balance}}}
	financialFirst := execute(command.ReportExecutionProgress, progress, "finance-first", nil, lease)
	counts := func() [5]int64 {
		t.Helper()
		var value [5]int64
		if err := pool.QueryRow(ctx, `SELECT (SELECT sum(version) FROM control_plane.provider_accounts), (SELECT sum(version) FROM control_plane.runs), (SELECT count(*) FROM control_plane.run_events), (SELECT count(*) FROM control_plane.audit_events), (SELECT count(*) FROM control_plane.outbox_events)`).Scan(&value[0], &value[1], &value[2], &value[3], &value[4]); err != nil {
			t.Fatal(err)
		}
		return value
	}
	beforeReplay := counts()
	financialReplay := execute(command.ReportExecutionProgress, progress, "finance-new-correlation", nil, lease)
	if counts() != beforeReplay || financialFirst.Event.Ref != financialReplay.Event.Ref || financialFirst.Event.Sequence != financialReplay.Event.Sequence {
		t.Fatal("financial replay produced a second effect")
	}
	lease.Financial.Observation.Credits.Balance = new("42")
	if _, err := service.Execute(ctx, command.Command{Kind: command.ReportExecutionProgress, Principal: progress, Mutation: value.Mutation{IdempotencyKey: "activity-finance-changed"}, Payload: lease}); !errors.Is(err, errs.ErrIdempotencyReuse) {
		t.Fatalf("changed financial sequence accepted: %v", err)
	}
	if counts() != beforeReplay {
		t.Fatal("rejected financial replay changed state")
	}
	lease.Financial = nil
	measurement := runtimecontract.ModelMeasurement{Ref: "step_component_measurement", Source: "NATIVE_STEP", Phase: "COMPACTION", Outcome: "COMPLETED", Completeness: "PARTIAL", Usage: &runtimecontract.TokenUsage{Completeness: runtimecontract.UsagePartial, InputTokens: 100, OutputTokens: 20, TotalTokens: 120, CachedInputTokens: 70, CacheWriteInputTokens: 10}}
	lease.ModelMeasurement = &measurement
	measured := execute(command.ReportExecutionProgress, progress, "measurement", nil, lease).Event
	if measured.Delta.ModelMeasurement == nil || measured.Delta.ModelMeasurement.Usage.CacheWriteInputTokens != 10 || measured.Delta.Execution == nil {
		t.Fatal("measurement provenance or usage missing")
	}
	measuredCounts := counts()
	measuredReplay := execute(command.ReportExecutionProgress, progress, "measurement-replay", nil, lease).Event
	if measuredReplay.Ref != measured.Ref || counts() != measuredCounts || observedMeasurements != 1 {
		t.Fatal("measurement replay produced another durable effect")
	}
	changed := measurement
	changed.Phase = "NORMAL"
	invalidMeasurement := lease
	invalidMeasurement.ModelMeasurement = &changed
	if _, err := service.Execute(ctx, command.Command{Kind: command.ReportExecutionProgress, Principal: progress, Mutation: value.Mutation{IdempotencyKey: "activity-invalid-measurement"}, Payload: invalidMeasurement}); !errors.Is(err, errs.ErrIdempotencyReuse) {
		t.Fatalf("conflicting measurement accepted: %v", err)
	}
	invalidMeasurement = lease
	invalidMeasurement.Fence = "foreign-fence"
	if _, err := service.Execute(ctx, command.Command{Kind: command.ReportExecutionProgress, Principal: progress, Mutation: value.Mutation{IdempotencyKey: "activity-invalid-measurement"}, Payload: invalidMeasurement}); err == nil {
		t.Fatal("stale measurement fence accepted")
	}
	if counts() != measuredCounts {
		t.Fatal("rejected measurement changed durable state")
	}
	lease.ModelMeasurement = nil
	verifyDiagnosticModelInput(t, ctx, service, owner, progress, lease, run.Ref, counts)
	// Для того же узла проверяем, что outbox и административное чтение другого субъекта
	// не получают вывод инициатора, а обычная история самого инициатора его сохраняет.
	beforeTool := counts()
	finished := execute(command.RecordRunToolCall, tool, "tool-completed", nil, command.RunToolCallInput{
		LeaseRef: lease.LeaseRef, Fence: lease.Fence, Generation: lease.Generation,
		CallRef: "tcl_activity_detail", Tool: runtimecontract.NativeToolKindDynamicTool, State: "SUCCEEDED", Revision: 2, DurationMS: 14, SafeResult: "COMPLETED",
		SafeParameters: map[string]any{"namespace": "workspace", "argument_count": 1, "argument_shape": "OBJECT", "tool": runtimecontract.WorkspaceToolExecute, "codex_item_id": "workspace-fixture", "workspaceActivity": map[string]any{"command": "bash", "exitCode": 0}, runtimecontract.UserActivityKey: map[string]any{"request": "bash script.sh", "stdout": "Command report", "stderr": ""}},
	}).Event
	// Запись инструмента должна будить только подписчиков запуска. Лишнее
	// сообщение организации заставит каждую вкладку перечитать три каталога.
	afterTool := counts()
	if afterTool[2]-beforeTool[2] != 1 || afterTool[4]-beforeTool[4] != 1 {
		t.Fatalf("unexpected tool event or wake count: before %v, after %v", beforeTool, afterTool)
	}
	var clean bool
	if err := pool.QueryRow(ctx, `SELECT position('Command report' in convert_from(outbox.payload,'UTF8'))=0
 FROM control_plane.outbox_events outbox JOIN control_plane.run_events event USING (event_id)
 WHERE event.ref=$1`, finished.Ref).Scan(&clean); err != nil || !clean {
		t.Fatal("outbox contains restricted data", err)
	}
	own, _, _, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: run.Ref})
	if err != nil || !slices.ContainsFunc(own, func(event entity.RunEvent) bool {
		if event.Ref != finished.Ref || event.ToolCall == nil {
			return false
		}
		detail, _ := event.ToolCall.SafeParameters[runtimecontract.UserActivityKey].(map[string]any)
		return detail["stdout"] == "Command report" && event.ToolCall.AuditRef == ""
	}) {
		t.Fatal("initiator lost command output", err)
	}
	verifyDiagnosticRoleChange(t, ctx, r, service, owner, project.Ref, run.Ref, source == "")
	verifyDiagnosticExpiry(t, ctx, r, service, owner, run.Ref)
	message := entity.RunMessage{Ref: "msg_activity_commentary", Phase: "COMMENTARY", Revision: 1, Text: "Проверяю текущую задачу.\n" + strings.Repeat("Длинный опубликованный текст. ", 200), Source: entity.MessageSource{Origin: "CALLBACK_CONTINUATION"}}
	lease.Message = &message
	beforeMessage := counts()
	first := execute(command.ReportExecutionProgress, progress, "message", nil, lease).Event
	if afterMessage := counts(); afterMessage[2]-beforeMessage[2] != 1 || afterMessage[4]-beforeMessage[4] != 2 {
		t.Fatalf("message lost run or platform wake: before %v, after %v", beforeMessage, afterMessage)
	}
	if first.Delta.Execution == nil || first.Delta.Execution.SessionRef == "" || first.Delta.Execution.TurnNumber != 1 || first.Delta.Execution.Attempt != 1 || first.Delta.Message == nil || first.Delta.Message.Text != message.Text {
		t.Fatal("published message lost exact pins or text")
	}
	if first.Delta.Message.Source.Origin != "ORDINARY" {
		t.Fatal("provider supplied source changed public message origin")
	}
	replay := execute(command.ReportExecutionProgress, progress, "message-replay", nil, lease).Event
	if replay.Ref != first.Ref || replay.Sequence != first.Sequence {
		t.Fatal("message replay appended duplicate")
	}
	message.Text = "changed immutable message"
	if _, err := service.Execute(ctx, command.Command{Kind: command.ReportExecutionProgress, Principal: progress, Mutation: value.Mutation{IdempotencyKey: "activity-message-mismatch"}, Payload: lease}); !errors.Is(err, errs.ErrIdempotencyReuse) {
		t.Fatalf("message mutation accepted: %v", err)
	}
	call := command.RunToolCallInput{
		LeaseRef: lease.LeaseRef, Fence: lease.Fence, Generation: lease.Generation,
		CallRef: "tcl_activity_pending", Tool: runtimecontract.NativeToolKindSleep, State: "RUNNING", Revision: 1,
		SafeParameters: map[string]any{"requested_duration_ms": 50},
	}
	started := execute(command.RecordRunToolCall, tool, "tool-started", nil, call).Event
	if started.ToolCall == nil || started.ToolCall.State != "RUNNING" || started.Delta.Execution == nil {
		t.Fatal("started tool projection missing")
	}
	fresh, err := service.GetRun(ctx, owner, run.Ref)
	if err != nil {
		t.Fatal(err)
	}
	execute(command.CancelRun, owner, "cancel", &fresh.Version, command.RunCommandInput{RunRef: run.Ref, Reason: "Synthetic activity cleanup"})
	events, _, _, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: run.Ref, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	var messageAt time.Time
	var inputFound, messageFound, closed bool
	for _, event := range events {
		if event.Delta.Message != nil {
			if event.Delta.Message.Source.Origin != "ORDINARY" {
				t.Fatal("ordinary owner or provider message was classified as callback")
			}
			inputFound = inputFound || event.Delta.Message.Phase == "USER" && event.Delta.Message.Text == "Owner input must remain visible."
			if event.Ref == first.Ref {
				messageFound = event.Delta.Message.Text == first.Delta.Message.Text
				messageAt = event.OccurredAt
			}
		}
		if event.ToolCall != nil && event.ToolCall.Ref == call.CallRef && event.ToolCall.State == "CANCELLED" {
			closed = event.ToolCall.Revision == 2 && event.Delta.Execution != nil && *event.Delta.Execution == *started.Delta.Execution
		}
	}
	if !inputFound || !messageFound || !closed {
		t.Fatalf("history incomplete: input=%t message=%t toolClosed=%t", inputFound, messageFound, closed)
	}
	works, total, _, err := service.ListLogicalWorks(ctx, owner, query.Filter{ResourceRef: run.Ref})
	if err != nil || total != 1 || len(works) != 1 || len(works[0].Sessions) != 1 ||
		works[0].Sessions[0].SessionRef != first.Delta.Execution.SessionRef ||
		!works[0].Sessions[0].LastMessageAt.Equal(messageAt) {
		t.Fatalf("logical work did not preserve the last visible message timestamp: count=%d err=%v", total, err)
	}
	terminalMeasurement := lease
	terminalMeasurement.Message = nil
	terminalMeasurement.ModelMeasurement = &measurement
	if _, err := service.Execute(ctx, command.Command{Kind: command.ReportExecutionProgress, Principal: progress, Mutation: value.Mutation{IdempotencyKey: "activity-terminal-measurement"}, Payload: terminalMeasurement}); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("terminal measurement receipt retained authority: %v", err)
	}
	terminalFinancial := lease
	terminalFinancial.Message = nil
	terminalFinancial.Financial = &entity.ProviderFinancialSummary{Observation: runtimecontract.ProviderFinancialObservation{Sequence: 1, State: "AVAILABLE", Windows: []runtimecontract.ProviderFinancialWindow{{UsedPercent: new(int32(100))}}, Credits: &runtimecontract.ProviderFinancialCredits{HasCredits: new(true), Balance: &balance}}}
	if _, err := service.Execute(ctx, command.Command{Kind: command.ReportExecutionProgress, Principal: progress, Mutation: value.Mutation{IdempotencyKey: "activity-finance-after-terminal"}, Payload: terminalFinancial}); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("terminal financial receipt retained authority: %v", err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.ReportExecutionProgress, Principal: progress, Mutation: value.Mutation{IdempotencyKey: "activity-message-after-terminal"}, Payload: lease}); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("terminal lease accepted message: %v", err)
	}
}

// verifyDiagnosticModelInput exercises multipart storage, exact callbacks and fresh authorized reads without an event or audit copy.
// verifyDiagnosticModelInput проверяет хранение по частям, точный callback и свежий авторизованный вход без копии в событиях и аудите.
func verifyDiagnosticModelInput(t *testing.T, ctx context.Context, service *serviceplatform.Service, owner, progress value.Principal, lease command.LeaseInput, runRef string, counts func() [5]int64) {
	t.Helper()
	payload := []byte(`{"messages":[{"role":"system","content":"` + strings.Repeat("diagnostic-control-marker ", 1400) + `"}],"apiKey":"[REDACTED]"}`)
	checksum := sha256.Sum256(payload)
	chunk := runtimecontract.ModelInputChunk{
		RequestRef: diagnosticFixtureRequestRef, Phase: "NORMAL", Kind: "primary", Status: "CAPTURED",
		OccurredAtMS: time.Now().UnixMilli(), TotalBytes: int64(len(payload)), SHA256: hex.EncodeToString(checksum[:]),
		Count: 2, Content: payload[:runtimecontract.ModelInputSnapshotChunkBytes],
	}
	lease.ModelInput = &chunk
	report := func(key string, input command.LeaseInput) error {
		_, err := service.Execute(ctx, command.Command{Kind: command.ReportExecutionProgress, Principal: progress,
			Mutation: value.Mutation{IdempotencyKey: "activity-diagnostic-" + key}, Payload: input})
		return err
	}
	before := counts()
	if err := report("first", lease); err != nil {
		t.Fatalf("diagnostic write failed: %v", err)
	}
	if err := report("exact-retry", lease); err != nil {
		t.Fatalf("diagnostic exact replay failed: %v", err)
	}
	filter := query.ModelInputFilter{RunRef: runRef, RequestRef: chunk.RequestRef}
	if _, err := service.GetRunModelInputs(ctx, owner, filter); !errors.Is(err, errs.ErrFreshAuthenticationRequired) {
		t.Fatalf("diagnostic read accepted a stale login: %v", err)
	}
	owner.CredentialAuthenticatedAt = time.Now().UTC()
	owner.CredentialACR = "component-interactive"
	owner.CredentialAMR = []string{"pwd"}
	read, err := service.GetRunModelInputs(ctx, owner, filter)
	if err != nil || read.Selected == nil || read.Selected.Status != "INCOMPLETE" || len(read.Part) != 0 {
		t.Fatalf("incomplete diagnostic disclosed partial content: status=%+v err=%v", read.Selected, err)
	}
	chunk.Index = 1
	chunk.Content = payload[runtimecontract.ModelInputSnapshotChunkBytes:]
	changed := chunk
	changed.SHA256 = strings.Repeat("b", 64)
	foreign := lease
	foreign.ModelInput = &changed
	if err := report("mismatched-manifest", foreign); !errors.Is(err, errs.ErrIdempotencyReuse) {
		t.Fatalf("mismatched diagnostic manifest was accepted: %v", err)
	}
	foreign = lease
	foreign.Fence = "foreign-diagnostic-fence"
	if err := report("foreign-fence", foreign); err == nil {
		t.Fatal("foreign runtime fence was accepted")
	}
	if err := report("second", lease); err != nil {
		t.Fatalf("second diagnostic part was rejected: %v", err)
	}
	read, err = service.GetRunModelInputs(ctx, owner, filter)
	if err != nil || read.Selected == nil || read.Selected.Status != "CAPTURED" || read.Selected.Provider != "synthetic" || read.Selected.Model != "gpt-5" || !bytes.Equal(read.Part, payload[:runtimecontract.ModelInputSnapshotChunkBytes]) {
		t.Fatalf("captured diagnostic first part was unavailable: %v", err)
	}
	filter.PartIndex = 1
	read, err = service.GetRunModelInputs(ctx, owner, filter)
	if err != nil || read.Selected == nil || read.Selected.SHA256 != chunk.SHA256 || !bytes.Equal(read.Part, chunk.Content) {
		t.Fatalf("captured diagnostic second part was unavailable: %v", err)
	}
	filter.PartIndex = 0
	filter.Formed = true
	read, err = service.GetRunModelInputs(ctx, owner, filter)
	if err != nil || read.Selected == nil || read.Selected.RuntimeRevisionRef == "" || !bytes.Contains(read.Part, []byte(`"promptSnapshot"`)) ||
		!bytes.Contains(read.Part, []byte(`"contextSnapshot"`)) || !bytes.Contains(read.Part, []byte(`"promptServiceTemplateRevision"`)) {
		t.Fatalf("historical Kodex assembly was unavailable: %v", err)
	}
	if _, err := service.GetRunModelInputs(ctx, progress, filter); err == nil {
		t.Fatal("ordinary runtime caller was able to read a snapshot")
	}
	if counts() != before {
		t.Fatal("sensitive diagnostic write changed an event, audit or playback record")
	}
}

// verifyDiagnosticRoleChange exercises the same interactive actor before and after a role
// downgrade, ensuring ordinary run visibility does not grant model-input or debug history reads.
// verifyDiagnosticRoleChange проверяет одного интерактивного субъекта до и после понижения роли.
// Доступ к обычной истории запуска сохраняется, а диагностическая лента и вход модели закрываются.
func verifyDiagnosticRoleChange(t *testing.T, ctx context.Context, repository *Repository, service *serviceplatform.Service, owner value.Principal, projectRef, runRef string, private bool) {
	t.Helper()
	input := port.ProofPrincipalInput{
		ExternalActorID: "20000000-0000-4000-8000-000000009261", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
		ExternalDisplayName: "Diagnostic role fixture", CallerWorkload: "control-api-gateway", Operation: "platform.query.run-model-inputs.get",
	}
	if _, err := repository.ResolveProofAuthority(ctx, input); !errors.Is(err, errs.ErrForbidden) {
		t.Fatal("unbound diagnostic actor gained authority", err)
	}
	subjects, _, err := service.ListAccessSubjects(ctx, owner, query.Filter{Query: input.ExternalDisplayName, Page: query.Page{Size: 20}}, "USER")
	if err != nil || len(subjects) != 1 {
		t.Fatal("diagnostic actor is missing", err)
	}
	admin, err := service.Execute(ctx, command.Command{Kind: command.AddPlatformMembership, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "activity-diagnostic-admin"}, Payload: command.PlatformMembershipInput{
			UserRef: subjects[0].Ref, Role: "ADMINISTRATOR", Active: true,
		}})
	if err != nil || admin.Membership == nil {
		t.Fatal("diagnostic administrator membership is missing", err)
	}
	if _, err := service.Execute(ctx, command.Command{Kind: command.AddMembership, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "activity-diagnostic-project-view"}, Payload: command.MembershipInput{
			ProjectRef: projectRef, UserRef: subjects[0].Ref, Permissions: []string{"VIEW"}, Active: true,
		}}); err != nil {
		t.Fatal("project viewer membership is missing", err)
	}
	operator := resolvedTestPrincipal(t, ctx, repository, input, "control-api-gateway")
	operator.CredentialAuthenticatedAt = time.Now().UTC()
	operator.CredentialACR = "component-interactive"
	operator.CredentialAMR = []string{"pwd"}
	filter := query.ModelInputFilter{RunRef: runRef, RequestRef: diagnosticFixtureRequestRef}
	if private {
		if snapshot, err := service.GetRunModelInputs(ctx, operator, filter); !errors.Is(err, errs.ErrNotFound) || snapshot.Selected != nil || len(snapshot.Part) != 0 {
			t.Fatal("administrator obtained model input from another user's private chat", err)
		}
		for _, debug := range []bool{false, true} {
			if events, _, _, err := service.ListRunEvents(ctx, operator, query.Filter{ResourceRef: runRef, Debug: debug}); !errors.Is(err, errs.ErrNotFound) || len(events) != 0 {
				t.Fatal("administrator obtained events from another user's private chat", err)
			}
		}
		return
	}
	if snapshot, err := service.GetRunModelInputs(ctx, operator, filter); err != nil || snapshot.Selected == nil || snapshot.Selected.Status != "CAPTURED" || len(snapshot.Part) == 0 {
		t.Fatal("scoped administrator could not read the captured snapshot", err)
	}
	history := query.Filter{ResourceRef: runRef, Debug: true}
	if events, _, _, err := service.ListRunEvents(ctx, operator, history); err != nil || !slices.ContainsFunc(events, func(event entity.RunEvent) bool {
		return event.Delta.ModelMeasurement != nil
	}) {
		t.Fatal("scoped administrator could not read the recorded model diagnostic", err)
	}
	for _, debug := range []bool{false, true} {
		events, _, _, err := service.ListRunEvents(ctx, operator, query.Filter{ResourceRef: runRef, Debug: debug})
		if err != nil || !slices.ContainsFunc(events, func(event entity.RunEvent) bool {
			if event.ToolCall == nil || event.ToolCall.Ref != "tcl_activity_detail" {
				return false
			}
			parameters := event.ToolCall.SafeParameters
			return parameters["activityRestricted"] == true && parameters[runtimecontract.UserActivityKey] == nil && parameters["workspaceActivity"] == nil
		}) {
			t.Fatal("another user received restricted details", err)
		}
	}
	version := admin.Membership.Version
	if _, err := service.Execute(ctx, command.Command{Kind: command.ChangePlatformMembership, Principal: owner,
		Mutation: value.Mutation{IdempotencyKey: "activity-diagnostic-member", ExpectedVersion: &version}, Payload: command.PlatformMembershipInput{
			MembershipRef: admin.Membership.Ref, Role: "MEMBER", Active: true,
		}}); err != nil {
		t.Fatal("diagnostic actor role did not change", err)
	}
	if snapshot, err := service.GetRunModelInputs(ctx, operator, filter); !errors.Is(err, errs.ErrForbidden) || snapshot.Selected != nil || len(snapshot.Part) != 0 {
		t.Fatal("downgraded actor retained protected model-input access", err)
	}
	if events, _, _, err := service.ListRunEvents(ctx, operator, history); !errors.Is(err, errs.ErrForbidden) || len(events) != 0 {
		t.Fatal("downgraded actor retained diagnostic history access", err)
	}
	history.Debug = false
	events, _, _, err := service.ListRunEvents(ctx, operator, history)
	if err != nil || len(events) == 0 {
		t.Fatal("downgraded actor lost ordinary project history", err)
	}
	for _, event := range events {
		if event.Delta.ModelMeasurement != nil {
			t.Fatal("ordinary project history included a model diagnostic")
		}
	}
}

// TestChatModelRequestStatus checks both pre-token and interrupted attempts without carrying diagnostic data.
// TestChatModelRequestStatus проверяет отказы до и после начала ответа без передачи диагностики.
func TestChatModelRequestStatus(t *testing.T) {
	var zero int64
	for _, failure := range []string{"STREAM_CLOSED", "TRANSPORT", "", "PRIVATE_MARKER"} {
		input := runtimecontract.ModelMeasurement{Ref: diagnosticFixtureRequestRef, Source: "HTTP_REQUEST", Phase: "NORMAL", Outcome: "FAILED", Failure: failure, Completeness: "PARTIAL", DurationMS: &zero}
		if failure == "STREAM_CLOSED" {
			input.TTFTMS = &zero
		}
		event := entity.RunEvent{Type: "TURN_PROGRESS", Delta: entity.RunEventDelta{ModelMeasurement: &input, Execution: &entity.RunEventExecution{}}}
		projectChatEvent(&event)
		status := event.ModelRequestStatus
		if event.Delta.ModelMeasurement != nil || (status == nil) != (failure == "PRIVATE_MARKER") {
			t.Fatal("ordinary history included a diagnostic or an invalid status")
		}
		if status != nil && (status.Phase != "NORMAL" || status.Outcome != "FAILED" || status.Failure != failure || status.Started != (input.TTFTMS != nil)) {
			t.Fatal("invalid request state")
		}
		event.Delta.ModelMeasurement = &input
		event.Delta.Execution = nil
		projectChatEvent(&event)
		if event.ModelRequestStatus != nil {
			t.Fatal("status without execution")
		}
	}
}

// TestChatTimeoutProjection keeps the live status readable during an upgrade while preserving the original cause for diagnostics.
// TestChatTimeoutProjection сохраняет читаемость статуса при обновлении и исходную причину для диагностики.
func TestChatTimeoutProjection(t *testing.T) {
	var zero int64
	for _, failure := range []string{"FIRST_DELTA_TIMEOUT", "IDLE_TIMEOUT", "REQUEST_TIMEOUT", "TURN_DEADLINE", "TIMEOUT"} {
		input := runtimecontract.ModelMeasurement{Ref: diagnosticFixtureRequestRef, Source: "HTTP_REQUEST", Phase: "NORMAL", Outcome: "FAILED", Failure: failure, Completeness: "PARTIAL", DurationMS: &zero}
		if failure == "IDLE_TIMEOUT" {
			input.TTFTMS = &zero
		}
		event := entity.RunEvent{Type: "TURN_PROGRESS", Delta: entity.RunEventDelta{ModelMeasurement: &input, Execution: &entity.RunEventExecution{}}}
		projectChatEvent(&event)
		status := event.ModelRequestStatus
		if status == nil || status.Failure != "TIMEOUT" || status.Started != (input.TTFTMS != nil) || input.Failure != failure || event.Delta.ModelMeasurement != nil {
			t.Errorf("unexpected chat status for %s", failure)
		}
	}
}

// queryExpiredInputFixture ages a copy of the exact request without modifying the original parts.
// queryExpiredInputFixture создаёт просроченную копию выбранного запроса без изменения исходных частей.
//
//go:embed testdata/sql/model_input_expiry_fixture.sql
var queryExpiredInputFixture string

// queryInputRetentionCounts distinguishes logical expiry from physical cleanup in one test run.
// queryInputRetentionCounts отличает истечение срока от удаления данных в одном тестовом запуске.
//
//go:embed testdata/sql/model_input_expiry_counts.sql
var queryInputRetentionCounts string

// verifyDiagnosticExpiry checks that expired content cannot be listed or reconstructed from a
// runtime revision even before cleanup. The current two-part request must survive both sweeps.
// verifyDiagnosticExpiry проверяет, что ещё до очистки истёкший запрос нельзя увидеть в списке
// или восстановить из редакции исполнения. Обе части действующего запроса должны пережить две очистки.
func verifyDiagnosticExpiry(t *testing.T, ctx context.Context, repository *Repository, service *serviceplatform.Service, owner value.Principal, runRef string) {
	t.Helper()
	expired := "request_" + strings.Repeat("e", 48)
	if tag, err := repository.pool.Exec(ctx, queryExpiredInputFixture, runRef, diagnosticFixtureRequestRef, expired); err != nil || tag.RowsAffected() != 2 {
		t.Fatal("failed to prepare expired diagnostic parts", err)
	}
	owner.CredentialAuthenticatedAt = time.Now().UTC()
	owner.CredentialACR = "component-interactive"
	owner.CredentialAMR = []string{"pwd"}
	list, err := service.GetRunModelInputs(ctx, owner, query.ModelInputFilter{RunRef: runRef})
	if err != nil || len(list.Items) != 1 || list.Items[0].RequestRef != diagnosticFixtureRequestRef || list.HasMore || len(list.Part) != 0 {
		t.Fatal("expired diagnostic appeared in the request list", err)
	}
	for _, formed := range []bool{false, true} {
		response, err := service.GetRunModelInputs(ctx, owner, query.ModelInputFilter{RunRef: runRef, RequestRef: expired, Formed: formed})
		if !errors.Is(err, errs.ErrNotFound) || response.Selected != nil || len(response.Part) != 0 {
			t.Fatalf("expired input returned before cleanup (formed=%t): %v", formed, err)
		}
	}
	for range 2 {
		if err := repository.CleanupExpiredModelInputSnapshots(ctx); err != nil {
			t.Fatal(err)
		}
		var current, stale int
		if err := repository.pool.QueryRow(ctx, queryInputRetentionCounts, runRef, diagnosticFixtureRequestRef, expired).Scan(&current, &stale); err != nil || current != 2 || stale != 0 {
			t.Fatalf("cleanup kept %d active and %d expired diagnostic parts: %v", current, stale, err)
		}
	}
}
