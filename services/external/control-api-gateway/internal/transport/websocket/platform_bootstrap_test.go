package websockettransport

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/websocket/generated"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// bootstrapOwner counts generated owner reads and can move the cursor or revoke access between reads. It has no shared cache or backing cluster.
// bootstrapOwner считает вызовы сгенерированных клиентов и позволяет сдвинуть курсор или отозвать доступ между чтениями. Общего кэша и кластера нет.
type bootstrapOwner struct {
	grpc.ClientConnInterface
	reads        []string
	scopes       []string
	current      int64
	organization string
	hideProject  bool
	fail         func(any) error
}

// Invoke supplies only the five opening catalogs and checks the requested scope via the recorded overview arguments.
// Invoke выдаёт только пять начальных каталогов и фиксирует область запросов обзора для последующей сверки.
func (owner *bootstrapOwner) Invoke(ctx context.Context, _ string, request, response any, _ ...grpc.CallOption) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	switch out := response.(type) {
	case *cp.ListProjectsResponse:
		owner.reads = append(owner.reads, "project")
		out.Page = &cp.PageInfo{}
	case *cp.ListTrashedProjectsResponse:
		out.Page = &cp.PageInfo{}
	case *cp.GetProjectResponse:
		if owner.hideProject {
			return status.Error(codes.NotFound, "hidden project")
		}
	case *cp.ListAgentsResponse:
		owner.reads = append(owner.reads, "agent")
		out.Page = &cp.PageInfo{}
	case *cp.ListWorkflowsResponse:
		owner.reads = append(owner.reads, "workflow")
		out.Page = &cp.PageInfo{}
	case *cp.ListRunsResponse:
		owner.reads = append(owner.reads, "runs")
		out.Page = &cp.PageInfo{}
	case *cp.ListOwnerGatesResponse:
		owner.reads = append(owner.reads, "gates")
		out.Page = &cp.PageInfo{}
	case *cp.ListArtifactsResponse:
		owner.reads = append(owner.reads, "artifacts")
		out.Page = &cp.PageInfo{}
	case *cp.GetOverviewResponse:
		owner.reads = append(owner.reads, "overview")
		owner.scopes = append(owner.scopes, request.(*cp.GetOverviewRequest).ProjectRef)
		out.Overview = &cp.Overview{AgentCount: int32(len(owner.scopes))}
	case *cp.GetPlatformEventCursorResponse:
		owner.reads = append(owner.reads, "cursor")
		out.OrganizationRef, out.CurrentSequence = owner.organization, owner.current
	case *cp.GetBootstrapStateResponse:
		owner.reads = append(owner.reads, "bootstrap")
	default:
		return status.Error(codes.PermissionDenied, "unrelated catalog denied")
	}
	if owner.fail != nil {
		return owner.fail(response)
	}
	return nil
}

// bootstrapSession uses a separate socket queue and selector for every synthetic browser tab.
// bootstrapSession выделяет отдельную очередь сокета и селектор для каждой тестовой вкладки.
func bootstrapSession(t *testing.T, owner *bootstrapOwner) (*sessionMultiplexer, *platformWakeRaceRecorder) {
	t.Helper()
	m, frames := platformWakeRaceFixture(t, 7)
	m.server = &Server{query: cp.NewPlatformQueryServiceClient(owner), assistant: cp.NewSystemAssistantServiceClient(owner),
		roleImages: cp.NewRoleImageServiceClient(owner), access: cp.NewAccessServiceClient(owner)}
	return m, frames
}

