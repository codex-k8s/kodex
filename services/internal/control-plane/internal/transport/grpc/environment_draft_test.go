package grpc

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestEnvironmentDraftPolicyRoundTrip checks the default runtime environment policy survives draft
// response and domain-input conversion without field changes.
// TestEnvironmentDraftPolicyRoundTrip проверяет сохранение default runtime environment policy при
// преобразовании draft response обратно в доменный input без изменения полей.
func TestEnvironmentDraftPolicyRoundTrip(t *testing.T) {
	policy := runtimecontract.DefaultRuntimeEnvironmentPolicy()
	draft := castEnvironmentDraft(&entity.RuntimeEnvironmentDraft{
		Specification: entity.RuntimeEnvironmentDraftSpecification{Policy: policy},
	})
	spec, err := domainEnvironmentDraftSpecification(draft.Specification)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(spec.Policy, policy) {
		t.Fatalf("policy changed through draft response: got %#v, want %#v", spec.Policy, policy)
	}
}

// TestEnvironmentDraftResourceDefaultsRoundTrip exercises sparse owner input and persisted draft
// readback while checking fully resolved Pod values and closed rejection of explicit zero.
// TestEnvironmentDraftResourceDefaultsRoundTrip проверяет неполный вход владельца, чтение
// сохранённого черновика, эффективные количества Pod и отказ при явном нуле.
func TestEnvironmentDraftResourceDefaultsRoundTrip(t *testing.T) {
	base := runtimecontract.DefaultRuntimeEnvironmentPolicy()
	input := castEnvironmentDraft(&entity.RuntimeEnvironmentDraft{Specification: entity.RuntimeEnvironmentDraftSpecification{Policy: base}}).Specification
	cpu, disk := int64(1200), int64(8192)
	input.Policy.ResourceOverrides = &controlplanev1.RuntimeResourcePolicyInput{CpuRequestMilli: &cpu, EphemeralStorageLimitMib: &disk}
	spec, err := domainEnvironmentDraftSpecification(input)
	if err != nil {
		t.Fatal(err)
	}
	expected := base.Resources
	expected.CPURequestMilli, expected.EphemeralStorageLimitMiB = cpu, disk
	if spec.Policy.Resources != expected || len(spec.DefaultedResources) != 4 {
		t.Fatal("runtime defaults did not preserve the explicit values and omissions")
	}
	stored, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	var restored entity.RuntimeEnvironmentDraftSpecification
	if err := json.Unmarshal(stored, &restored); err != nil {
		t.Fatal(err)
	}
	view := castEnvironmentDraft(&entity.RuntimeEnvironmentDraft{Specification: restored}).GetSpecification().GetPolicy()
	overrides := view.GetResourceOverrides()
	if overrides == nil || overrides.CpuLimitMilli != nil || overrides.MemoryRequestMib != nil || overrides.GetCpuRequestMilli() != cpu || overrides.GetEphemeralStorageLimitMib() != disk || view.GetResources().GetMemoryLimitMib() != base.Resources.MemoryLimitMiB {
		t.Fatal("draft wire response lost the explicit/omitted distinction")
	}
	zero := int64(0)
	input.Policy.ResourceOverrides.CpuRequestMilli = &zero
	if _, err := domainEnvironmentDraftSpecification(input); err == nil {
		t.Fatal("explicit zero was accepted as an omitted request")
	}
	limit := int64(100)
	input.Policy.ResourceOverrides.CpuRequestMilli = nil
	input.Policy.ResourceOverrides.CpuLimitMilli = &limit
	if _, err := domainEnvironmentDraftSpecification(input); err == nil {
		t.Fatal("an explicit limit below the default request was accepted")
	}
}

// TestPublishedEnvironmentDraftRejectsIncompleteOwnerResult checks incomplete or mismatched
// environment/draft/impact results fail Internal while consistent publication pins are accepted.
// TestPublishedEnvironmentDraftRejectsIncompleteOwnerResult проверяет Internal для неполных либо
// несогласованных environment/draft/impact results и принятие согласованных привязок публикации.
func TestPublishedEnvironmentDraftRejectsIncompleteOwnerResult(t *testing.T) {
	for _, result := range []command.Result{
		{},
		{RuntimeEnvironmentDraft: &entity.RuntimeEnvironmentDraft{State: "PUBLISHED"}},
		{RuntimeEnvironment: &entity.RuntimeEnvironmentSet{Ref: "environment-test"}},
		{RuntimeEnvironment: &entity.RuntimeEnvironmentSet{Ref: "environment-test"}, RuntimeEnvironmentDraft: &entity.RuntimeEnvironmentDraft{State: "PUBLISHED", PublishedEnvironmentRef: "other"}},
	} {
		response, err := castPublishedEnvironmentDraft(result)
		if response != nil || status.Code(err) != codes.Internal {
			t.Fatalf("incomplete owner result was accepted: %v", err)
		}
	}
	result := command.Result{RuntimeEnvironment: &entity.RuntimeEnvironmentSet{Ref: "environment-test", Version: 1, CurrentVersion: entity.RuntimeEnvironmentVersion{Ref: "revision-test", Digest: "validated"}},
		RuntimeEnvironmentDraft: &entity.RuntimeEnvironmentDraft{Ref: "draft-test", State: "PUBLISHED", Version: 2, ValidationDigest: "validated", PublishedEnvironmentRef: "environment-test"},
		RevisionImpactPlan:      &entity.RevisionImpactPlan{Ref: "plan-test", Digest: "plan-digest", Kind: "RUNTIME_ENVIRONMENT", State: "APPLIED", Version: 2, DraftRef: "draft-test", DraftVersion: 1, TargetDigest: "validated", PublishedRevisionRef: "revision-test"}}
	response, err := castPublishedEnvironmentDraft(result)
	if err != nil || response.Environment.Ref != "environment-test" {
		t.Fatalf("complete owner result: %v", err)
	}
	result.RevisionImpactPlan.PublishedRevisionRef = "other"
	if response, err := castPublishedEnvironmentDraft(result); response != nil || status.Code(err) != codes.Internal {
		t.Fatal("mismatched plan effect accepted")
	}
}

