package callback

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestTurnDeadlineProgress verifies an authenticated cold progress receipt after owner admission.
// TestTurnDeadlineProgress проверяет подтверждение прогресса нового Pod после допуска владельца.
func TestTurnDeadlineProgress(t *testing.T) {
	for _, scenario := range []string{"accepted", "owner denied", "other activity", "unregistered", "foreign fence", "foreign generation", "foreign turn"} {
		t.Run(scenario, func(t *testing.T) {
			manager, _, input, _, ticket := providerCredentialRefreshRouteFixture(t)
			coordinator := NewCoordinator()
			registered := input
			code := "MODEL_REQUEST_RUNNING"
			want := http.StatusNoContent
			client := &providerProcessProgressClient{before: func() {}}
			switch scenario {
			case "owner denied":
				client.err = status.Error(codes.FailedPrecondition, "denied")
				want = http.StatusConflict
			case "other activity":
				code = "WORKLOAD_SCHEDULED"
			case "foreign fence":
				registered.LeaseFence += "x"
			case "foreign generation":
				registered.LeaseGeneration++
			case "foreign turn":
				registered.TurnRef += "x"
			}
			if scenario != "unregistered" {
				coordinator.Register(registered)
			}
			limit := time.Now().UTC().Add(120 * time.Second)
			coordinator.SetTurnDeadline(registered, limit)
			coordinator.SetTurnDeadline(input, limit.Add(time.Hour))
			server := &Server{manager: manager, coordinator: coordinator, config: Config{RequestTimeout: time.Second}, control: &controlplaneclient.Client{Runtime: client}, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
			raw, _ := json.Marshal(runtimecontract.RunnerProgressRequest{RuntimeRevisionDigest: input.RuntimeRevisionDigest, Progress: code})
			request := httptest.NewRequest(http.MethodPost, "/v1/executions/"+input.LeaseRef+"/progress", bytes.NewReader(raw))
			request.Header.Set("Authorization", "Bearer "+ticket)
			bindTestExecutionHeaders(request, input, "progress")
			response := httptest.NewRecorder()
			server.route(response, request)
			expected := ""
			if scenario == "accepted" {
				expected = limit.Format(time.RFC3339Nano)
			}
			if response.Code != want || len(client.requests) != 1 || response.Header().Get("X-Kodex-Turn-Deadline") != expected || response.Code == http.StatusNoContent && response.Body.Len() != 0 {
				t.Fatal("deadline or progress admission changed")
			}
		})
	}
}

// TestTurnDeadlineWarmRace starts the wait before the tracker, then verifies expiry propagation,
// replacement, cancellation and cleanup without real-time delays or controller resources.
// TestTurnDeadlineWarmRace начинает ожидание до наблюдателя и проверяет передачу срока, замену,
// отмену и очистку без реального ожидания и ресурсов контроллера.
func TestTurnDeadlineWarmRace(t *testing.T) {
	for _, scenario := range []string{"ready", "parent earlier", "complete", "replaced", "cancelled", "workflow"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				coordinator := NewCoordinator()
				input := validWarmExecutionInput()
				compatibility := strings.Repeat("a", 64)
				coordinator.Register(input)
				if err := coordinator.EnqueueWarm(input, compatibility); err != nil {
					t.Fatal(err)
				}
				turn, ok := coordinator.NextWarm(t.Context(), compatibility)
				if !ok {
					t.Fatal("warm turn missing")
				}
				deadline := time.Now().Add(time.Minute)
				if scenario == "workflow" {
					turn.ExecutionDeadline = &runtimecontract.RuntimeExecutionDeadline{EffectiveDeadlineAt: deadline}
					if !coordinator.turnDeadline(t.Context(), turn).IsZero() {
						t.Fatal("workflow acquired a local deadline")
					}
					return
				}
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				result := make(chan time.Time, 1)
				go func() { result <- coordinator.turnDeadline(ctx, turn) }()
				synctest.Wait()
				if len(result) != 0 {
					t.Fatal("early progress did not wait for the tracker")
				}
				var expected time.Time
				switch scenario {
				case "ready":
					expected = deadline
					coordinator.SetTurnDeadline(input, deadline)
				case "parent earlier":
					coordinator.SetTurnDeadline(input, time.Time{})
				case "complete":
					coordinator.Complete(input.LeaseRef)
				case "replaced":
					input.LeaseGeneration++
					coordinator.Register(input)
					coordinator.SetTurnDeadline(input, deadline)
				case "cancelled":
					cancel()
				}
				synctest.Wait()
				if len(result) != 1 || !(<-result).Equal(expected) {
					t.Fatal("wrong deadline after waiting for tracker")
				}
			})
		})
	}
}
