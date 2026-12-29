package platform

import (
	"context"
	_ "embed"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// querySharedTitleFixture simulates titles saved before an agent rename in a rolled-back transaction.
// querySharedTitleFixture воспроизводит в отменяемой транзакции заголовки до переименования сотрудника.
//
//go:embed testdata/sql/chat_share_title.sql
var querySharedTitleFixture string

// TestPrivateAgentChatComponent checks that project-wide run visibility preserves shared
// workflows but cannot expose a member's personal chat to the organization owner.
// TestPrivateAgentChatComponent проверяет, что право просмотра запусков проекта сохраняет
// доступ к общим процессам, но не открывает владельцу организации личный чат участника.
func TestPrivateAgentChatComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	repository := newSyntheticRuntimeComponentRepository(t, ctx, pool)
	configureComponentArtifactScanner(t, repository)
	seedObservedCatalogFixture(t, ctx, repository)
	service, owner := newProjectOwnerComponentService(t, ctx, repository)
	execute := newComponentCommandExecutor(t, ctx, service, "chat-privacy-")
	project := execute(command.CreateProject, owner, "project", nil, command.ProjectInput{Name: "Chat privacy", Language: "en"}).Project
	agent := createLifecycleAgent(t, ctx, service, owner, project.Ref, "chat-privacy-agent", "Project analyst")
	updated := execute(command.ChangeAgentCapability, owner, "delegate", &agent.Version, command.AgentBindingInput{
		AgentRef: agent.Ref, BindingRef: "platform.run.delegate", Enabled: true,
	})
	execute(command.ChangeAgentCapability, owner, "files", &updated.Agent.Version, command.AgentBindingInput{
		AgentRef: agent.Ref, BindingRef: "platform.artifact.manage", Enabled: true,
	})
	member, memberRef := previewAuthorityActor(t, ctx, repository, service, owner, "chat-privacy-member",
		[]string{"project.view", "agent.view", "agent.launch", "run.view", "workflow.view", "artifact.upload", "artifact.view", "artifact.download", "artifact.bind"},
		entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref})
	file, err := service.UploadArtifact(ctx, member, value.Mutation{IdempotencyKey: "private-file"}, platformrepo.ArtifactUpload{
		ProjectRef: project.Ref, FileName: "input.txt", MediaType: "text/plain", SizeBytes: 4, Reader: strings.NewReader("safe"),
	})
	if err != nil {
		t.Fatal(err)
	}
	set := finalizedAttachmentSetRef(t, ctx, service, member, project.Ref, "RUN_INPUT", "private-input", file.Ref)
	private := execute(command.LaunchRun, member, "personal", nil, command.LaunchRunInput{
		ProjectRef: project.Ref, Target: entity.RunTarget{Type: "AGENT", Ref: agent.Ref}, Task: "Personal analysis", AttachmentSetRef: set,
	}).Run
	more, err := service.UploadArtifact(ctx, member, value.Mutation{IdempotencyKey: "private-followup-file"}, platformrepo.ArtifactUpload{
		ProjectRef: project.Ref, FileName: "second.txt", MediaType: "text/plain", SizeBytes: 4, Reader: strings.NewReader("more"),
	})
	if err != nil {
		t.Fatal(err)
	}
	follow := finalizedAttachmentSetRef(t, ctx, service, member, project.Ref, "SESSION_TURN", "private-followup", more.Ref)
	if _, err = service.SendWorkMessage(ctx, member, value.Mutation{IdempotencyKey: "private-followup-message"}, platformrepo.WorkMessageInput{RunRef: private.Ref, Mode: "QUEUE", SessionRefs: []string{private.SessionRef}, AttachmentSetRef: follow}); err != nil {
		t.Fatalf("send private file: %v", err)
	}
	for _, attachment := range []entity.Artifact{file, more} {
		if _, err := service.GetArtifact(ctx, owner, attachment.Ref); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("private attachment disclosed to owner: %v", err)
		}
		if _, err := service.GetArtifact(ctx, member, attachment.Ref); err != nil {
			t.Fatalf("author cannot read attachment: %v", err)
		}
	}
	if _, err := service.GetRun(ctx, owner, private.Ref); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("private run disclosed to owner: %v", err)
	}
	if _, _, _, err := service.ListLogicalWorks(ctx, owner, query.Filter{ProjectRef: project.Ref, ResourceRef: private.Ref}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("private chat disclosed by work reference: %v", err)
	}
	if run, err := service.GetRun(ctx, member, private.Ref); err != nil || run.Ref != private.Ref || run.InitiatorRef != memberRef || run.Source != "CONTROL_CENTER" {
		t.Fatalf("author cannot read personal run: %v", err)
	}
	if _, _, _, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: private.Ref, Page: query.Page{Size: 10}}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("private events disclosed to owner: %v", err)
	}
	if events, _, err := service.ListAuditEvents(ctx, owner, query.Filter{ResourceRef: private.Ref, Page: query.Page{Size: 10}}); err != nil || len(events) != 0 {
		t.Fatalf("audit exposed another user's chat: count=%d err=%v", len(events), err)
	}
	t.Run("shared text never grants run or attachment access", func(t *testing.T) {
		ref := private.SessionRef
		target := entity.AccessScope{Kind: "PROJECT", ProjectRef: project.Ref}
		peer, peerRef := previewAuthorityActor(t, ctx, repository, service, owner, "peer-chat", []string{"project.view"}, target)
		other := execute(command.CreateProject, owner, "other", nil, command.ProjectInput{Name: "Other team", Language: "en"}).Project
		outsider, outRef := previewAuthorityActor(t, ctx, repository, service, owner, "outside-chat", []string{"project.view"}, entity.AccessScope{Kind: "PROJECT", ProjectRef: other.Ref})
		denied := func(p value.Principal) {
			t.Helper()
			if _, err := service.ReadSharedChat(ctx, p, ref, "", false); !errors.Is(err, errs.ErrNotFound) {
				t.Fatalf("shared link: %v", err)
			}
			if page, err := service.ListSharedChats(ctx, p, "", "", "", false); err != nil || len(page.Items) != 0 {
				t.Fatalf("private list: %v %d", err, len(page.Items))
			}
		}
		denied(owner)
		denied(peer)
		page, err := service.ListSharedChats(ctx, owner, "", "", project.Ref, false)
		if err != nil || !page.CanOverview || len(page.Items) != 0 {
			t.Fatalf("default owner view: %v, %d, %t", err, len(page.Items), page.CanOverview)
		}
		page, err = service.ListSharedChats(ctx, owner, "", "", project.Ref, true)
		if err != nil || len(page.Items) != 1 || page.Items[0].SessionRef != ref {
			t.Fatalf("explicit overview: %v, %d", err, len(page.Items))
		}
		preview, err := service.ReadSharedChat(ctx, owner, ref, "", true)
		if err != nil || len(preview.Items) == 0 {
			t.Fatalf("owner preview: %v", err)
		}
		if _, err := service.GetArtifact(ctx, owner, file.Ref); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("overview granted attachment: %v", err)
		}
		denied(owner)
		if _, err := service.ListSharedChats(ctx, peer, "", "", project.Ref, true); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("peer overview: %v", err)
		}
		if _, err := service.ReadSharedChat(ctx, peer, ref, "", true); !errors.Is(err, errs.ErrForbidden) {
			t.Fatalf("peer direct read: %v", err)
		}
		t.Run("administrator requires a live separate grant", func(t *testing.T) {
			candidate := platformrepo.ProofPrincipalInput{
				ExternalActorID: "20000000-0000-4000-8000-000000002543", ExternalTenantID: "20000000-0000-4000-8000-000000000002",
				ExternalDisplayName: "Chat Supervisor", CallerWorkload: "control-api-gateway", Operation: "platform.query.shared-chats.list",
			}
			if _, err := repository.ResolveProofAuthority(ctx, candidate); !errors.Is(err, errs.ErrForbidden) {
				t.Fatalf("unbound supervisor: %v", err)
			}
			accounts, _, err := service.ListPlatformMembershipCandidates(ctx, owner, query.Filter{Query: candidate.ExternalDisplayName, Page: query.Page{Size: 20}})
			if err != nil || len(accounts) != 1 {
				t.Fatalf("supervisor candidates: %v", err)
			}
			execute(command.AddPlatformMembership, owner, "supervisor", nil, command.PlatformMembershipInput{UserRef: accounts[0].Ref, Role: "ADMINISTRATOR", Active: true})
			admin := resolvedTestPrincipal(t, ctx, repository, candidate, "control-api-gateway")
			checkDenied := func() {
				t.Helper()
				if _, err := service.ListSharedChats(ctx, admin, "", "", project.Ref, true); !errors.Is(err, errs.ErrForbidden) {
					t.Fatalf("administrator list without grant: %v", err)
				}
				if _, err := service.ReadSharedChat(ctx, admin, ref, "", true); !errors.Is(err, errs.ErrForbidden) {
					t.Fatalf("administrator direct read without grant: %v", err)
				}
			}
			checkDenied()
			role := createRoleImageAccessRole(t, ctx, service, owner, "chat-supervisor-role", "Chat overview", []string{"chat.overview"}, []string{"ORGANIZATION"})
			binding := createRoleImageAccessBinding(t, ctx, service, owner, "chat-supervisor-grant", accounts[0].Ref, role.CurrentVersion.Ref, entity.AccessScope{Kind: "ORGANIZATION"})
			page, err := service.ListSharedChats(ctx, admin, "", "", project.Ref, true)
			if err != nil || !page.CanOverview || len(page.Items) != 1 {
				t.Fatalf("administrator overview with grant: %v %d", err, len(page.Items))
			}
			if history, err := service.ReadSharedChat(ctx, admin, ref, "", true); err != nil || len(history.Items) == 0 {
				t.Fatalf("administrator read with grant: %v", err)
			}
			denied(admin)
			execute(command.RevokeAccessBinding, owner, "revoke-supervisor", &binding.Version, command.AccessBindingInput{BindingRef: binding.Ref})
			checkDenied()
		})

		cur, err := service.GetChatShare(ctx, member, ref)
		if err != nil || cur.Version != 1 || cur.Audience != "PRIVATE" {
			t.Fatalf("initial share %v %v", cur, err)
		}
		if _, err := service.GetChatShare(ctx, owner, ref); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("owner access to member sharing: %v", err)
		}
		change := func(version int64, key, mode string, refs ...string) (entity.ChatShare, error) {
			return service.ReplaceChatShare(ctx, member, ref, value.Mutation{ExpectedVersion: &version, IdempotencyKey: "share-" + key}, mode, refs)
		}
		if _, err := change(1, "outside", "MEMBERS", outRef); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("outsider: %v", err)
		}
		for range 2 {
			shared, err := change(1, "project", "PROJECT")
			if err != nil || shared.Version != 2 {
				t.Fatalf("project: %v %v", shared, err)
			}
		}
		if _, err := change(1, "project", "PRIVATE"); !errors.Is(err, errs.ErrConflict) {
			t.Fatalf("changed replay: %v", err)
		}
		if _, err := change(1, "stale", "PRIVATE"); !errors.Is(err, errs.ErrVersionMismatch) {
			t.Fatalf("stale: %v", err)
		}
		late, lateRef := previewAuthorityActor(t, ctx, repository, service, owner, "later-chat", []string{"project.view"}, target)
		t.Run("agent visibility", func(t *testing.T) {
			worker := resolvedTestPrincipal(t, ctx, repository, platformrepo.ProofPrincipalInput{
				ExternalActorID: "kodex-system-subject", ExternalTenantID: "kodex-installation", CallerWorkload: "runtime-controller", Operation: "platform.runtime.execution.claim",
			}, "runtime-controller")
			lease := claimComponentExecution(t, ctx, service, worker, private.Ref, "share-signature")
			worker.Permission = "platform.runtime.execution.progress"
			execute(command.ReportExecutionProgress, worker, "share-reply", nil, command.LeaseInput{
				LeaseRef: stringMap(lease, "leaseRef"), Fence: stringMap(lease, "fence"), Generation: lease["generation"].(int64),
				Message: &entity.RunMessage{Ref: "msg_share_reply", Phase: "FINAL", Revision: 1, Text: "Reviewed the request."},
			})
			check := func(visible bool) {
				t.Helper()
				expectedName, expectedTitle := "", "Personal analysis"
				if visible {
					expectedName, expectedTitle = agent.Name, private.Title
				}
				for _, term := range []string{"", "analysis", "CHAT PRIVACY", "chat-privacy-member", "ANALYST"} {
					page, err := service.ListSharedChats(ctx, late, term, "", project.Ref, false)
					if err != nil {
						t.Fatalf("shared search: %v", err)
					}
					if term == "ANALYST" && !visible {
						if len(page.Items) != 0 || page.NextCursor != "" {
							t.Error("search exposed a hidden agent")
						}
					} else if len(page.Items) != 1 || page.Items[0].Agent != expectedName || page.Items[0].Title != expectedTitle {
						t.Errorf("shared projection: agent visible=%t filter=%q", visible, term)
					}
				}
				history, err := service.ReadSharedChat(ctx, late, ref, "", false)
				if err != nil || len(history.Items) < 2 || history.Chat.Agent != expectedName || history.Chat.Title != expectedTitle {
					t.Errorf("shared history: visible=%t items=%d err=%v", visible, len(history.Items), err)
				}
				var user, reply bool
				for _, msg := range history.Items {
					if msg.FromUser && msg.Text == "Personal analysis" && msg.Actor == history.Chat.Author && msg.Actor != "" {
						user = true
					}
					if !msg.FromUser && msg.Text == "Reviewed the request." && msg.Actor == expectedName {
						reply = true
					}
				}
				if !user || !reply {
					t.Errorf("shared text or signature changed: visible=%t user=%t reply=%t", visible, user, reply)
				}
			}
			check(false)
			binding := previewAuthorityGrant(t, ctx, service, owner, "shared-agent-visibility", lateRef, []string{"agent.view"}, target)
			check(true)
			execute(command.RevokeAccessBinding, owner, "agent-revoke", &binding.Version, command.AccessBindingInput{BindingRef: binding.Ref})
			check(false)
			t.Run("saved titles", func(t *testing.T) {
				current, tx := openComponentScopeTransaction(t, ctx, repository, late)
				defer func() { _ = tx.Rollback(ctx) }()
				for _, test := range []struct{ source, title, task, want string }{
					{"USER_EDITED", "Custom subject", "Personal analysis", "Custom subject"},
					{"AGENT_PROPOSED", "Suggested subject", "Personal analysis", "Suggested subject"},
					{"SERVER_DEFAULT", "Old employee: Personal analysis", "Personal analysis", "Personal analysis"},
					{"SERVER_DEFAULT", "Old employee: ", "  \n\t", ""},
				} {
					result, err := tx.Exec(ctx, querySharedTitleFixture, current.organizationID, private.Ref, test.source, test.title, test.task)
					if err != nil || result.RowsAffected() != 1 {
						t.Fatal("set shared title fixture")
					}
					for _, term := range []string{"", "old employee", test.want} {
						items, err := selectChatShares(ctx, tx, current, false, false, "", project.Ref, term, "")
						if err != nil {
							t.Fatal(err)
						}
						if term == "old employee" {
							if len(items) != 0 {
								t.Error("search returned a historical agent name")
							}
						} else if len(items) != 1 || items[0].chat.Title != test.want || items[0].chat.Agent != "" {
							t.Errorf("unexpected shared title for %s", test.source)
						}
					}
				}
			})
		})
		denied(outsider)
		denied(member)
		for _, p := range []value.Principal{owner, peer, late} {
			page, err := service.ListSharedChats(ctx, p, "PrIvAcY", "", project.Ref, false)
			if err != nil || len(page.Items) != 1 || page.Items[0].SessionRef != ref || page.Items[0].Author == "" {
				t.Fatalf("shared list: %v %v", page, err)
			}
			if page, err := service.ListSharedChats(ctx, p, "", ref, project.Ref, false); err != nil || len(page.Items) != 0 {
				t.Fatal("cursor repeated a chat")
			}
			if page, err := service.ListSharedChats(ctx, p, "nonmatching", "", project.Ref, false); err != nil || len(page.Items) != 0 {
				t.Fatal("ignored search")
			}
			history, err := service.ReadSharedChat(ctx, p, ref, "", false)
			if err != nil || len(history.Items) == 0 || history.Items[len(history.Items)-1].Text != "Personal analysis" {
				t.Fatalf("shared messages: %v %v", history, err)
			}
		}
		if _, err := service.GetArtifact(ctx, owner, file.Ref); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("attachment: %v", err)
		}
		if _, _, _, err := service.ListRunEvents(ctx, owner, query.Filter{ResourceRef: private.Ref, Page: query.Page{Size: 10}}); !errors.Is(err, errs.ErrNotFound) {
			t.Fatalf("events: %v", err)
		}
		if _, err := change(2, "peers", "MEMBERS", peerRef); err != nil {
			t.Fatal(err)
		}
		denied(owner)
		denied(late)
		if _, err := service.ReadSharedChat(ctx, peer, ref, "", false); err != nil {
			t.Fatal(err)
		}
		bindings, _, err := service.ListAccessBindings(ctx, owner, query.AccessBindingFilter{SubjectRef: peerRef, ProjectRef: project.Ref, Page: query.Page{Size: 10}})
		if err != nil || len(bindings) != 1 {
			t.Fatalf("bindings: %d %v", len(bindings), err)
		}
		execute(command.RevokeAccessBinding, owner, "peer-revoke", &bindings[0].Version, command.AccessBindingInput{BindingRef: bindings[0].Ref})
		denied(peer)
		if _, err := change(3, "private", "PRIVATE"); err != nil {
			t.Fatal(err)
		}
		denied(owner)
		var changes int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM control_plane.audit_events WHERE resource_ref=$1 AND action='platform.command.chat-share.replace' AND safe_summary IN ('i18n:CHAT_SHARE_PRIVATE','i18n:CHAT_SHARE_PROJECT','i18n:CHAT_SHARE_MEMBERS')", ref).Scan(&changes); err != nil || changes != 3 {
			t.Fatalf("audit: %d %v", changes, err)
		}
	})
	card, err := service.GetAgent(ctx, owner, agent.Ref)
	if err != nil || card.CurrentRunRef != "" {
		t.Fatalf("agent card disclosed another user's run: %v", err)
	}
	_, err = service.Execute(ctx, command.Command{
		Kind: command.LaunchRun, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "chat-other-user"},
		Payload: command.LaunchRunInput{ProjectRef: project.Ref, Target: private.Target, Task: "New message", SessionRef: private.SessionRef},
	})
	if !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("private session accepted another actor: %v", err)
	}
	draft := entity.WorkflowVersion{
		Name: "Shared review", CoordinatorAgentRef: agent.Ref, Concurrency: 1, TimeoutSeconds: 3600, ResultSchema: map[string]any{},
		Steps: []entity.WorkflowStep{{Key: "review", Position: 1, Name: "Review", AgentRef: agent.Ref, Instructions: "Review project data.", ExpectedResult: "Summary", TimeoutSeconds: 600}},
	}
	workflow := execute(command.CreateWorkflow, owner, "workflow", nil, command.WorkflowInput{
		ProjectRef: project.Ref, Name: draft.Name, CoordinatorAgentRef: agent.Ref, Draft: &draft,
	}).Workflow
	workflow = execute(command.ValidateWorkflow, owner, "validate", &workflow.Version, command.WorkflowInput{Ref: workflow.Ref}).Workflow
	workflow = execute(command.PublishWorkflow, owner, "publish", &workflow.Version, command.WorkflowInput{Ref: workflow.Ref}).Workflow
	shared := execute(command.LaunchRun, owner, "shared", nil, command.LaunchRunInput{
		ProjectRef: project.Ref, Target: entity.RunTarget{Type: "WORKFLOW", Ref: workflow.Ref}, Task: "Shared analysis",
	}).Run
	other := execute(command.CreateProject, owner, "other-project", nil, command.ProjectInput{Name: "Chat privacy second", Language: "en"}).Project
	for _, test := range []struct {
		actor    value.Principal
		want     int64
		projects int
	}{{owner, 1, 2}, {member, 2, 1}} {
		if run, err := service.GetRun(ctx, test.actor, shared.Ref); err != nil || run.Ref != shared.Ref {
			t.Fatalf("shared workflow unavailable: %v", err)
		}
		cards, _, _, err := service.ListProjects(ctx, test.actor, query.Filter{Query: "Chat privacy", Page: query.Page{Size: 10}})
		if err != nil || len(cards) != test.projects {
			t.Fatalf("unexpected project coverage: count=%d err=%v", len(cards), err)
		}
		counts := make(map[string]int32)
		for _, card := range cards {
			counts[card.Ref] = card.ActiveRunCount
		}
		if count, ok := counts[other.Ref]; int64(counts[project.Ref]) != test.want || ok != (test.projects == 2) || count != 0 {
			t.Fatalf("project cards mixed private and shared runs: want=%d got=%d", test.want, counts[project.Ref])
		}
		filter := query.Filter{ProjectRef: project.Ref, Page: query.Page{Size: 10}}
		runs, total, _, err := service.ListRuns(ctx, test.actor, filter)
		if err != nil || total != test.want || int64(len(runs)) != test.want || (test.want == 1 && runs[0].Ref != shared.Ref) {
			t.Fatalf("run catalog: count=%d total=%d want=%d err=%v", len(runs), total, test.want, err)
		}
		works, total, _, err := service.ListLogicalWorks(ctx, test.actor, filter)
		if err != nil || total != test.want || int64(len(works)) != test.want || (test.want == 1 && works[0].RootRunRef != shared.Ref) {
			t.Fatalf("chat catalog: count=%d total=%d want=%d err=%v", len(works), total, test.want, err)
		}
	}
	t.Run("owner demotion", func(t *testing.T) {
		checkOwnerGrantDemotion(t, ctx, repository, service, owner, project.Ref)
	})
}
