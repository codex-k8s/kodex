package app

import (
	"context"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestOperationLatency verifies closed labels and that observation cannot change the call result.
// TestOperationLatency проверяет закрытый набор меток и неизменность результата вызова.
func TestOperationLatency(t *testing.T) {
	histogram := operationLatency()
	registry := prometheus.NewRegistry()
	registry.MustRegister(histogram)
	handler := observeOperation(histogram)
	for _, method := range []string{cp.PlatformQueryService_GetOverview_FullMethodName, cp.PlatformQueryService_ListRuns_FullMethodName, cp.RuntimeWorkService_ClaimExecution_FullMethodName, cp.RuntimeWorkService_RenewExecution_FullMethodName, cp.PlatformQueryService_GetRunGraph_FullMethodName, "unknown"} {
		for _, code := range []codes.Code{codes.OK, codes.Canceled, codes.DeadlineExceeded, codes.Unavailable} {
			failure := status.Error(code, "fixture")
			response, err := handler(t.Context(), nil, &grpc.UnaryServerInfo{FullMethod: method}, func(context.Context, any) (any, error) { return method, failure })
			if response != method || err != failure {
				t.Fatal("interceptor changed RPC outcome")
			}
		}
	}
	families, err := registry.Gather()
	if err != nil || len(families) != 1 || len(families[0].Metric) != 20 {
		t.Fatal("unexpected series")
	}
	for _, m := range families[0].Metric {
		if m.Histogram.GetSampleCount() != 1 {
			t.Fatal("double observation")
		}
	}
}
