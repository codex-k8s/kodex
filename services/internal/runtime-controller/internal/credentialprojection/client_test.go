package credentialprojection

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	secretbrokerv1 "github.com/codex-k8s/kodex/libs/go/secretbrokerapi/gen/secretbroker/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// TestMaterializePreservesTrustedFailureClassification checks the wrapped cause retains its Unauthenticated gRPC code.
// It exercises local error wrapping rather than calling a broker.
// TestMaterializePreservesTrustedFailureClassification проверяет сохранение кода gRPC Unauthenticated у обёрнутой причины.
// Проверяется локальная обёртка ошибки, а не обращение к брокеру.
func TestMaterializePreservesTrustedFailureClassification(t *testing.T) {
	sentinel := status.Error(codes.Unauthenticated, "closed upstream classification")
	err := materializationRPCError("materialize credentials", sentinel)
	if status.Code(errors.Unwrap(err)) != codes.Unauthenticated {
		t.Fatal("materialization failure classification was discarded")
	}
}

// TestProjectionDescriptorBindsExactExecution accepts matching synthetic execution metadata and verifies
// the returned Secret name and runtime key mapping.
// TestProjectionDescriptorBindsExactExecution принимает совпадающие синтетические метаданные выполнения и проверяет
// возвращённое имя Secret и соответствие ключей выполнения.
func TestProjectionDescriptorBindsExactExecution(t *testing.T) {
	input := projectionTestInput()
	descriptor := projectionTestDescriptor(input)
	projection, err := projectionFromDescriptor(input, descriptor)
	if err != nil {
		t.Fatalf("projectionFromDescriptor() error = %v", err)
	}
	if projection.SecretName != descriptor.SecretName || projection.RuntimeSecretKeys["SERVICE_TOKEN"] != "SERVICE_TOKEN" {
		t.Fatalf("projection = %#v", projection)
	}
}

// TestMaterializeRequestCarriesOnlyExactExecutionLocator checks every mapped workload, lease and immutable execution pin
// in the materialization request, without invoking transport authorization.
// TestMaterializeRequestCarriesOnlyExactExecutionLocator проверяет каждую передаваемую привязку нагрузки, аренды и неизменяемого выполнения
// в запросе размещения, не вызывая транспортную авторизацию.
func TestMaterializeRequestCarriesOnlyExactExecutionLocator(t *testing.T) {
	input := projectionTestInput()
	request := materializeRequest(input)
	if request.GetWorkloadInstance() != input.WorkloadInstance || request.GetLeaseRef() != input.LeaseRef ||
		request.GetFence() != input.LeaseFence || request.GetGeneration() != input.LeaseGeneration ||
		request.GetRuntimeRevisionRef() != input.RuntimeRevisionRef || request.GetRuntimeRevisionDigest() != input.RuntimeRevisionDigest ||
		request.GetSessionRef() != input.SessionRef || request.GetTurnRef() != input.TurnRef ||
		request.GetAttempt() != input.Attempt || request.GetInputDigest() != input.InputDigest {
		t.Fatalf("materialize request = %#v", request)
	}
}

// TestMaterializationRequestDigestDistinguishesAssistantEnvelope verifies ordinary and system-assistant request wrappers
// produce different 64-character digests for the same execution locator.
// TestMaterializationRequestDigestDistinguishesAssistantEnvelope проверяет, что обычная оболочка и оболочка системного помощника
// дают разные 64-символьные дайджесты для одного указателя выполнения.
func TestMaterializationRequestDigestDistinguishesAssistantEnvelope(t *testing.T) {
	input := projectionTestInput()
	projectDigest, err := MaterializationRequestDigest(input)
	if err != nil || len(projectDigest) != 64 {
		t.Fatalf("project digest = %q, err = %v", projectDigest, err)
	}
	input.AssistantScope = runtimecontract.AssistantScopeSystem
	input.ProjectRef = ""
	assistantDigest, err := MaterializationRequestDigest(input)
	if err != nil || len(assistantDigest) != 64 || assistantDigest == projectDigest {
		t.Fatalf("assistant digest = %q, err = %v", assistantDigest, err)
	}
}

