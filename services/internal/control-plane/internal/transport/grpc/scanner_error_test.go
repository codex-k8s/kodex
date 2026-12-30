package grpc

import (
	"fmt"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestScannerError checks that a wrapped failure remains distinguishable from a general outage.
// TestScannerError отличает обёрнутую ошибку сканера от общего отказа сервиса.
func TestScannerError(t *testing.T) {
	s := status.Convert(transportError(fmt.Errorf("private: %w", errs.ErrArtifactScannerUnavailable)))
	if s.Code() != codes.Unavailable || len(s.Details()) != 1 {
		t.Fatal(s.Code())
	}
	info, ok := s.Details()[0].(*errdetails.ErrorInfo)
	if !ok || info.GetReason() != "ARTIFACT_SCANNER_UNAVAILABLE" || len(info.GetMetadata()) != 0 || s.Message() != "artifact scanner is unavailable" {
		t.Fatal("incorrect public scanner reason")
	}
}
