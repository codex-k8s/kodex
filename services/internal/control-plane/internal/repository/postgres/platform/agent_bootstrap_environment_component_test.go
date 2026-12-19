package platform

import (
	"context"
	_ "embed"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	platformservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/query"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// queryAgentBootstrapEnvironmentReadback fingerprints exact environment/revision/binding rows and
// version-history count to detect even timestamp-only bootstrap rewrites.
// queryAgentBootstrapEnvironmentReadback составляет отпечатки точных строк окружения, ревизии и
// привязки и числа версий для обнаружения даже изменения только времени при bootstrap.
//
//go:embed testdata/sql/agent_bootstrap_environment_readback.sql
var queryAgentBootstrapEnvironmentReadback string

// TestAgentBootstrapPreservesPublishedProjectEnvironmentComponent checks new-agent creation and
// replay preserve the owner published environment, binding and history under same/changed default
// images, while an empty project gets its own initial exact pin; images/credentials are synthetic.
// TestAgentBootstrapPreservesPublishedProjectEnvironmentComponent проверяет сохранение
// опубликованного владельцем окружения, привязки и истории при создании нового агента и повторе с
// прежним и изменённым образом по умолчанию, а пустому проекту назначает собственную начальную
// точную привязку; образы и credentials искусственные.
func TestAgentBootstrapPreservesPublishedProjectEnvironmentComponent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	pool := newIsolatedAssistantComponentPool(t, ctx)
	defer pool.Close()
	r := newConfiguredAssistantComponentRepository(t, pool, "gpt-5")
	images := namespacedRoleImageComponentConfig()
	if err := r.Bootstrap(ctx); err != nil {
		t.Fatal(err)
	}
	seedObservedCatalogFixture(t, ctx, r)
	owner := resolvedTestPrincipal(t, ctx, r, platformrepo.ProofPrincipalInput{ExternalActorID: "20000000-0000-4000-8000-000000000001", ExternalTenantID: "20000000-0000-4000-8000-000000000002", CallerWorkload: "control-api-gateway", Operation: "platform.command.agents.create"}, "control-api-gateway")
	s, err := platformservice.New(r)
	if err != nil {
		t.Fatal(err)
	}
	execute := func(kind command.Kind, key string, version *int64, payload any) command.Result {
		t.Helper()
		result, err := s.Execute(ctx, command.Command{Kind: kind, Principal: owner, Mutation: value.Mutation{IdempotencyKey: "bootstrap-isolation-" + key, ExpectedVersion: version}, Payload: payload})
		if err != nil {
			t.Fatalf("native %s: %v", kind, err)
		}
		return result
	}
	project := execute(command.CreateProject, "project", nil, command.ProjectInput{Name: "Bootstrap isolation", Language: "en"}).Project
	helper := execute(command.CreateProjectAssistant, "helper", nil, command.ProjectAssistantInput{ProjectRef: project.Ref, Name: "Helper", Purpose: "Own published environment", Instructions: "Use only explicitly configured project resources."}).ProjectAssistant
	view, err := s.GetAgentRuntimeConfiguration(ctx, owner, helper.AgentRef)
	if err != nil {
		t.Fatal(err)
	}
	environment := view.Environment
	spec := entity.RuntimeEnvironmentDraftSpecification{Name: environment.Name, Description: "Owner custom environment", ImageArtifactRef: environment.CurrentVersion.Image.ArtifactRef, Values: []entity.RuntimeEnvironmentValue{{Name: "OWNER_CUSTOM_MODE", Value: "preserve-exact"}}, Policy: runtimecontract.DefaultRuntimeEnvironmentPolicy()}
	draft := execute(command.CreateRuntimeEnvironmentDraft, "draft", &environment.Version, command.RuntimeEnvironmentDraftInput{ProjectRef: project.Ref, EnvironmentRef: environment.Ref, ExpectedEnvironmentVersion: environment.Version, Specification: spec}).RuntimeEnvironmentDraft
	draft = execute(command.ValidateRuntimeEnvironmentDraft, "validate", &draft.Version, command.RuntimeEnvironmentDraftInput{DraftRef: draft.Ref}).RuntimeEnvironmentDraft
	if draft.State != "VALID" {
		t.Fatal("custom helper environment did not validate")
	}
	plan := execute(command.PrepareEnvironmentDraftImpact, "impact", &draft.Version, command.RuntimeEnvironmentDraftInput{DraftRef: draft.Ref}).RevisionImpactPlan
	page, err := s.GetRevisionImpactPlan(ctx, owner, plan.Ref, "", query.Page{Size: 100})
	if err != nil || len(page.Items) != 1 || page.Items[0].ConsumerRef != helper.AgentRef {
		t.Fatal("helper publication did not resolve exact consumer")
	}
	published := execute(command.PublishRuntimeEnvironmentDraft, "publish", &draft.Version, command.RuntimeEnvironmentDraftInput{DraftRef: draft.Ref, PlanRef: plan.Ref, SelectedItemRefs: []string{page.Items[0].Ref}}).RuntimeEnvironment
	if published.CurrentVersion.Ref == environment.CurrentVersion.Ref || published.CurrentVersion.Digest != draft.ValidationDigest {
		t.Fatal("owner custom publication did not become exact current")
	}
	snapshot := func() [4]string {
		t.Helper()
		var result [4]string
		if err := pool.QueryRow(ctx, queryAgentBootstrapEnvironmentReadback, helper.AgentRef).Scan(&result[0], &result[1], &result[2], &result[3]); err != nil {
			t.Fatal(err)
		}
		return result
	}
	before := snapshot()
	// Даже совпадающий default image не разрешает служебный UPDATE updated_at.
	file := int32(27)
	created := execute(command.CreateAgent, "same-image-role", nil, command.AgentInput{ProjectRef: project.Ref, FileSizeLimitMib: &file, Name: "Same image", Purpose: "Current preservation", RoleDescription: "Synthetic role", Instructions: "Use only explicitly configured project resources.\n\n{{task_message}}"})
	saved, err := s.GetAgent(ctx, owner, created.Agent.Ref)
	if err != nil || saved.FileSizeLimitMib != file {
		t.Fatal("agent file limits missing after creation")
	}
	checkCatalog := func(detail entity.Agent) {
		t.Helper()
		for _, filter := range []string{project.Ref, ""} {
			items, _, err := s.ListAgents(ctx, owner, query.Filter{ProjectRef: filter, Query: detail.Name, Page: query.Page{Size: 100}})
			if err != nil || len(items) != 1 || items[0].Ref != detail.Ref || items[0].Version != detail.Version ||
				items[0].FileSizeLimitMib != detail.FileSizeLimitMib {
				t.Fatalf("realtime catalog limits differ from agent detail: %v", err)
			}
		}
	}
	checkCatalog(saved)
	reset := int32(0)
	update := command.AgentInput{Ref: saved.Ref, Name: saved.Name, Purpose: saved.Purpose, RoleDescription: saved.RoleDescription}
	unchanged := execute(command.UpdateAgent, "keep-file-limit", &saved.Version, update)
	if unchanged.Agent == nil || unchanged.Agent.FileSizeLimitMib != file {
		t.Fatal("omitted file limit was lost")
	}
	update.FileSizeLimitMib = &reset
	updated := execute(command.UpdateAgent, "reset-limit", &unchanged.Agent.Version, update)
	if updated.Agent == nil || updated.Agent.FileSizeLimitMib != 0 {
		t.Fatal("profile update receipt has stale file limits")
	}
	saved, err = s.GetAgent(ctx, owner, created.Agent.Ref)
	if err != nil || saved.FileSizeLimitMib != 0 {
		t.Fatal("file limit not reset")
	}
	checkCatalog(saved)
	if snapshot() != before {
		t.Fatal("same-image CREATE_AGENT rewrote the published environment")
	}
	ownerScope := resolvedComponentScope(t, ctx, r, owner)
	effects := func() [5]int {
		t.Helper()
		return readAssistantRunScopeEffects(t, ctx, pool, ownerScope.organizationID)
	}
	// Новый default image у producer отличается от уже опубликованного owner image.
	// Это не разрешает CREATE_AGENT менять существующий environment current.
	images.DefaultImageReference = "registry.invalid/kodex/roles/system@sha256:" + strings.Repeat("f", 64)
	if err := r.ConfigureRoleImages(images); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"Manager", "Architect", "Developer", "Documentation", "Security", "Lexical"} {
		key := fmt.Sprintf("role-%d", i)
		input := command.AgentInput{ProjectRef: project.Ref, Name: name, Purpose: "Isolated role", RoleDescription: "Synthetic role", RuntimeRef: "builtin-safe-runtime", Instructions: "Use only explicitly configured project resources.\n\n{{task_message}}"}
		agent := execute(command.CreateAgent, key, nil, input).Agent
		if snapshot() != before {
			t.Fatal("CREATE_AGENT rewrote helper published environment, current, binding or version history")
		}
		fresh, err := s.GetAgentRuntimeConfiguration(ctx, owner, agent.Ref)
		if err != nil || fresh.Environment.Ref != published.Ref || fresh.EnvironmentBinding.VersionRef != published.CurrentVersion.Ref || fresh.Environment.CurrentVersion.Digest != published.CurrentVersion.Digest || len(fresh.Environment.CurrentVersion.Values) != 1 || fresh.Environment.CurrentVersion.Values[0].Value != "preserve-exact" {
			t.Fatal("new role did not bind exact existing published owner environment")
		}
		createdEffects := effects()
		replay := execute(command.CreateAgent, key, nil, input).Agent
		if replay.Ref != agent.Ref || replay.RoleDefinitionRef != agent.RoleDefinitionRef || snapshot() != before || effects() != createdEffects {
			t.Fatal("creation replay changed refs or owner environment")
		}
	}
	// Пустой новый project по-прежнему получает новую initial revision и exact pin.
	second := execute(command.CreateProject, "empty-project", nil, command.ProjectInput{Name: "Fresh bootstrap environment", Language: "en"}).Project
	agent := execute(command.CreateAgent, "fresh-role", nil, command.AgentInput{ProjectRef: second.Ref, Name: "Fresh", Purpose: "Initial environment", RoleDescription: "Synthetic role", Instructions: "Use only explicitly configured project resources.\n\n{{task_message}}"}).Agent
	fresh, err := s.GetAgentRuntimeConfiguration(ctx, owner, agent.Ref)
	if err != nil || fresh.Environment.Ref == published.Ref || fresh.Environment.CurrentVersion.Ref == "" || fresh.EnvironmentBinding.VersionRef != fresh.Environment.CurrentVersion.Ref || fresh.Environment.CurrentVersion.Image.Digest != "sha256:"+strings.Repeat("f", 64) {
		t.Fatal("new project lost bootstrap initialization or exact pin")
	}
}