// TestProjectionDescriptorRejectsEveryCrossExecutionBinding mutates descriptor pins, expiry and key-set entries
// and requires rejection of each mismatch; broker authorization and Kubernetes reads are outside this unit test.
// TestProjectionDescriptorRejectsEveryCrossExecutionBinding изменяет привязки дескриптора, срок и набор ключей
// и требует отказа при каждом несоответствии; авторизация брокера и чтение Kubernetes в этот unit-тест не входят.
func TestProjectionDescriptorRejectsEveryCrossExecutionBinding(t *testing.T) {
	input := projectionTestInput()
	tests := map[string]func(*secretbrokerv1.RuntimeCredentialProjectionDescriptor){
		"namespace":        func(value *secretbrokerv1.RuntimeCredentialProjectionDescriptor) { value.Namespace = "other" },
		"secret name":      func(value *secretbrokerv1.RuntimeCredentialProjectionDescriptor) { value.SecretName = "../secret" },
		"secret UID":       func(value *secretbrokerv1.RuntimeCredentialProjectionDescriptor) { value.SecretUid = "" },
		"resource version": func(value *secretbrokerv1.RuntimeCredentialProjectionDescriptor) { value.SecretResourceVersion = "" },
		"content digest": func(value *secretbrokerv1.RuntimeCredentialProjectionDescriptor) {
			value.ContentSha256 = strings.Repeat("A", 64)
		},
		"provider key": func(value *secretbrokerv1.RuntimeCredentialProjectionDescriptor) { value.ProviderAuthKey = "auth.json" },
		"lease":        func(value *secretbrokerv1.RuntimeCredentialProjectionDescriptor) { value.LeaseRef = "lease_other123" },
		"generation":   func(value *secretbrokerv1.RuntimeCredentialProjectionDescriptor) { value.Generation++ },
		"revision ref": func(value *secretbrokerv1.RuntimeCredentialProjectionDescriptor) {
			value.RuntimeRevisionRef = "revision_other123"
		},
		"revision digest": func(value *secretbrokerv1.RuntimeCredentialProjectionDescriptor) {
			value.RuntimeRevisionDigest = strings.Repeat("d", 64)
		},
		"session": func(value *secretbrokerv1.RuntimeCredentialProjectionDescriptor) {
			value.SessionRef = "session_other123"
		},
		"turn":    func(value *secretbrokerv1.RuntimeCredentialProjectionDescriptor) { value.TurnRef = "turn_other123" },
		"attempt": func(value *secretbrokerv1.RuntimeCredentialProjectionDescriptor) { value.Attempt++ },
		"input digest": func(value *secretbrokerv1.RuntimeCredentialProjectionDescriptor) {
			value.InputDigest = strings.Repeat("e", 64)
		},
		"expired": func(value *secretbrokerv1.RuntimeCredentialProjectionDescriptor) {
			value.ExpiresAt = timestamppb.New(time.Now().Add(-time.Minute))
		},
		"missing key": func(value *secretbrokerv1.RuntimeCredentialProjectionDescriptor) { value.RuntimeSecretKeys = nil },
		"renamed key": func(value *secretbrokerv1.RuntimeCredentialProjectionDescriptor) {
			value.RuntimeSecretKeys[0].SecretKey = "OTHER_TOKEN"
		},
		"duplicate key": func(value *secretbrokerv1.RuntimeCredentialProjectionDescriptor) {
			value.RuntimeSecretKeys = append(value.RuntimeSecretKeys, proto.Clone(value.RuntimeSecretKeys[0]).(*secretbrokerv1.RuntimeCredentialProjectionKey))
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			candidate := proto.Clone(projectionTestDescriptor(input)).(*secretbrokerv1.RuntimeCredentialProjectionDescriptor)
			mutate(candidate)
			if _, err := projectionFromDescriptor(input, candidate); err == nil {
				t.Fatal("cross-execution credential descriptor was accepted")
			}
		})
	}
}

// projectionTestInput returns synthetic execution pins and one required runtime-secret key.
// It is a descriptor-check fixture, not a complete runnable input or an issued lease.
// projectionTestInput возвращает синтетические привязки выполнения и один обязательный ключ секрета выполнения.
// Это образец проверки дескриптора, а не полный вход для запуска или выданная аренда.
func projectionTestInput() runtimecontract.RunnerInput {
	return runtimecontract.RunnerInput{
		WorkloadInstance: "runtime-controller-pod", LeaseRef: "lease_abcdefgh", LeaseFence: "fence-3", LeaseGeneration: 3, RuntimeRevisionRef: "revision_abcdefgh",
		RuntimeRevisionDigest: strings.Repeat("a", 64), SessionRef: "session_abcdefgh", TurnRef: "turn_abcdefgh",
		Attempt: 2, InputDigest: strings.Repeat("b", 64),
		SecretProjections: []runtimecontract.RuntimeSecretProjection{{Name: "SERVICE_TOKEN"}},
	}
}

