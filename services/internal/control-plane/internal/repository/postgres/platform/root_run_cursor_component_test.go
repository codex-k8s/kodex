package platform

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// TestRootRunCursorComponent checks root graph and event cursors with exact child eligibility,
// canonical ordering and concurrent snapshot consistency without elevating child permissions.
// TestRootRunCursorComponent проверяет курсоры корневого графа и событий с точной допустимостью
// дочерних запусков, каноническим порядком и согласованностью конкурентных снимков без повышения
// дочерних полномочий.
func TestRootRunCursorComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	r, service, owner, worker, err := newRunComponentFixture(t, ctx, pool, true)
	if err != nil {
		t.Fatal(err)
	}
	configureComponentArtifactScanner(t, r)
	execute := func(kind command.Kind, actor value.Principal, key string, payload any, version *int64) command.Result {
		t.Helper()
		result, err := service.Execute(ctx, command.Command{Kind: kind, Principal: actor, Mutation: value.Mutation{IdempotencyKey: "root-cursor-" + key, ExpectedVersion: version}, Payload: payload})
		if err != nil {
			t.Fatalf("%s %s: %v", kind, key, err)
		}
		return result
	}
	project := execute(command.CreateProject, owner, "project", command.ProjectInput{Name: "Root cursor", Language: "en"}, nil).Project
	manager := createLifecycleAgent(t, ctx, service, owner, project.Ref, "root-cursor-manager", "Manager")
	manager = *execute(command.ChangeAgentCapability, owner, "delegate-capability", command.AgentBindingInput{AgentRef: manager.Ref, BindingRef: "platform.run.delegate", Enabled: true}, &manager.Version).Agent
	manager = *execute(command.ChangeAgentCapability, owner, "file-capability", command.AgentBindingInput{AgentRef: manager.Ref, BindingRef: "platform.artifact.manage", Enabled: true}, &manager.Version).Agent
	specialist := createLifecycleAgent(t, ctx, service, owner, project.Ref, "root-cursor-specialist", "Specialist")
	// Use a shared run to test exact grants. Private employee chats have a separate author-only boundary.
	// Проверяем точечные права на общем запуске. У личного чата сотрудника доступ дополнительно ограничен автором.
	root := execute(command.LaunchRun, owner, "launch", command.LaunchRunInput{ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: manager.Ref}, Source: "INTEGRATION", Task: "Delegate two bounded tasks."}, nil).Run
	claimed := execute(command.ClaimExecution, worker, "claim", command.LeaseInput{WorkloadInstance: "root-cursor-worker", Limit: 1}, nil).RuntimeItems
	if len(claimed) != 1 || stringMap(claimed[0], "runRef") != root.Ref {
		t.Fatal("exact root lease missing")
	}
	lease := claimed[0]
	children := make([]entity.Run, 0, 2)
	for _, key := range []string{"first", "second"} {
		delegated := execute(command.DelegateExecution, worker, key, command.DelegateInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), TargetAgentRef: specialist.Ref, Task: "Bounded " + key}, nil)
		if delegated.Run == nil || delegated.Graph == nil {
			t.Fatal("delegation snapshot missing")
		}
		currentRoot, err := service.GetRun(ctx, owner, root.Ref)
		if err != nil {
			t.Fatal(err)
		}
		if delegated.Graph.RunRef != root.Ref || delegated.Graph.Sequence != currentRoot.EventSequence || delegated.Graph.Revision != currentRoot.GraphRevision || delegated.Run.Ref == root.Ref || delegated.Run.RootRunRef != root.Ref || delegated.Run.EventSequence != 0 {
			t.Fatalf("delegation mixed child identity and root cursor: child=%s own=%d graph=%d/%d root=%d/%d", delegated.Run.Ref, delegated.Run.EventSequence, delegated.Graph.Sequence, delegated.Graph.Revision, currentRoot.EventSequence, currentRoot.GraphRevision)
		}
		children = append(children, *delegated.Run)
	}
	assertRead := func(t *testing.T, child entity.Run) int64 {
		t.Helper()
		currentRoot, rootGraph, err := service.GetRunGraph(ctx, owner, root.Ref)
		if err != nil {
			t.Fatal(err)
		}
		read, graph, err := service.GetRunGraph(ctx, owner, child.Ref)
		if err != nil {
			t.Fatal(err)
		}
		if read.Ref != child.Ref || read.SessionRef != child.SessionRef || read.ParentRunRef != child.ParentRunRef || read.Version != child.Version || read.State != child.State || read.EventSequence != child.EventSequence || read.GraphRevision != child.GraphRevision {
			t.Fatal("root cursor changed the child Run projection")
		}
		if graph.RunRef != root.Ref || graph.Sequence != rootGraph.Sequence || graph.Revision != rootGraph.Revision || graph.Sequence != currentRoot.EventSequence || graph.Sequence <= 0 {
			t.Fatal("child graph did not use the exact root snapshot cursor")
		}
		for _, limit := range []int64{500, graph.Sequence, 1} {
			after := int64(0)
			for {
				events, sequence, complete, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: child.Ref, AfterSequence: after, Limit: int32(limit)})
				if err != nil || sequence != graph.Sequence || len(events) == 0 {
					t.Fatalf("root event page cursor: limit=%d after=%d current=%d want=%d err=%v", limit, after, sequence, graph.Sequence, err)
				}
				for _, event := range events {
					if event.RunRef != root.Ref || event.Sequence != after+1 {
						t.Fatal("event page lost canonical root ordering")
					}
					after = event.Sequence
				}
				if complete != (after == graph.Sequence) {
					t.Fatal("event page completeness does not match the root cursor")
				}
				if complete {
					break
				}
			}
		}
		tail, sequence, complete, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: child.Ref, AfterSequence: graph.Sequence, Limit: 1})
		if err != nil || len(tail) != 0 || sequence != graph.Sequence || !complete {
			t.Fatal("empty tail lost the root cursor/completeness")
		}
		return graph.Sequence
	}
	t.Run("child-and-sibling-root-pages", func(t *testing.T) {
		_, graph, err := service.GetRunGraphSnapshot(ctx, owner, root.Ref)
		if err != nil || len(graph.Runs) != len(children)+1 {
			t.Fatal("bounded shared-root snapshots missing", err)
		}
		for _, item := range graph.Runs {
			if item.RootRunRef != root.Ref || item.ProjectRef != project.Ref || item.SessionReadiness == nil || item.SessionReadiness.SessionRef != item.SessionRef {
				t.Fatal("owner child/storage snapshot binding mismatch")
			}
		}
		for _, child := range children {
			assertRead(t, child)
		}
		if children[0].SessionRef == children[1].SessionRef || children[0].Ref == children[1].Ref {
			t.Fatal("siblings lost independent execution identity")
		}
	})
	t.Run("logical-work-catalog", func(t *testing.T) {
		filter := query.Filter{ProjectRef: project.Ref, MineOnly: true, Query: specialist.Name, States: []string{"RUNNING"}, Page: query.Page{Size: 1}}
		items, total, next, err := service.ListLogicalWorks(ctx, owner, filter)
		if err != nil || len(items) != 1 || total != 1 || next != "" {
			t.Fatalf("logical work search: got %d items total=%d next=%t err=%v", len(items), total, next != "", err)
		}
		item := items[0]
		if item.RootRunRef != root.Ref || item.LatestRunRef != root.Ref || item.Target.Ref != manager.Ref ||
			len(item.ExecutionRootRefs) != 1 || len(item.Sessions) != 3 {
			t.Fatalf("logical work split same root or merged two sessions of the same role: %+v", item)
		}
		var found int
		for _, session := range item.Sessions {
			if session.AgentRef == specialist.Ref {
				found++
			}
		}
		if found != 2 {
			t.Fatal("two real sessions of the same employee were not independently addressable")
		}
		byChild, total, _, err := service.ListLogicalWorks(ctx, owner, query.Filter{ProjectRef: project.Ref, ResourceRef: children[1].Ref})
		if err != nil || len(byChild) != 1 || total != 1 || byChild[0].RootRunRef != root.Ref {
			t.Fatalf("direct child route did not resolve its stable work: total=%d err=%v", total, err)
		}
		for _, work := range []entity.LogicalWork{item, byChild[0]} {
			if len(work.Sessions) != 3 || work.Sessions[0].SessionRef != children[1].SessionRef ||
				work.Sessions[0].TitleOrdinal != 2 || work.Sessions[1].SessionRef != children[0].SessionRef ||
				work.Sessions[1].TitleOrdinal != 1 || work.Sessions[2].TitleOrdinal != 1 {
				t.Fatal("logical session order depends on the work route or activity order")
			}
		}
		debug, debugSequence, _, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: root.Ref, Limit: 500, Debug: true})
		if err != nil || len(debug) == 0 || debugSequence <= 0 {
			t.Fatalf("owner debug page unavailable: %v", err)
		}
		ordinary, ordinarySequence, _, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: root.Ref, Limit: 500})
		if err != nil || ordinarySequence != debugSequence || len(ordinary) != len(debug) {
			t.Fatalf("ordinary page lost diagnostic offsets: %v", err)
		}
	})
	t.Run("foreign-project-denied", func(t *testing.T) {
		foreign := execute(command.CreateProject, owner, "foreign-project", command.ProjectInput{Name: "Foreign root cursor", Language: "en"}, nil).Project
		signed := owner
		signed.ProjectRef = gateTestProjectID(t, ctx, r, owner, foreign.Ref)
		for _, child := range children {
			if _, _, err := service.GetRunGraph(ctx, signed, child.Ref); !errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden) {
				t.Fatalf("foreign project read child graph: %v", err)
			}
			if _, _, _, err := service.ListRunEvents(ctx, signed, query.Filter{ResourceRef: child.Ref, Limit: 1}); !errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden) {
				t.Fatalf("foreign project read child events: %v", err)
			}
		}
	})
	var messageReader value.Principal
	t.Run("exact-child-eligibility", func(t *testing.T) {
		reader := contextProjectReader(t, ctx, r, service, owner, project.Ref, "root-cursor-reader")
		messageReader = reader
		actor, err := r.ResolvePrincipal(ctx, reader)
		if err != nil {
			t.Fatal(err)
		}
		readerScope, err := r.resolveScope(ctx, actor)
		if err != nil {
			t.Fatal(err)
		}
		var membershipPermissions []string
		if err := pool.QueryRow(ctx, queryQueriesProjectActionPermissionsSelectMembershipsOrganizationIdRef,
			readerScope.organizationID, project.Ref, readerScope.actorID).Scan(&membershipPermissions); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("exact-resource fixture unexpectedly has membership presentation: %v", err)
		}
		assertOpenOnly := func(actions []string) {
			t.Helper()
			if len(actions) != 1 || actions[0] != "OPEN" {
				t.Fatalf("read-only projection gained mutation actions: %v", actions)
			}
		}
		assertPublicRead := func(ref string) {
			t.Helper()
			run, graph, err := service.GetRunGraph(ctx, reader, ref)
			if err != nil || run.Ref != ref || graph.RunRef != root.Ref || graph.Sequence <= 0 {
				t.Fatalf("exact-resource public graph denied or mixed identity: %v", err)
			}
			assertOpenOnly(run.NextActions)
			nodes := make(map[string]bool)
			for _, node := range graph.Nodes {
				assertOpenOnly(node.NextActions)
				if node.RunRef != ref || len(node.ChildRunRefs) != 0 || node.CallbackSummary != "" {
					t.Fatal("partial graph exposed a sibling node, child link or callback summary")
				}
				nodes[node.Ref] = true
			}
			if len(graph.Nodes) == 0 || len(run.ArtifactRefs) != 0 || len(run.GateRefs) != 0 {
				t.Fatal("partial graph lost its own node or exposed aggregate graph links")
			}
			for _, edge := range graph.Edges {
				if !nodes[edge.SourceNodeRef] || !nodes[edge.TargetNodeRef] {
					t.Fatal("partial graph exposed a cross-run link")
				}
			}
			events, sequence, complete, err := service.ListRunEvents(ctx, reader, query.Filter{ResourceRef: ref, Limit: 500})
			if err != nil || sequence != graph.Sequence || len(events) == 0 || !complete {
				t.Fatalf("exact-resource public events denied or mixed root cursor: %v", err)
			}
			var cursor int64
			var visible, redacted int
			for _, event := range events {
				if event.Sequence != cursor+1 || event.Delta.Run.EventSequence != event.Sequence {
					t.Fatal("restricted history lost its contiguous cursor")
				}
				cursor = event.Sequence
				if strings.HasPrefix(event.Ref, redactedRunHistoryEventRefPrefix) {
					redacted++
					if event.Delta.Message != nil || event.Delta.Node != nil || event.Delta.Execution != nil ||
						event.Delta.Edge != nil || event.Delta.ModelMeasurement != nil || event.ToolCall != nil ||
						event.Summary != " " || event.Progress != "" || !event.OccurredAt.Equal(time.Unix(0, 0)) {
						t.Fatal("redacted position exposed event content or timestamp")
					}
					continue
				}
				visible++
				if ref == root.Ref {
					assertOpenOnly(event.Delta.Run.NextActions)
				} else if len(event.Delta.Run.NextActions) != 0 {
					t.Fatal("child-only reader received root actions")
				}
				if event.Delta.Run.ResultSummary != "" || len(event.Delta.Run.ArtifactRefs) != 0 || len(event.Delta.Run.GateRefs) != 0 ||
					event.Delta.Run.Usage.TotalTokens != 0 {
					t.Fatal("partial history exposed aggregate results")
				}
				if edge := event.Delta.Edge; edge != nil && (!nodes[edge.SourceNodeRef] || !nodes[edge.TargetNodeRef]) {
					t.Fatal("partial history exposed a cross-run link")
				}
				if event.Delta.Node != nil {
					assertOpenOnly(event.Delta.Node.NextActions)
					if event.Delta.Node.RunRef != ref || len(event.Delta.Node.ChildRunRefs) != 0 {
						t.Fatal("partial history exposed a hidden session")
					}
				}
				if event.Delta.Gate != nil && len(event.Delta.Gate.NextActions) != 0 {
					t.Fatal("read-only event gained gate actions")
				}
			}
			if visible == 0 || redacted == 0 || cursor != graph.Sequence {
				t.Fatal("restricted history did not retain both visible and redacted positions")
			}
		}
		readEligible := func(ref string) (entity.Run, entity.RunGraph, error) {
			t.Helper()
			tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			run, err := r.readRunWithIncidents(ctx, tx, readerScope, ref)
			if err != nil {
				return entity.Run{}, entity.RunGraph{}, err
			}
			graph, err := readRootRunGraphCursor(ctx, tx, readerScope, run)
			return run, graph, err
		}
		assertDenied := func(ref string) {
			t.Helper()
			if _, _, err := readEligible(ref); !errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden) {
				t.Fatalf("exact requested Run eligibility bypassed: %v", err)
			}
			if _, _, err := service.GetRunGraph(ctx, reader, ref); !errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden) {
				t.Fatalf("exact run eligibility bypassed for graph: %v", err)
			}
			if _, _, _, err := service.ListRunEvents(ctx, reader, query.Filter{ResourceRef: ref, Limit: 1}); !errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden) {
				t.Fatalf("exact run eligibility bypassed for events: %v", err)
			}
		}
		rootBinding := receiptAccessBinding(t, ctx, service, owner, actor.ActorID, "root-cursor-exact-root", []string{"run.view"}, entity.AccessScope{Kind: "RESOURCE_INSTANCE", ProjectRef: project.Ref, ResourceKind: "RUN", ResourceRef: root.Ref})
		if _, _, err := readEligible(root.Ref); err != nil {
			t.Fatalf("root-only reader lost its exact eligibility: %v", err)
		}
		assertPublicRead(root.Ref)
		if _, _, _, err := service.ListRunEvents(ctx, reader, query.Filter{ResourceRef: root.Ref, Limit: 1, Debug: true}); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("non-owner reader received debug events: %v", err)
		}
		work, total, _, err := service.ListLogicalWorks(ctx, reader, query.Filter{ProjectRef: project.Ref, ResourceRef: root.Ref})
		if err != nil || total != 1 || len(work) != 1 || len(work[0].Sessions) != 1 || work[0].Sessions[0].SessionRef != root.SessionRef {
			t.Fatalf("root-only reader gained hidden sibling sessions: works=%d total=%d err=%v", len(work), total, err)
		}
		if _, _, _, err := service.ListLogicalWorks(ctx, reader, query.Filter{ProjectRef: project.Ref, ResourceRef: root.Ref, MineOnly: true}); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("exact work selection accepted a contradictory selector: %v", err)
		}
		if _, _, err := service.GetRunGraphSnapshot(ctx, reader, root.Ref); !errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("full websocket snapshot accepted hidden sibling: %v", err)
		}
		assertDenied(children[0].Ref)
		secondOnly := receiptAccessBinding(t, ctx, service, owner, actor.ActorID, "root-cursor-visible-second", []string{"run.view"},
			entity.AccessScope{Kind: "RESOURCE_INSTANCE", ProjectRef: project.Ref, ResourceKind: "RUN", ResourceRef: children[1].Ref})
		partial, count, _, err := service.ListLogicalWorks(ctx, reader, query.Filter{ProjectRef: project.Ref, ResourceRef: children[1].Ref})
		if err != nil || count != 1 || len(partial) != 1 || len(partial[0].Sessions) != 2 ||
			partial[0].Sessions[0].SessionRef != children[1].SessionRef || partial[0].Sessions[0].TitleOrdinal != 1 {
			t.Fatal("a hidden earlier session affected the visible ordinal", err)
		}
		execute(command.RevokeAccessBinding, owner, "revoke-visible-second", command.AccessBindingInput{BindingRef: secondOnly.Ref}, &secondOnly.Version)
		if _, _, _, err := service.ListLogicalWorks(ctx, reader, query.Filter{ProjectRef: project.Ref, ResourceRef: children[1].Ref}); !errors.Is(err, errs.ErrNotFound) {
			t.Fatal("revoked session still resolves the work", err)
		}
		execute(command.RevokeAccessBinding, owner, "revoke-root-reader", command.AccessBindingInput{BindingRef: rootBinding.Ref}, &rootBinding.Version)
		assertDenied(root.Ref)
		if _, _, _, err := service.ListLogicalWorks(ctx, reader, query.Filter{ProjectRef: project.Ref, ResourceRef: root.Ref}); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("exact work lookup did not hide lost authorization: %v", err)
		}
		childBinding := receiptAccessBinding(t, ctx, service, owner, actor.ActorID, "root-cursor-exact-child", []string{"run.view"}, entity.AccessScope{Kind: "RESOURCE_INSTANCE", ProjectRef: project.Ref, ResourceKind: "RUN", ResourceRef: children[0].Ref})
		assertDenied(root.Ref)
		assertDenied(children[1].Ref)
		assertPublicRead(children[0].Ref)
		foreign := reader
		foreign.AuthorityTenant = "90000000-0000-4000-8000-000000000001"
		if _, _, err := service.GetRunGraph(ctx, foreign, children[0].Ref); !errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("foreign organization gained graph: %v", err)
		}
		if _, _, _, err := service.ListRunEvents(ctx, foreign, query.Filter{ResourceRef: children[0].Ref, Limit: 1}); !errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("foreign organization gained events: %v", err)
		}
		otherProject := execute(command.CreateProject, owner, "reader-foreign-project", command.ProjectInput{Name: "Reader foreign project", Language: "en"}, nil).Project
		signed := reader
		signed.ProjectRef = gateTestProjectID(t, ctx, r, owner, otherProject.Ref)
		if _, _, err := service.GetRunGraph(ctx, signed, children[0].Ref); !errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("foreign signed scope gained graph: %v", err)
		}
		if _, _, _, err := service.ListRunEvents(ctx, signed, query.Filter{ResourceRef: children[0].Ref, Limit: 1}); !errors.Is(err, errs.ErrNotFound) && !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("foreign signed scope gained events: %v", err)
		}
		child, graph, err := readEligible(children[0].Ref)
		if err != nil || child.Ref != children[0].Ref || graph.RunRef != root.Ref || graph.Sequence <= 0 {
			t.Fatalf("child-only reader gained an extra root eligibility gate: %v", err)
		}
		if len(child.NextActions) != 1 || child.NextActions[0] != "OPEN" {
			t.Fatal("root cursor gave a read-only child extra mutation permissions")
		}
		execute(command.RevokeAccessBinding, owner, "revoke-child-reader", command.AccessBindingInput{BindingRef: childBinding.Ref}, &childBinding.Version)
		assertDenied(children[0].Ref)
	})
	t.Run("trusted-lineage-and-repeatable-snapshot", func(t *testing.T) {
		resolved, err := r.ResolvePrincipal(ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		current, err := r.resolveScope(ctx, resolved)
		if err != nil {
			t.Fatal(err)
		}
		tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		child, err := r.readRunWithIncidents(ctx, tx, current, children[0].Ref)
		if err != nil {
			t.Fatal(err)
		}
		before, err := readRootRunGraphCursor(ctx, tx, current, child)
		if err != nil {
			t.Fatal(err)
		}
		wrong := child
		wrong.RootRunRef = children[1].Ref
		if _, err := readRootRunGraphCursor(ctx, tx, current, wrong); !errors.Is(err, errs.ErrUnavailable) {
			t.Fatal("mismatched root lineage accepted")
		}
		foreign := current
		foreign.organizationID = "90000000-0000-4000-8000-000000000001"
		if _, err := readRootRunGraphCursor(ctx, tx, foreign, child); !errors.Is(err, errs.ErrUnavailable) {
			t.Fatal("foreign organization root accepted")
		}
		// Owner-команда фиксирует событие в другой транзакции после создания
		// snapshot. Тот же RR reader не должен смешивать старые строки и новый cursor.
		toolWorker := worker
		toolWorker.Permission = "platform.runtime.tool-call.record"
		execute(command.RecordRunToolCall, toolWorker, "concurrent-event", command.RunToolCallInput{LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: runtimeRevisionMapInt64(lease, "generation"), CallRef: "tcl_root_cursor_snapshot", Tool: "delegate_agent", CapabilityRef: "platform.run.delegate", State: "RUNNING", Revision: 1, SafeParameters: map[string]any{}}, nil)
		after, err := readRootRunGraphCursor(ctx, tx, current, child)
		if err != nil || after.Sequence != before.Sequence || after.Revision != before.Revision {
			t.Fatal("root cursor escaped the RepeatableRead snapshot")
		}
		fresh, err := service.GetRun(ctx, owner, root.Ref)
		if err != nil || fresh.EventSequence <= before.Sequence {
			t.Fatal("concurrent writer did not advance the authoritative root")
		}
		for _, debug := range []bool{false, true} {
			events, sequence, _, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: root.Ref, Limit: 500, Debug: debug})
			if err != nil || sequence != fresh.EventSequence {
				t.Fatalf("diagnostic access changed the event cursor: debug=%t err=%v", debug, err)
			}
			found := false
			for _, event := range events {
				if event.ToolCall != nil && event.ToolCall.Ref == "tcl_root_cursor_snapshot" {
					found = true
					if (event.ToolCall.AuditRef != "") != debug {
						t.Fatalf("tool audit reference visibility does not match debug=%t", debug)
					}
				}
			}
			if !found {
				t.Fatalf("tool state missing in debug=%t projection", debug)
			}
		}
	})
	t.Run("active-work-message-delivery", func(t *testing.T) {
		testActiveWorkMessageDelivery(t, ctx, service, owner, worker, *root, children[0], lease)
	})
	t.Run("work-message-target-access-revoked-before-claim", func(t *testing.T) {
		subject, err := r.ResolvePrincipal(ctx, messageReader)
		if err != nil {
			t.Fatal(err)
		}
		receiptAccessBinding(t, ctx, service, owner, subject.ActorID, "message-reader-root-view", []string{"run.view"},
			entity.AccessScope{Kind: "RESOURCE_INSTANCE", ProjectRef: project.Ref, ResourceKind: "RUN", ResourceRef: root.Ref})
		targetBinding := receiptAccessBinding(t, ctx, service, owner, subject.ActorID, "message-reader-target-launch", []string{"agent.launch"},
			entity.AccessScope{Kind: "RESOURCE_INSTANCE", ProjectRef: project.Ref, ResourceKind: "AGENT", ResourceRef: manager.Ref})
		testWorkMessageRevocation(t, ctx, service, messageReader, worker, *root, lease, func() {
			execute(command.RevokeAccessBinding, owner, "revoke-message-target", command.AccessBindingInput{BindingRef: targetBinding.Ref}, &targetBinding.Version)
		})
	})
	t.Run("work-message-file-preflight-and-delivery", func(t *testing.T) {
		childLease := claimComponentExecution(t, ctx, service, worker, children[0].Ref, "root-cursor-file-recipient")
		testWorkMessageAttachments(t, ctx, r, service, owner, worker, *root, children[0], lease, childLease, func() {
			manager = *execute(command.ChangeAgentCapability, owner, "disable-file-capability",
				command.AgentBindingInput{AgentRef: manager.Ref, BindingRef: "platform.artifact.manage", Enabled: false}, &manager.Version).Agent
		})
	})
	t.Run("terminal-cursor", func(t *testing.T) {
		current, err := service.GetRun(ctx, owner, root.Ref)
		if err != nil {
			t.Fatal(err)
		}
		execute(command.CancelRun, owner, "cancel", command.RunCommandInput{RunRef: root.Ref}, &current.Version)
		for _, child := range children {
			terminal, err := service.GetRun(ctx, owner, child.Ref)
			if err != nil || terminal.State != "CANCELLED" {
				t.Fatal("child did not enter authoritative terminal state")
			}
			first := assertRead(t, terminal)
			if second := assertRead(t, terminal); second != first {
				t.Fatal("read changed the terminal root cursor")
			}
		}
	})
	var independent *entity.Run
	t.Run("logical-work-cursor", func(t *testing.T) {
		independent = execute(command.LaunchRun, owner, "independent-work", command.LaunchRunInput{
			ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: manager.Ref}, Task: "Start a distinct work.",
		}, nil).Run
		filter := query.Filter{ProjectRef: project.Ref, Page: query.Page{Size: 1}}
		items, total, next, err := service.ListLogicalWorks(ctx, owner, filter)
		if err != nil || len(items) != 1 || items[0].RootRunRef != independent.Ref || total != 2 || next == "" {
			t.Fatalf("first work page lost the total or cursor: total=%d err=%v", total, err)
		}
		filter.Page.Token = next
		items, total, next, err = service.ListLogicalWorks(ctx, owner, filter)
		if err != nil || len(items) != 1 || items[0].RootRunRef != root.Ref || total != 2 || next != "" {
			t.Fatalf("second work page duplicated a root or lost total: total=%d err=%v", total, err)
		}
	})
	t.Run("logical-work-continuation-and-retry", func(t *testing.T) {
		if independent == nil {
			t.Fatal("independent work fixture is absent")
		}
		claims := execute(command.ClaimExecution, worker, "claim-independent", command.LeaseInput{WorkloadInstance: "root-cursor-worker", Limit: 1}, nil).RuntimeItems
		if len(claims) != 1 || stringMap(claims[0], "runRef") != independent.Ref {
			t.Fatal("independent work lease is absent")
		}
		assertStable := func(technicalRef string, count int) {
			t.Helper()
			work, total, _, err := service.ListLogicalWorks(ctx, owner, query.Filter{ProjectRef: project.Ref, ResourceRef: technicalRef})
			if err != nil || len(work) != 1 || total != 1 || work[0].RootRunRef != independent.Ref ||
				work[0].LatestRunRef != technicalRef || len(work[0].ExecutionRootRefs) != count ||
				len(work[0].Sessions) != 1 || work[0].Sessions[0].SessionRef != independent.SessionRef {
				t.Fatalf("logical work lost continuity across physical roots: count=%d err=%v", count, err)
			}
			active := ""
			switch work[0].State {
			case "RUNNING", "QUEUED", "CANCELLING", "WAITING_HUMAN":
				active = technicalRef
			}
			if work[0].EarliestActiveRootRef != active {
				t.Fatal("logical work did not distinguish its active execution from earlier history")
			}
		}
		var reused *entity.Run
		testWorkMessageLeaseReadback(t, ctx, service, owner, worker, *independent, claims[0], func() map[string]any {
			completed := completeClaimedExecution(t, ctx, service, worker, claims[0], "root-cursor-complete-independent", false)
			if completed.Run == nil || completed.Run.State != "SUCCEEDED" {
				t.Fatal("independent work did not complete")
			}
			reused = execute(command.LaunchRun, owner, "reuse-independent-session", command.LaunchRunInput{
				ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: manager.Ref},
				SessionRef: independent.SessionRef, Task: "Reuse the persisted session through the launch operation.",
			}, nil).Run
			return claimComponentExecution(t, ctx, service, worker, reused.Ref, "root-cursor-file-readback")
		})
		assertStable(reused.Ref, 2)
		continued := execute(command.AddSessionTurn, owner, "continue-independent", command.SessionTurnInput{
			SessionRef: independent.SessionRef, RunRef: independent.Ref, Task: "Continue the same work.",
		}, nil).Run
		assertStable(continued.Ref, 3)
		_, continuedGraph, err := service.GetRunGraph(ctx, owner, continued.Ref)
		if err != nil {
			t.Fatal("owner could not read the continued graph", err)
		}
		linkedNodes := make(map[string]string)
		for _, node := range continuedGraph.Nodes {
			linkedNodes[node.Ref] = node.RunRef
		}
		linked := slices.ContainsFunc(continuedGraph.Edges, func(edge entity.RunEdge) bool {
			return edge.Type == "CONTINUES" && linkedNodes[edge.SourceNodeRef] == independent.Ref && linkedNodes[edge.TargetNodeRef] == continued.Ref
		})
		if !linked {
			t.Fatal("authorized continuation lost its edge or the previous root node")
		}
		cancelled := execute(command.CancelRun, owner, "cancel-continuation", command.RunCommandInput{RunRef: continued.Ref}, &continued.Version).Run
		retried := execute(command.RetryRun, owner, "retry-continuation", command.RunCommandInput{RunRef: cancelled.Ref}, &cancelled.Version).Run
		assertStable(retried.Ref, 4)
		if _, total, _, err := service.ListLogicalWorks(ctx, owner, query.Filter{ProjectRef: project.Ref}); err != nil || total != 2 {
			t.Fatalf("retry increased the count of independent works: count=%d err=%v", total, err)
		}
	})
	t.Run("chat-pins", func(t *testing.T) {
		page, err := service.ListChatPins(ctx, owner)
		if err != nil || page.Version != 1 || len(page.Items) != 0 {
			t.Fatalf("initial pins: version=%d err=%v", page.Version, err)
		}
		pins := []entity.ChatPinIdentity{
			{Kind: "PROJECT_WORKS", Ref: project.Ref},
			{Kind: "SESSION", Ref: children[1].SessionRef, WorkRef: root.Ref, ProjectRef: project.Ref},
			{Kind: "AGENT", Ref: specialist.Ref, ProjectRef: project.Ref},
		}
		version := page.Version
		mutation := value.Mutation{IdempotencyKey: "chat-pins-test-first-save", ExpectedVersion: &version}
		assertInitialOrder := func(page entity.ChatPinPage, err error) {
			t.Helper()
			if err != nil || page.Version != 2 || len(page.Items) != 3 ||
				page.Items[0].Ref != project.Ref || page.Items[1].Ref != children[1].SessionRef ||
				page.Items[1].Title != specialist.Name || page.Items[1].ProjectName != project.Name ||
				page.Items[2].Ref != specialist.Ref {
				t.Fatalf("saved pins lost actor scope, order or names: version=%d err=%v", page.Version, err)
			}
		}
		assertInitialOrder(service.ReplaceChatPins(ctx, owner, mutation, pins))
		assertInitialOrder(service.ReplaceChatPins(ctx, owner, mutation, pins))
		assertInitialOrder(service.ListChatPins(ctx, owner))
		nextPins := []entity.ChatPinIdentity{pins[2], pins[0]}
		if _, err := service.ReplaceChatPins(ctx, owner, mutation, nextPins); !errors.Is(err, errs.ErrConflict) {
			t.Fatalf("replayed key accepted a different ordered input: %v", err)
		}
		nextVersion := int64(2)
		nextMutation := value.Mutation{IdempotencyKey: "chat-pins-test-replace", ExpectedVersion: &nextVersion}
		page, err = service.ReplaceChatPins(ctx, owner, nextMutation, nextPins)
		if err != nil || page.Version != 3 || len(page.Items) != 2 || page.Items[0].Ref != specialist.Ref || page.Items[1].Ref != project.Ref {
			t.Fatalf("pin removal and reorder failed: version=%d err=%v", page.Version, err)
		}
		if _, err := service.ReplaceChatPins(ctx, owner, mutation, pins); !errors.Is(err, errs.ErrVersionMismatch) {
			t.Fatalf("stale pin edit replaced the current version: %v", err)
		}
		reader := contextProjectReader(t, ctx, r, service, owner, project.Ref, "SKILL")
		otherPage, err := service.ListChatPins(ctx, reader)
		if err != nil || otherPage.Version != 1 || len(otherPage.Items) != 0 {
			t.Fatalf("another user read the same pin aggregate: version=%d err=%v", otherPage.Version, err)
		}
		if _, err := service.ReplaceChatPins(ctx, reader, mutation, pins); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("user pinned a resource without its view authority: %v", err)
		}
		subject, err := r.ResolvePrincipal(ctx, reader)
		if err != nil {
			t.Fatal(err)
		}
		binding := receiptAccessBinding(t, ctx, service, owner, subject.ActorID, "chat-pins-work-view", []string{"run.view"},
			entity.AccessScope{Kind: "RESOURCE_INSTANCE", ProjectRef: project.Ref, ResourceKind: "RUN", ResourceRef: root.Ref})
		readerPins := []entity.ChatPinIdentity{{Kind: "WORK", Ref: root.Ref, ProjectRef: project.Ref}}
		otherPage, err = service.ReplaceChatPins(ctx, reader, mutation, readerPins)
		if err != nil || otherPage.Version != 2 || len(otherPage.Items) != 1 {
			t.Fatalf("user could not pin an explicitly accessible work: version=%d err=%v", otherPage.Version, err)
		}
		execute(command.RevokeAccessBinding, owner, "pin-view-revoke", command.AccessBindingInput{BindingRef: binding.Ref}, &binding.Version)
		otherPage, err = service.ListChatPins(ctx, reader)
		if err != nil || otherPage.Version != 2 || len(otherPage.Items) != 0 {
			t.Fatalf("revoked work remained in pins: version=%d err=%v", otherPage.Version, err)
		}
	})
}