// TestBootstrapReadMultiplicityAndIdleHeartbeats verifies one final overview per tab, unchanged complete frame order and no catalog reads on stable idle heartbeats.
// TestBootstrapReadMultiplicityAndIdleHeartbeats проверяет один итоговый обзор на вкладку, сохранение состава и порядка кадров и отсутствие чтений каталогов при неизменном курсоре в простое.
func TestBootstrapReadMultiplicityAndIdleHeartbeats(t *testing.T) {
	owner := &bootstrapOwner{current: 7, organization: "org_fixture01"}
	for tab := 1; tab <= 9; tab++ {
		m, frames := bootstrapSession(t, owner)
		if tab%2 == 0 {
			m.projectRef = ""
		}
		owner.reads = nil
		kinds, err := m.sendPlatformBootstrap()
		if err != nil || len(kinds) != 5 || len(frames.frames) != len(kinds) || len(owner.scopes) != tab || owner.scopes[tab-1] != m.projectRef ||
			!slices.Equal(owner.reads, []string{"project", "agent", "workflow", "runs", "gates", "artifacts", "overview", "cursor"}) {
			t.Fatalf("tab %d repeated or omitted an opening owner read: reads=%v kinds=%v err=%v", tab, owner.reads, kinds, err)
		}
		for index, value := range platformWakeRaceFrames(frames) {
			frame := value.(generated.PlatformSnapshotEnvelope)
			if frame.Kind != kinds[index] || string(frame.Kind) != platformBootstrapKinds[index] || frame.Cursor != 7 ||
				frame.Mode != generated.PlatformSnapshotModeBootstrap || frame.Snapshot.Catalog == nil || frame.RequestRef != m.platformRequestRef {
				t.Fatal("bootstrap catalog order, cursor or request scope changed")
			}
			if frame.Kind == "WORKFLOW" {
				if frame.Snapshot.Overview != nil {
					t.Fatal("workflow acquired an undeclared overview")
				}
			} else if frame.Snapshot.Overview == nil || frame.Snapshot.Overview.Overview.AgentCount != tab {
				t.Fatal("overview from another socket or scope")
			}
		}
		for tick := range 5 {
			owner.reads = nil
			if !m.heartbeat(time.Unix(int64(tick)*15, 0)) || !slices.Equal(owner.reads, []string{"cursor", "bootstrap"}) {
				t.Fatalf("idle socket repeated a catalog read or skipped reconciliation: %v", owner.reads)
			}
			if values := platformWakeRaceFrames(frames); len(values) != 1 || values[0].(generated.StreamHeartbeatEnvelope).Cursor != 7 {
				t.Fatal("idle heartbeat changed the authoritative cursor")
			}
		}
	}
}

