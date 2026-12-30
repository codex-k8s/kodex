package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/managedkubernetes"
	"github.com/codex-k8s/kodex/services/jobs/artifact-retention/internal/capture"
)

// captureAvailability simulates a failed protected check followed by recovery, with no pending task.
// captureAvailability воспроизводит отказ защищённой проверки и восстановление без ожидающих задач.
type captureAvailability struct {
	capture.Owner
	stop                       context.CancelFunc
	checks, heartbeats, claims int
}

// Check reports the producer revision only on the second call after scanner recovery.
// Check сообщает ревизию производителя только при втором вызове после восстановления сканера.
func (probe *captureAvailability) Check(context.Context) (uint32, error) {
	probe.checks++
	if probe.checks == 1 {
		return 0, capture.ErrNotReady
	}
	return managedkubernetes.CaptureContractRevision, nil
}

// HeartbeatCapture records that the worker has published its readiness to accept work.
// HeartbeatCapture фиксирует сообщение обработчика о готовности принять работу.
func (probe *captureAvailability) HeartbeatCapture(context.Context, string, uint32) error {
	probe.heartbeats++
	return nil
}

// ClaimCapture stops the loop on the first attempt so a premature claim fails the test.
// ClaimCapture завершает цикл на первой попытке, позволяя обнаружить преждевременный захват.
func (probe *captureAvailability) ClaimCapture(context.Context, string, int64) (*capture.Claim, error) {
	probe.claims++
	probe.stop()
	return nil, nil
}

// TestCaptureLoopWaitsForProducer proves no heartbeat or claim is issued while the scanner is unavailable.
// TestCaptureLoopWaitsForProducer проверяет отсутствие сигнала готовности и захвата при недоступном сканере.
func TestCaptureLoopWaitsForProducer(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	probe := &captureAvailability{stop: cancel}
	processor := capture.NewProcessor(probe, probe)
	config := Config{InstanceID: "retention-0", CaptureLease: time.Minute, OperationTimeout: time.Second,
		CaptureTimeout: time.Second, CapturePollInterval: time.Millisecond}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	err := runCaptureLoop(processor, newRetentionMetrics(), logger, config)(ctx)
	if !errors.Is(err, context.Canceled) || probe.checks != 2 || probe.heartbeats != 1 || probe.claims != 1 {
		t.Fatalf("unexpected capture lifecycle: checks=%d heartbeats=%d claims=%d error=%v", probe.checks, probe.heartbeats, probe.claims, err)
	}
}
