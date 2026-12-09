package opencode

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestNativeV2MaterializedTemplatesOnWire reads owner-produced instruction fixtures. Each turn
// uses a new private configuration and continues the same native state through the SQLite checkpoint.
// TestNativeV2MaterializedTemplatesOnWire использует материализации владельца и новую приватную
// конфигурацию каждого хода с сохранением native state через checkpoint.
func TestNativeV2MaterializedTemplatesOnWire(t *testing.T) {
	binary := qualifiedV2Binary(t)
	path := os.Getenv("KODEX_TEST_TEMPLATE_WIRE_FIXTURE")
	if path == "" {
		t.Skip("run make test-opencode-native with owner materialization fixtures")
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) > 1<<20 {
		t.Fatal("owner wire fixtures unavailable")
	}
	var cases []struct {
		Name     string                      `json:"name"`
		Input    runtimecontract.RunnerInput `json:"input"`
		Expected string                      `json:"expected"`
		SHA256   string                      `json:"sha256"`
	}
	if json.Unmarshal(raw, &cases) != nil || len(cases) != 4 {
		t.Fatal("invalid owner wire fixtures")
	}
	requests := make(chan []byte, len(cases))
	model := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(io.LimitReader(request.Body, 4<<20))
		if err != nil || request.URL.Path != "/v1/chat/completions" {
			response.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case requests <- body:
			writeV2FixtureReply(response)
		default:
			response.WriteHeader(http.StatusTooManyRequests)
		}
	}))
	defer model.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	location := t.TempDir()
	if err := os.Chmod(location, 0o700); err != nil {
		t.Fatal(err)
	}
	var previous Checkpoint
	var source string
	for index, fixture := range cases {
		digest := sha256.Sum256([]byte(fixture.Input.Instructions))
		if hex.EncodeToString(digest[:]) != fixture.SHA256 {
			t.Fatal("owner materialization digest mismatch")
		}
		if _, err := runtimecontract.DecodePromptService(fixture.Input); err != nil {
			t.Fatal(err)
		}
		home := t.TempDir()
		if err := os.Chmod(home, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, directory := range []string{"config", "cache", "data", "state"} {
			if err := os.Mkdir(filepath.Join(home, directory), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if index > 0 {
			if err := RestoreV2StateCheckpoint(filepath.Join(home, "data"), source, previous.SessionID, previous.SHA256); err != nil {
				t.Fatal(err)
			}
		}
		_, err := InstallCurrentInstructions(home, fixture.Input.Instructions)
		if err != nil {
			t.Fatal(err)
		}
		server := startV2Fixture(t, binary, home, location, model.URL+"/v1")
		sessionID := previous.SessionID
		if index == 0 {
			sessionID = newV2FixtureSession(t, ctx, server.Client)
		}
		input := Input{ID: fmt.Sprintf("msg_template%024d", index), Text: fmt.Sprintf("SYNTHETIC_TEMPLATE_BUSINESS_%d", index), Delivery: DeliverySteer}
		result, err := server.Client.ExecuteV2Turn(ctx, sessionID, location, input, nil)
		if err != nil || result.FinalText != "fixture response" {
			t.Fatalf("materialized V2 turn failed: case=%s err=%v", fixture.Name, err)
		}
		select {
		case captured := <-requests:
			var body struct {
				Messages []struct{ Role, Content string }
			}
			if json.Unmarshal(captured, &body) != nil {
				t.Fatal("model request is not inspectable")
			}
			var currentInstructions strings.Builder
			for _, message := range body.Messages {
				if message.Role == "system" || message.Role == "developer" {
					currentInstructions.WriteString(message.Content)
				}
			}
			if !strings.Contains(currentInstructions.String(), fixture.Expected) {
				t.Fatal("current owner materialization missing from model wire")
			}
			for previousIndex := 0; previousIndex < index; previousIndex++ {
				if previous := cases[previousIndex].Expected; previous != fixture.Expected && strings.Contains(string(captured), previous) {
					t.Fatal("previous owner materialization reached model wire")
				}
			}
			for business := 0; business <= index; business++ {
				if strings.Count(string(captured), fmt.Sprintf("SYNTHETIC_TEMPLATE_BUSINESS_%d", business)) != 1 {
					t.Fatal("native business input lost or duplicated")
				}
			}
		case <-ctx.Done():
			t.Fatal("model request was not observed")
		}
		source = filepath.Join(t.TempDir(), "native-state.json")
		previous, err = server.WriteV2StateCheckpoint(ctx, sessionID, source)
		if err != nil {
			t.Fatal(err)
		}
	}
}
