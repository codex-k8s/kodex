package grpc

import (
	"context"
	"errors"
	"strings"
	"testing"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	promptservice "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/prompt"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestInitialInstructionError keeps author diagnostics separate from ordinary failures and cancellation.
// TestInitialInstructionError отделяет ошибки шаблона автора от прочих отказов и отмены.
func TestInitialInstructionError(t *testing.T) {
	diagnostics := promptservice.Validate("QA\n{{.missing_in_qa193}}\n{{task_message}}", promptservice.Catalog())
	if len(diagnostics) != 1 {
		t.Fatal("expected one unknown variable")
	}
	rejected := &promptservice.InstructionError{Diagnostic: diagnostics[0]}
	if !errors.Is(rejected, errs.ErrInvalid) || strings.Contains(rejected.Error(), "missing_in_qa193") {
		t.Fatal("unexpected public command error")
	}
	mapped := status.Convert(initialInstructionError(rejected))
	if mapped.Code() != codes.InvalidArgument || len(mapped.Details()) != 1 {
		t.Fatal("expected one typed detail")
	}
	item := mapped.Details()[0].(*controlplanev1.PromptTemplateErrorDetail).GetDiagnostics()[0]
	if item.GetLine() != 2 || item.GetVariableName() != "missing_in_qa193" || item.GetCode() != "PROMPT_TEMPLATE_VARIABLE_UNKNOWN" {
		t.Fatalf("unexpected position or code: %v", item)
	}
	if status.Code(initialInstructionError(errors.Join(context.Canceled, rejected))) != codes.Canceled || len(status.Convert(initialInstructionError(errs.ErrInvalid)).Details()) != 0 {
		t.Fatal("non-template failure must retain original mapping")
	}
}

// TestPromptTemplateErrorCarriesOnlyTypedDiagnostics checks invalid templates retain the fixed
// InvalidArgument message and one typed detail with exact diagnostic code, variable and source
// position.
// TestPromptTemplateErrorCarriesOnlyTypedDiagnostics проверяет фиксированные InvalidArgument
// message и единственный typed detail неверного шаблона с точными кодом, переменной и позицией
// диагностики.
func TestPromptTemplateErrorCarriesOnlyTypedDiagnostics(t *testing.T) {
	err := promptTemplateError([]promptservice.Diagnostic{{
		Severity: "ERROR", Code: "PROMPT_TEMPLATE_VARIABLE_UNKNOWN",
		Message: "Prompt template contains an unknown variable",
		Line:    2, Column: 4, VariableName: "unknown.value",
	}})
	mapped := status.Convert(err)
	if mapped.Code() != codes.InvalidArgument || mapped.Message() != "prompt template is invalid" || len(mapped.Details()) != 1 {
		t.Fatalf("status = code=%s message=%q details=%d", mapped.Code(), mapped.Message(), len(mapped.Details()))
	}
	detail, ok := mapped.Details()[0].(*controlplanev1.PromptTemplateErrorDetail)
	if !ok || len(detail.GetDiagnostics()) != 1 {
		t.Fatalf("detail = %#v", mapped.Details())
	}
	diagnostic := detail.GetDiagnostics()[0]
	if diagnostic.GetVariableName() != "unknown.value" || diagnostic.GetLine() != 2 || diagnostic.GetColumn() != 4 || diagnostic.GetCode() != "PROMPT_TEMPLATE_VARIABLE_UNKNOWN" {
		t.Fatalf("diagnostic = %#v", diagnostic)
	}
}

// TestPromptDiagnosticsHaveError checks absent or warning-only diagnostics are not failures while
// a collection containing an ERROR is recognized.
// TestPromptDiagnosticsHaveError проверяет отсутствие отказа у отсутствующей либо только
// warning-диагностики и распознавание набора с ERROR.
func TestPromptDiagnosticsHaveError(t *testing.T) {
	if promptDiagnosticsHaveError(nil) || promptDiagnosticsHaveError([]promptservice.Diagnostic{{Severity: "WARNING"}}) {
		t.Fatal("non-error diagnostics were accepted as a prompt failure")
	}
	if !promptDiagnosticsHaveError([]promptservice.Diagnostic{{Severity: "WARNING"}, {Severity: "ERROR", Code: "CAPABILITY_REQUIRED"}}) {
		t.Fatal("error diagnostic was not detected")
	}
}