// TestBootstrapScopeAndRevocation prevents project fallback, denied catalogs or concurrent changes from lending data to a second catalog.
// TestBootstrapScopeAndRevocation исключает перенос в другой каталог обзора организации, запрещённых данных и снимков, утративших актуальность при изменении курсора.
func TestBootstrapScopeAndRevocation(t *testing.T) {
	for _, scenario := range []string{"hidden", "artifact-denied", "overview-denied", "large-denied", "owner-changed", "workflow-only-owner-changed", "cursor-moved", "overflow", "failure"} {
		t.Run(scenario, func(t *testing.T) {
			owner := &bootstrapOwner{current: 7, organization: "org_fixture01", hideProject: scenario == "hidden"}
			m, frames := bootstrapSession(t, owner)
			revoked := false
			owner.fail = func(value any) error {
				if scenario == "workflow-only-owner-changed" {
					switch value.(type) {
					case *cp.ListProjectsResponse, *cp.ListAgentsResponse, *cp.ListRunsResponse, *cp.ListArtifactsResponse:
						return status.Error(codes.PermissionDenied, "only workflows are visible")
					}
				}
				switch out := value.(type) {
				case *cp.GetOverviewResponse:
					switch scenario {
					case "overview-denied", "large-denied":
						return status.Error(codes.PermissionDenied, "overview denied")
					case "failure":
						return status.Error(codes.Unavailable, "PRIVATE_SENTINEL")
					case "overflow":
						run := completeRunSnapshotFixture().Run
						run.Title = strings.Repeat("a", maximumFrameBytes)
						out.Overview.ActiveRuns = []*cp.Run{run}
					}
				case *cp.ListRunsResponse:
					if scenario == "large-denied" {
						run := completeRunSnapshotFixture().Run
						run.Title = strings.Repeat("a", maximumFrameBytes)
						out.Runs, out.Total = []*cp.Run{run}, 1
					}
				case *cp.ListArtifactsResponse:
					if scenario == "artifact-denied" || revoked {
						return status.Error(codes.PermissionDenied, "artifact denied")
					}
				case *cp.GetPlatformEventCursorResponse:
					if scenario == "owner-changed" || scenario == "workflow-only-owner-changed" {
						out.OrganizationRef = "org_other001"
					}
					if scenario == "cursor-moved" {
						out.CurrentSequence++
						revoked = true
					}
				}
				return nil
			}
			kinds, err := m.sendPlatformBootstrap()
			switch scenario {
			case "owner-changed", "workflow-only-owner-changed", "failure", "overflow":
				if err == nil || m.platformAvailable || len(frames.frames) != 0 || m.platformCursor != 7 {
					t.Fatal("unconfirmed bootstrap exposed a partial initial group")
				}
				if scenario == "overflow" && !errors.Is(err, errPlatformSnapshotSize) {
					t.Fatal("overview escaped the complete frame byte limit")
				}
				return
			case "hidden":
				if err != nil || !slices.Equal(owner.scopes, []string{""}) || !slices.Equal(kinds, []generated.PlatformResourceKind{"PROJECT"}) {
					t.Fatal("hidden project fallback shared its organization-wide overview")
				}
				if !slices.Equal(owner.reads, []string{"project", "overview", "cursor"}) {
					t.Fatal("hidden project bypassed cursor or queried scoped resources")
				}
			case "overview-denied", "large-denied":
				if !slices.Equal(kinds, []generated.PlatformResourceKind{"WORKFLOW"}) {
					t.Fatal("denied shared overview leaked a recipient")
				}
			case "artifact-denied", "cursor-moved":
				if len(kinds) != 4 || slices.Contains(kinds, "ARTIFACT") {
					t.Fatal("denied artifact catalog escaped the owner gate")
				}
				if scenario == "cursor-moved" && (!revoked || len(owner.scopes) != 4 || m.platformCursor != 7) {
					t.Fatal("a moved cursor reused prepared data or advanced the socket")
				}
			}
			if err != nil {
				t.Fatalf("independent authorized catalog lost: %v", err)
			}
		})
	}
}

// TestBootstrapWithPendingSignal rechecks each tab independently and leaves the pending wake
// queued for ordinary delivery. Even a future wake cannot advance either cursor.
// TestBootstrapWithPendingSignal независимо сверяет каждую вкладку и сохраняет сигнал в очереди.
// Даже сигнал из будущего не продвигает ни один курсор.
func TestBootstrapWithPendingSignal(t *testing.T) {
	owner := &bootstrapOwner{current: 8, organization: "org_fixture01"}
	for tab := 1; tab <= 9; tab++ {
		m, frames := bootstrapSession(t, owner)
		signal := queuedCatalogWake("RUN", 42)
		m.enqueuePlatformSignal(signal)
		owner.reads = nil
		kinds, err := m.sendPlatformBootstrap()
		if err != nil || len(kinds) != 5 || len(frames.frames) != len(kinds) || m.platformCursor != 7 || len(owner.scopes) != tab ||
			len(m.platformSignals) != 1 || <-m.platformSignals != signal ||
			!slices.Equal(owner.reads, []string{"cursor", "project", "agent", "workflow", "runs", "gates", "artifacts", "overview", "cursor"}) {
			t.Fatalf("unexpected reads, cursor or available kinds: %v, %v, %v", owner.reads, kinds, err)
		}
		for _, value := range platformWakeRaceFrames(frames) {
			frame := value.(generated.PlatformSnapshotEnvelope)
			if frame.Cursor != 7 || frame.Snapshot.Overview != nil && frame.Snapshot.Overview.Overview.AgentCount != tab {
				t.Fatal("cross-tab data or unconfirmed cursor exposed")
			}
		}
	}
}

