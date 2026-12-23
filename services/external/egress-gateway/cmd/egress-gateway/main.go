package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/codex-k8s/kodex/libs/go/observability/errorclass"
	"github.com/codex-k8s/kodex/services/external/egress-gateway/internal/app"
)

// version identifies the built gateway release in startup diagnostics.
// version обозначает версию собранного шлюза в диагностике запуска.
var version = "dev"

// main owns root contexts, termination signals, and the gateway lifecycle.
// main владеет корневыми контекстами, сигналами завершения и жизненным циклом шлюза.
func main() {
	base := context.Background()
	lifecycle, stop := signal.NotifyContext(base, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := app.Run(lifecycle, base, version); err != nil {
		slog.New(slog.NewJSONHandler(os.Stderr, nil)).Error("egress gateway runtime stopped with failure", "version", version, errorclass.Cause(err))
		os.Exit(1)
	}
}
