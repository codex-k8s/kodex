package app

import (
	"context"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// operationLatency tracks catalog contention and execution continuity without session or subject labels.
// operationLatency измеряет задержки каталогов и исполнения без меток сеансов и пользователей.
func operationLatency() *prometheus.HistogramVec {
	return prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "kodex_control_plane_operation_duration_seconds",
		Help:    "Time spent in catalog reads, stream recovery, claims and lease renewals including authorization.",
		Buckets: []float64{0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2, 3, 4, 5, 8, 10},
	}, []string{"operation", "outcome"})
}

// observeOperation records one observation per selected RPC and preserves the original response and error.
// observeOperation фиксирует одно наблюдение на выбранный RPC, сохраняя исходные ответ и ошибку.
func observeOperation(histogram *prometheus.HistogramVec) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, request any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		var operation string
		switch info.FullMethod {
		case cp.PlatformQueryService_GetOverview_FullMethodName:
			operation = "OVERVIEW_GET"
		case cp.PlatformQueryService_ListRuns_FullMethodName:
			operation = "RUNS_LIST"
		case cp.RuntimeWorkService_ClaimExecution_FullMethodName:
			operation = "CLAIM"
		case cp.RuntimeWorkService_RenewExecution_FullMethodName:
			operation = "RENEW"
		case cp.PlatformQueryService_GetRunGraph_FullMethodName:
			operation = "RUN_GRAPH"
		default:
			return next(ctx, request)
		}
		start := time.Now()
		result, err := next(ctx, request)
		outcome := "ok"
		switch status.Code(err) {
		case codes.OK:
		case codes.DeadlineExceeded:
			outcome = "deadline"
		case codes.Canceled:
			outcome = "canceled"
		default:
			outcome = "error"
		}
		histogram.WithLabelValues(operation, outcome).Observe(time.Since(start).Seconds())
		return result, err
	}
}