// TestBootstrapQueuedSignalOwnerFence exercises revocation, cursor rollback, owner replacement
// and unavailable readback while a signal is waiting, before any prepared frame can be sent.
// TestBootstrapQueuedSignalOwnerFence проверяет отзыв доступа, откат позиции, смену организации
// и недоступную сверку при ожидающем сигнале до выдачи подготовленных кадров.
func TestBootstrapQueuedSignalOwnerFence(t *testing.T) {
	for _, scenario := range []string{"revoked", "rollback", "wrong-owner", "unavailable"} {
		t.Run(scenario, func(t *testing.T) {
			owner := &bootstrapOwner{current: 8, organization: "org_fixture01"}
			m, frames := bootstrapSession(t, owner)
			m.enqueuePlatformSignal(queuedCatalogWake("RUN", 8))
			checks := 0
			owner.fail = func(value any) error {
				switch out := value.(type) {
				case *cp.GetPlatformEventCursorResponse:
					checks++
					if checks == 2 {
						switch scenario {
						case "revoked":
							out.CurrentSequence++
						case "rollback":
							out.CurrentSequence--
						case "wrong-owner":
							out.OrganizationRef = "org_other001"
						case "unavailable":
							return status.Error(codes.Unavailable, "cursor read failed")
						}
					}
				case *cp.ListRunsResponse:
					if checks == 2 {
						return status.Error(codes.PermissionDenied, "run access revoked")
					}
				}
				return nil
			}
			kinds, err := m.sendPlatformBootstrap()
			if checks != 2 || len(m.platformSignals) != 1 || m.platformCursor != 7 {
				t.Fatal("owner checks or wake lost")
			}
			if scenario == "revoked" {
				if err != nil || len(kinds) != 4 || slices.Contains(kinds, "RUN") {
					t.Fatal("revoked run escaped fallback")
				}
			} else if err == nil || len(frames.frames) != 0 {
				t.Fatal("unconfirmed owner data was exposed")
			}
		})
	}
}

// TestCanceledBootstrapBeforeOverview ensures a disconnected tab cannot start a shared read after the last catalog returns.
// TestCanceledBootstrapBeforeOverview проверяет, что после возврата последнего каталога отключённая вкладка не начнёт общее чтение.
func TestCanceledBootstrapBeforeOverview(t *testing.T) {
	owner := &bootstrapOwner{current: 7, organization: "org_fixture01"}
	m, frames := bootstrapSession(t, owner)
	ctx, cancel := context.WithCancel(m.ctx)
	defer cancel()
	m.ctx = ctx
	owner.fail = func(value any) error {
		if _, ok := value.(*cp.ListArtifactsResponse); ok {
			cancel()
		}
		return nil
	}
	kinds, err := m.sendPlatformBootstrap()
	if !errors.Is(err, context.Canceled) || len(kinds) != 0 || len(frames.frames) != 0 || m.platformCursor != 7 || m.platformAvailable || len(owner.scopes) != 0 {
		t.Fatal("canceled bootstrap continued past the last individual read")
	}
}