// TestEnvironmentDraftPreservesAbsentPolicy checks an absent draft policy stays absent in protobuf
// and remains the zero domain policy after roundtrip.
// TestEnvironmentDraftPreservesAbsentPolicy проверяет сохранение отсутствующей policy черновика в
// Protobuf и нулевой доменной policy после roundtrip.
func TestEnvironmentDraftPreservesAbsentPolicy(t *testing.T) {
	draft := castEnvironmentDraft(&entity.RuntimeEnvironmentDraft{})
	if draft.Specification.Policy != nil {
		t.Fatal("absent policy was materialized")
	}
	spec, err := domainEnvironmentDraftSpecification(draft.Specification)
	if err != nil || !reflect.DeepEqual(spec.Policy, runtimecontract.RuntimeEnvironmentPolicy{}) {
		t.Fatalf("absent policy round trip: %v", err)
	}
}

// TestEnvironmentDraftRejectsInvalidPolicyAsInvalidArgument checks create and save reject invalid
// policy as InvalidArgument before using any configured domain service.
// TestEnvironmentDraftRejectsInvalidPolicyAsInvalidArgument проверяет InvalidArgument при create и
// save неверной policy до использования настроенного доменного сервиса.
func TestEnvironmentDraftRejectsInvalidPolicyAsInvalidArgument(t *testing.T) {
	server := &Server{}
	request := &controlplanev1.CreateRuntimeEnvironmentDraftRequest{Specification: &controlplanev1.RuntimeEnvironmentDraftSpecification{
		Policy: &controlplanev1.RuntimeEnvironmentPolicyInput{
			Resources:        &controlplanev1.RuntimeResourcePolicy{},
			KubernetesAccess: controlplanev1.RuntimeKubernetesAccessKind_RUNTIME_KUBERNETES_ACCESS_KIND_UNSPECIFIED,
		},
	}}
	if _, err := server.CreateRuntimeEnvironmentDraft(context.Background(), request); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("invalid policy returned %v", status.Code(err))
	}
	if _, err := server.SaveRuntimeEnvironmentDraft(context.Background(), &controlplanev1.SaveRuntimeEnvironmentDraftRequest{Specification: request.Specification}); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("invalid saved policy returned %v", status.Code(err))
	}
}

// TestStageTimeoutsDraftRoundTrip verifies typed and sparse policy inputs preserve all deadlines and reject contradictory overrides.
// TestStageTimeoutsDraftRoundTrip проверяет сохранение всех сроков для полного и неполного набора ресурсов и отказ при расхождении полей.
func TestStageTimeoutsDraftRoundTrip(t *testing.T) {
	policy := runtimecontract.DefaultRuntimeEnvironmentPolicyWithoutDigests()
	values := [...]int64{25, 22, 360, 57, 38, 4, 19, 114, 118, 180, 120}
	policy.Resources.ImagePullSeconds = &values[0]
	policy.Resources.WorkspaceInitSeconds = &values[1]
	policy.Resources.ModelRequestSeconds = &values[2]
	policy.Resources.ModelFirstDeltaSeconds = &values[9]
	policy.Resources.ModelIdleSeconds = &values[10]
	policy.Resources.ToolSeconds = &values[3]
	policy.Resources.CommandSeconds = &values[4]
	policy.Resources.StopSeconds = &values[5]
	policy.Resources.CheckpointSeconds = &values[6]
	policy.Resources.ResultTransferSeconds = &values[7]
	policy.Resources.TerminalReportSeconds = &values[8]

	want, err := runtimecontract.NormalizeRuntimeEnvironmentPolicy(policy)
	if err != nil {
		t.Fatal(err)
	}
	for _, defaults := range [][]string{nil, {"cpuLimitMilli"}} {
		draft := castEnvironmentDraft(&entity.RuntimeEnvironmentDraft{Specification: entity.RuntimeEnvironmentDraftSpecification{Policy: want, DefaultedResources: defaults}})
		spec, err := domainEnvironmentDraftSpecification(draft.GetSpecification())
		if err != nil || !reflect.DeepEqual(spec.Policy, want) {
			t.Fatalf("stage deadlines changed on readback: %v", err)
		}
		if overrides := draft.Specification.Policy.ResourceOverrides; overrides != nil {
			for _, field := range []**int64{&overrides.ModelRequestSeconds, &overrides.ModelFirstDeltaSeconds, &overrides.ModelIdleSeconds} {
				saved := *field
				*field = overrides.ToolSeconds
				if _, err := domainEnvironmentDraftSpecification(draft.Specification); err == nil {
					t.Fatal("contradictory timeouts accepted")
				}
				*field = saved
			}
		}
	}
}
