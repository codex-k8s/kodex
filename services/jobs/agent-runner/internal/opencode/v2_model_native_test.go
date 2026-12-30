package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestNativeV2RestoredModel uses the actual engine and a stopped database. The replacement process
// only receives the new route and must still deliver settled history to the next model once.
// TestNativeV2RestoredModel запускает настоящий движок и восстанавливает остановленную базу.
// Второй процесс получает только новый маршрут и передаёт историю следующей модели один раз.
func TestNativeV2RestoredModel(t *testing.T) {
	binary := qualifiedV2Binary(t)
	for _, providerID := range []string{"fixture", "second"} {
		t.Run(providerID, func(t *testing.T) {
			testRestoredModel(t, binary, providerID)
		})
	}
}

// testRestoredModel verifies a model change both within a provider and across providers. A third
// process must recover the updated binding from disk without replaying either request.
// testRestoredModel проверяет смену модели внутри одного провайдера и между провайдерами.
// Третий процесс должен восстановить новую привязку с диска без повтора запросов.
func testRestoredModel(t *testing.T, binary, providerID string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	location := t.TempDir()
	if err := os.Chmod(location, 0o700); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		var message struct {
			Model string `json:"model"`
		}
		sequence := requests.Add(1)
		if err != nil || json.Unmarshal(raw, &message) != nil || sequence > 2 ||
			!strings.Contains(string(raw), "remember-first") || !strings.Contains(string(raw), "immutable-file") ||
			sequence == 1 && message.Model != "synthetic" ||
			sequence == 2 && (message.Model != "replacement" || !strings.Contains(string(raw), "now-continue") || !strings.Contains(string(raw), "first-ack")) {
			t.Errorf("wrong model or conversation at request %d", sequence)
			http.Error(w, "invalid fixture", http.StatusBadRequest)
			return
		}
		writeV2FixtureText(w, []string{"first-ack", "second-ack"}[sequence-1])
	}))
	defer api.Close()
	first := startV2Fixture(t, binary, t.TempDir(), location, api.URL+"/v1")
	id := newV2FixtureSession(t, ctx, first.Client)
	file, err := NewAttachment("fixture.txt", "text/plain", []byte("immutable-file"))
	if err != nil {
		t.Fatal(err)
	}
	input := Input{ID: "msg_beforechange", Text: "remember-first", Delivery: DeliverySteer, Files: []Attachment{file}}
	if _, err := first.Client.ExecuteV2Turn(ctx, id, location, input, nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "state.json")
	checkpoint, err := first.WriteV2StateCheckpoint(ctx, id, path)
	if err != nil {
		t.Fatal(err)
	}
	configure := func(config map[string]any) {
		config["model"] = providerID + "/replacement"
		provider := config["providers"].(map[string]any)["fixture"].(map[string]any)
		provider["models"] = map[string]any{"replacement": provider["models"].(map[string]any)["synthetic"]}
		config["providers"] = map[string]any{providerID: provider}
		config["policies"].([]map[string]string)[1]["resource"] = providerID
	}
	transport, err := json.Marshal(map[string]any{
		"provider_id": providerID, "base_url": api.URL + "/v1", "api": "CHAT_COMPLETIONS",
		"route_kind": "DIRECT", "model_id": "replacement",
		"inference_cache": map[string]any{"mechanism": "NONE", "namespace": "", "no_reuse": false},
	})
	if err != nil {
		t.Fatal(err)
	}
	restore := func(path string, checkpoint Checkpoint) *Server {
		t.Helper()
		home := t.TempDir()
		data := filepath.Join(home, "data")
		if err := os.Mkdir(data, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := RestoreV2StateCheckpoint(data, path, id, checkpoint.SHA256); err != nil {
			t.Fatal(err)
		}
		return startV2FixtureWithEnvironment(t, binary, home, location, data, api.URL+"/v1",
			[]string{"KODEX_MODEL_TRANSPORT=" + string(transport)}, configure)
	}
	second := restore(path, checkpoint)
	expected := V2Session{ID: id}
	expected.Model.ProviderID, expected.Model.ID = providerID, "replacement"
	if err := second.Client.ReadV2Session(ctx, expected, location); !errors.Is(err, ErrCheckpoint) {
		t.Fatalf("restored session unexpectedly changed its model: %v", err)
	}
	if err := second.Client.BindV2TurnModel(ctx, expected, location); err != nil {
		t.Fatalf("restored model: %v", err)
	}
	input = Input{ID: "msg_afterchange", Text: "now-continue", Delivery: DeliverySteer}
	if result, err := second.Client.ExecuteV2Turn(ctx, id, location, input, nil); err != nil || result.FinalText != "second-ack" || requests.Load() != 2 {
		t.Fatalf("new route failed (%v), calls %d", err, requests.Load())
	}

	nextPath := filepath.Join(t.TempDir(), "next.json")
	next, err := second.WriteV2StateCheckpoint(ctx, id, nextPath)
	if err != nil {
		t.Fatal(err)
	}
	third := restore(nextPath, next)
	if err := third.Client.ReadV2Session(ctx, expected, location); err != nil || requests.Load() != 2 {
		t.Fatalf("updated checkpoint mismatch (%v), calls %d", err, requests.Load())
	}

	queued := Input{ID: "msg_" + strings.Repeat("a", 64), Text: "do not move", Delivery: DeliveryQueue}
	if err := third.Client.Admit(ctx, id, queued); err != nil {
		t.Fatal(err)
	}
	different := expected
	different.Model.ID = "another"
	if err := third.Client.BindV2TurnModel(ctx, different, location); !errors.Is(err, ErrCheckpoint) {
		t.Fatalf("queued message did not block the switch: %v", err)
	}
	assertV2Delivery(t, ctx, third.Client, id, queued, DeliveryPending)
	if err := third.Client.ReadV2Session(ctx, expected, location); err != nil || requests.Load() != 2 {
		t.Fatalf("queued message moved or ran (%v), calls %d", err, requests.Load())
	}
}