// TestBootstrapAfterProjectLoss reproduces a scoped catalog returning NotFound after access revocation.
// TestBootstrapAfterProjectLoss воспроизводит NotFound зависимого каталога после отзыва доступа.
func TestBootstrapAfterProjectLoss(t *testing.T) {
	for _, scenario := range []string{"revoked", "missing", "moved", "unavailable"} {
		t.Run(scenario, func(t *testing.T) {
			owner := &bootstrapOwner{current: 7, organization: "org_fixture01"}
			m, frames := bootstrapSession(t, owner)
			owner.fail = func(out any) error {
				switch out.(type) {
				case *cp.GetProjectResponse:
					if scenario == "unavailable" {
						return status.Error(codes.Unavailable, "temporary failure")
					}
					if scenario == "revoked" {
						return status.Error(codes.PermissionDenied, "revoked")
					}
					return status.Error(codes.NotFound, "missing")
				case *cp.GetPlatformEventCursorResponse:
					if scenario == "moved" {
						out.(*cp.GetPlatformEventCursorResponse).CurrentSequence++
					}
				case *cp.ListAgentsResponse:
					return status.Error(codes.NotFound, "project missing")
				}
				return nil
			}
			kinds, err := m.sendPlatformBootstrap()
			if scenario == "unavailable" {
				if status.Code(err) != codes.Unavailable || len(frames.frames) != 0 {
					t.Fatal("dependency failure misreported as revocation")
				}
				return
			}
			if err != nil || !slices.Equal(kinds, []generated.PlatformResourceKind{"PROJECT"}) || len(frames.frames) != 1 || slices.Contains(owner.reads, "agent") {
				t.Fatalf("project loss did not reach client: reads=%v kinds=%v error=%v", owner.reads, kinds, err)
			}
			frame := platformWakeRaceFrames(frames)[0].(generated.PlatformSnapshotEnvelope)
			if frame.Snapshot.SelectedProject != nil || frame.Snapshot.Overview == nil || frame.ProjectRef == nil || *frame.ProjectRef != m.projectRef || len(owner.scopes) == 0 || owner.scopes[0] != "" {
				t.Fatal("projectless fallback lost scope")
			}
			if scenario == "moved" && len(owner.scopes) != 2 {
				t.Fatal("moved cursor reused stale overview")
			}
		})
	}
}

// TestBootstrapRevokeBetweenListAndGet revokes the selected project after its list row was read.
// TestBootstrapRevokeBetweenListAndGet отзывает доступ после чтения строки проекта из списка.
func TestBootstrapRevokeBetweenListAndGet(t *testing.T) {
	for _, scenario := range []string{"expiry", "moved"} {
		t.Run(scenario, func(t *testing.T) {
			owner := &bootstrapOwner{current: 7, organization: "org_fixture01"}
			m, frames := bootstrapSession(t, owner)
			calls := 0
			withdrawn := false
			old := &cp.Project{Version: 4, IntegrationState: "NONE", Lifecycle: cp.EntityLifecycle_ENTITY_LIFECYCLE_ACTIVE, Ref: m.projectRef, Name: "old_visible_name"}
			sibling := &cp.Project{Version: 2, IntegrationState: "NONE", Lifecycle: cp.EntityLifecycle_ENTITY_LIFECYCLE_ACTIVE, Ref: "prj_allowed01", Name: "allowed_project"}
			owner.fail = func(out any) error {
				switch v := out.(type) {
				case *cp.ListProjectsResponse:
					v.Projects = []*cp.Project{sibling}
					if !withdrawn {
						v.Projects = append(v.Projects, old)
					}
				case *cp.GetProjectResponse:
					calls++
					if calls == 1 && scenario == "moved" {
						v.Project = old
						return nil
					}
					withdrawn = true
					return status.Error(codes.NotFound, "revoked after list")
				case *cp.GetPlatformEventCursorResponse:
					if scenario == "moved" {
						v.CurrentSequence = 8
						owner.current = 8
					}
				}
				return nil
			}
			_, err := m.sendPlatformBootstrap()
			if err != nil || !withdrawn || len(frames.frames) != 1 {
				t.Fatal("unexpected fallback")
			}
			f := platformWakeRaceFrames(frames)[0].(generated.PlatformSnapshotEnvelope)
			raw, err := json.Marshal(f.Snapshot.Catalog)
			if err != nil || !strings.Contains(string(raw), sibling.Name) {
				t.Fatal("missing visible sibling")
			}
			if f.Snapshot.SelectedProject != nil || strings.Contains(string(raw), old.Name) || strings.Contains(string(raw), old.Ref) {
				t.Error("selected project remains in catalog after owner denial")
			}
		})
	}
}