// projectionTestDescriptor builds matching synthetic Secret metadata from the supplied execution pins,
// with one runtime key and an expiry one minute ahead of construction time.
// projectionTestDescriptor создаёт совпадающие синтетические метаданные Secret по переданным привязкам выполнения,
// с одним ключом выполнения и сроком на минуту позже момента создания.
func projectionTestDescriptor(input runtimecontract.RunnerInput) *secretbrokerv1.RuntimeCredentialProjectionDescriptor {
	return &secretbrokerv1.RuntimeCredentialProjectionDescriptor{
		Namespace: "kodex-runtime", SecretName: "runtime-credentials-0123456789abcdef0123456789abcdef01234567",
		SecretUid: "40000000-0000-4000-8000-000000000001", SecretResourceVersion: "19",
		ContentSha256: strings.Repeat("c", 64), ProviderAuthKey: "provider-auth.json",
		RuntimeSecretKeys: []*secretbrokerv1.RuntimeCredentialProjectionKey{{Name: "SERVICE_TOKEN", SecretKey: "SERVICE_TOKEN"}},
		LeaseRef:          input.LeaseRef, Generation: input.LeaseGeneration, RuntimeRevisionRef: input.RuntimeRevisionRef,
		RuntimeRevisionDigest: input.RuntimeRevisionDigest, SessionRef: input.SessionRef, TurnRef: input.TurnRef,
		Attempt: input.Attempt, InputDigest: input.InputDigest, ExpiresAt: timestamppb.New(time.Now().Add(time.Minute)),
	}
}

// TestGatewayConfirmationBinding requires an unambiguous broker confirmation for the current turn,
// preserving materialization without the optimization when either peer lacks a compatible version.
// TestGatewayConfirmationBinding требует однозначное подтверждение брокера для текущего хода,
// сохраняя материализацию без ускорения при несовместимых версиях участников.
func TestGatewayConfirmationBinding(t *testing.T) {
	input := projectionTestInput()
	input.Mode, input.Provider = runtimecontract.RunnerModeTurn, "opencode"
	input.ModelProvider = &runtimecontract.ModelProviderConfiguration{ProviderID: "fixture"}
	input.ProviderCredentialRef = "pcr_fixture1"
	descriptor := projectionTestDescriptor(input)
	descriptor.GatewayApiKeyConfirmation = &secretbrokerv1.GatewayAPIKeyConfirmation{
		DefinitionKey: input.ModelProvider.DefinitionKey(), CredentialRevisionRef: input.ProviderCredentialRef,
	}
	wire, err := proto.Marshal(descriptor)
	if err != nil {
		t.Fatal(err)
	}
	var decoded secretbrokerv1.RuntimeCredentialProjectionDescriptor
	if err := proto.Unmarshal(wire, &decoded); err != nil {
		t.Fatal(err)
	}
	result, err := projectionFromDescriptor(input, &decoded)
	if err != nil || !result.GatewayAPIKeyConfirmed {
		t.Fatalf("confirmed gateway key lost: %v", err)
	}
	for name, mutate := range map[string]func(*runtimecontract.RunnerInput, *secretbrokerv1.RuntimeCredentialProjectionDescriptor){
		"old broker": func(_ *runtimecontract.RunnerInput, d *secretbrokerv1.RuntimeCredentialProjectionDescriptor) {
			d.GatewayApiKeyConfirmation = nil
		},
		"other definition": func(_ *runtimecontract.RunnerInput, d *secretbrokerv1.RuntimeCredentialProjectionDescriptor) {
			d.GatewayApiKeyConfirmation.DefinitionKey += "-other"
		},
		"new credential": func(i *runtimecontract.RunnerInput, _ *secretbrokerv1.RuntimeCredentialProjectionDescriptor) {
			i.ProviderCredentialRef += "2"
		},
		"warm": func(i *runtimecontract.RunnerInput, _ *secretbrokerv1.RuntimeCredentialProjectionDescriptor) {
			i.Mode = runtimecontract.RunnerModeWarm
		},
		"unknown variant": func(_ *runtimecontract.RunnerInput, d *secretbrokerv1.RuntimeCredentialProjectionDescriptor) {
			d.GatewayApiKeyConfirmation.ProtoReflect().SetUnknown([]byte{0x18, 0x01})
		},
	} {
		t.Run(name, func(t *testing.T) {
			turn, desc := input, proto.Clone(descriptor).(*secretbrokerv1.RuntimeCredentialProjectionDescriptor)
			mutate(&turn, desc)
			projection, err := projectionFromDescriptor(turn, desc)
			if err != nil || projection.GatewayAPIKeyConfirmed {
				t.Fatalf("conservative fallback lost: %v", err)
			}
		})
	}
	descriptor.Generation++
	if _, err := projectionFromDescriptor(input, descriptor); err == nil {
		t.Fatal("confirmation bypassed generation check")
	}
}
