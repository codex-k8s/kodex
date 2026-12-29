package opencode

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// v2BinarySHA256 is the executable extracted from the official v2.4.6 Linux x64 baseline archive.
// v2BinarySHA256 — executable из официального Linux x64 baseline архива v2.4.6.
const v2BinarySHA256 = "0ca5e1a52f4854d8c75b60bd10de1bcde087defbde90f1344e6d65dd0c242971"

// qualifiedV2Binary uses only the known exact upstream bytes; no PATH lookup or unverified fallback.
// qualifiedV2Binary выбирает точные проверенные bytes upstream без PATH и запасного бинарника.
func qualifiedV2Binary(t *testing.T) string {
	t.Helper()
	path := os.Getenv("KODEX_TEST_OPENCODE_BINARY")
	if path == "" {
		t.Skip("set KODEX_TEST_OPENCODE_BINARY to the pinned v2.4.6 Linux x64 baseline executable")
	}
	source, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, source); err != nil || hex.EncodeToString(hash.Sum(nil)) != v2BinarySHA256 {
		t.Fatal("OpenCode executable does not match the v2.4.6 release")
	}
	return path
}

// startV2Fixture starts the exact local API without inherited credentials or model provider.
// startV2Fixture запускает точный локальный API без унаследованных credentials или настроек модели.
func startV2Fixture(t *testing.T, binary, home, location, modelURL string, configure ...func(map[string]any)) *Server {
	t.Helper()
	return startV2FixtureWithData(t, binary, home, location, filepath.Join(home, "data"), modelURL, configure...)
}

// startV2FixtureWithData leaves SQLite alive independently from the credentials and temporary HOME.
// startV2FixtureWithData оставляет SQLite независимой от credentials и временного HOME.
func startV2FixtureWithData(t *testing.T, binary, home, location, dataRoot, modelURL string, configure ...func(map[string]any)) *Server {
	t.Helper()
	return startV2FixtureWithEnvironment(t, binary, home, location, dataRoot, modelURL, nil, configure...)
}

// startV2FixtureWithEnvironment adds explicit synthetic callback hooks without inheriting ambient credentials.
// startV2FixtureWithEnvironment добавляет явные синтетические callback-маршруты без унаследованных реквизитов.
func startV2FixtureWithEnvironment(t *testing.T, binary, home, location, dataRoot, modelURL string, extraEnvironment []string, configure ...func(map[string]any)) *Server {
	t.Helper()
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, directory := range []string{"config", "cache", "data", "state"} {
		if err := os.MkdirAll(filepath.Join(home, directory), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	instructions := filepath.Join(home, "current-instructions.md")
	if _, err := os.Lstat(instructions); os.IsNotExist(err) {
		if _, err := InstallCurrentInstructions(home, ""); err != nil {
			t.Fatal(err)
		}
	}
	memory := filepath.Join(home, "current-memory.txt")
	if _, err := os.Lstat(memory); os.IsNotExist(err) {
		if _, err := InstallCurrentMemory(home, ""); err != nil {
			t.Fatal(err)
		}
	}
	skills := filepath.Join(home, "current-skills.json")
	if _, err := os.Lstat(skills); os.IsNotExist(err) {
		if _, err := InstallCurrentSkills(home, "[]"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(filepath.Join(home, "current-runtime.json")); os.IsNotExist(err) {
		if _, err := InstallCurrentRuntime(home, "{}"); err != nil {
			t.Fatal(err)
		}
	}
	pluginHome := t.TempDir()
	if err := os.Chmod(pluginHome, 0o700); err != nil {
		t.Fatal(err)
	}
	plugin, err := InstallV2Plugin(pluginHome)
	if err != nil {
		t.Fatal(err)
	}
	transport, err := json.Marshal(map[string]any{
		"provider_id": "fixture", "base_url": modelURL, "api": "CHAT_COMPLETIONS",
		"route_kind": "DIRECT", "model_id": "synthetic",
		"inference_cache": map[string]any{"mechanism": "NONE", "namespace": "", "no_reuse": false},
	})
	if err != nil {
		t.Fatal(err)
	}
	configuration := map[string]any{
		"plugins": []string{plugin},
		"model":   "fixture/synthetic", "update": "disable", "share": "disabled", "snapshots": false, "automations": false,
		"compaction": map[string]bool{"auto": false},
		"providers": map[string]any{
			"fixture": map[string]any{
				"package":  "@opencode/ai/providers/openai-compatible",
				"settings": map[string]string{"baseURL": modelURL, "apiKey": "synthetic-placeholder"},
				"models": map[string]any{
					"synthetic": map[string]any{"limit": map[string]int{"context": 32768, "output": 1024}},
				},
			},
		},
		"policies": []map[string]string{
			{"action": "provider.use", "resource": "*", "effect": "deny"},
			{"action": "provider.use", "resource": "fixture", "effect": "allow"},
			{"action": "tool.use", "resource": "*", "effect": "deny"},
			{"action": "experimental.server.pair", "resource": "*", "effect": "deny"},
		},
	}
	for _, override := range configure {
		override(configuration)
	}
	config, err := json.Marshal(configuration)
	if err != nil {
		t.Fatal(err)
	}
	environment := []string{
		"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + home, "XDG_DATA_HOME=" + filepath.Join(home, "data"),
		"XDG_STATE_HOME=" + filepath.Join(home, "state"), "XDG_CONFIG_HOME=" + filepath.Join(home, "config"),
		"XDG_CACHE_HOME=" + filepath.Join(home, "cache"), "OPENCODE_CONFIG_CONTENT=" + string(config),
		"OPENCODE_DISABLE_MODELS_FETCH=true", "KODEX_MODEL_TRANSPORT=" + string(transport),
		"KODEX_MCP_PROXY_TOKEN=" + strings.Repeat("a", 64), "KODEX_NATIVE_REVISION=" + strings.Repeat("b", 64),
		"KODEX_NATIVE_CURRENT_INSTRUCTIONS=" + instructions,
		"KODEX_NATIVE_CURRENT_MEMORY=" + memory,
		"KODEX_NATIVE_CURRENT_SKILLS=" + skills,
		"KODEX_MODEL_FILE_ACCESS_URL=" + modelURL + "/executions/lease_fixture/delivery-access",
	}
	server, err := startV2WithData(t.Context(), binary, home, location, dataRoot, append(environment, extraEnvironment...))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := server.Stop(); err != nil {
			t.Error(err)
		}
	})
	return server
}

// newV2FixtureSession creates an explicit native session ID under the synthetic route.
// newV2FixtureSession создаёт точный native ID под синтетическим маршрутом.
func newV2FixtureSession(t *testing.T, ctx context.Context, client *Client) string {
	t.Helper()
	const sessionID = "ses_kodexv2qual"
	input := V2Session{ID: sessionID, Title: "Synthetic delivery test"}
	input.Model.ProviderID, input.Model.ID = "fixture", "synthetic"
	if err := client.OpenV2Session(ctx, input); err != nil {
		t.Fatalf("native session creation failed: %v", err)
	}

	return sessionID
}

// writeV2FixtureReply emits one valid synthetic model stop response without calling an external provider.
// writeV2FixtureReply возвращает корректный синтетический stop без вызова внешнего провайдера.
func writeV2FixtureReply(response http.ResponseWriter) {
	writeV2FixtureText(response, "fixture response")
}

// writeV2FixtureText emits one text delta and one syntactically valid synthetic stop.
// writeV2FixtureText передаёт один текстовый фрагмент и корректный синтетический stop.
func writeV2FixtureText(response http.ResponseWriter, text string) {
	response.Header().Set("Content-Type", "text/event-stream")
	_, _ = fmt.Fprintf(response, "data: {\"id\":\"chatcmpl-fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"synthetic\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":%q},\"finish_reason\":null}]}\n\n", text)
	_, _ = io.WriteString(response, "data: {\"id\":\"chatcmpl-fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"synthetic\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
}

// TestNativeV2DeliveryPersistsAndPreservesImmutableAttachment checks pending durability, immutable
// native IDs, real attachment bytes at the model boundary and exact cancellation readback.
// TestNativeV2DeliveryPersistsAndPreservesImmutableAttachment проверяет inbox после рестарта,
// неизменяемые native ID, байты вложения на границе модели и подтверждённую отмену.
func TestNativeV2DeliveryPersistsAndPreservesImmutableAttachment(t *testing.T) {
	binary := qualifiedV2Binary(t)
	requests := make(chan string, 8)
	ownedID := "msg_" + strings.Repeat("a", 64)
	model := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/v1/executions/lease_fixture/delivery-access" {
			var check struct {
				Purpose   string   `json:"purpose"`
				NativeIDs []string `json:"native_ids"`
			}
			if json.NewDecoder(request.Body).Decode(&check) != nil || check.Purpose != "MODEL" ||
				len(check.NativeIDs) != 1 || check.NativeIDs[0] != ownedID {
				response.WriteHeader(http.StatusBadRequest)
				return
			}
			response.WriteHeader(http.StatusNoContent)
			return
		}
		raw, err := io.ReadAll(io.LimitReader(request.Body, 4<<20))
		if err != nil {
			response.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case requests <- string(raw):
		default:
			response.WriteHeader(http.StatusTooManyRequests)
			return
		}
		writeV2FixtureReply(response)
	}))
	defer model.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	home, location := t.TempDir(), t.TempDir()
	if err := os.Chmod(location, 0o700); err != nil {
		t.Fatal(err)
	}
	first := startV2Fixture(t, binary, home, location, model.URL+"/v1")
	sessionID := newV2FixtureSession(t, ctx, first.Client)
	attachment, err := NewAttachment("fixture.txt", "text/plain", []byte("qual-file-marker"))
	if err != nil {
		t.Fatal(err)
	}
	input := Input{ID: ownedID, Text: "read fixture", Files: []Attachment{attachment}, Delivery: DeliveryQueue}
	if err := first.Client.Admit(ctx, sessionID, input); err != nil {
		t.Fatal(err)
	}
	if err := first.Client.CheckV2Plugin(ctx, location); err != nil {
		t.Fatalf("managed V2 plugin is inactive: %v", err)
	}
	if err := first.Client.Admit(ctx, sessionID, input); err != nil {
		t.Fatal(err)
	}
	different := input
	different.Text = "replacement is a different revision"
	if err := first.Client.Admit(ctx, sessionID, different); !errors.Is(err, ErrRetriedPayload) {
		t.Fatalf("changed duplicate was accepted: %v", err)
	}
	transcript, err := first.Client.ExportV2Transcript(ctx, sessionID)
	if err != nil || strings.Contains(string(transcript), input.ID) {
		t.Fatalf("pending input was included in settled transcript export: %v", err)
	}
	checkpointPath := filepath.Join(t.TempDir(), "native-state.json")
	checkpoint, err := first.WriteV2StateCheckpoint(ctx, sessionID, checkpointPath)
	if err != nil {
		t.Fatalf("native state checkpoint failed: %v", err)
	}
	assertV2CheckpointRejections(t, checkpointPath, checkpoint)
	select {
	case <-requests:
		t.Fatal("an invalid checkpoint caused a model request")
	default:
	}
	replacement := t.TempDir()
	if err := os.Chmod(replacement, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, directory := range []string{"config", "cache", "data", "state"} {
		if err := os.Mkdir(filepath.Join(replacement, directory), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := RestoreV2StateCheckpoint(filepath.Join(replacement, "data"), checkpointPath, sessionID, checkpoint.SHA256); err != nil {
		t.Fatalf("native state checkpoint restore failed: %v", err)
	}
	if err := os.RemoveAll(home); err != nil {
		t.Fatal(err)
	}
	second := startV2Fixture(t, binary, replacement, location, model.URL+"/v1")
	assertV2Delivery(t, ctx, second.Client, sessionID, input, DeliveryPending)
	if final, err := second.Client.ExecuteV2Turn(ctx, sessionID, location, input, nil); err != nil || final.FinalText != "fixture response" {
		t.Fatalf("native terminal result failed: %v", err)
	}
	assertV2Delivery(t, ctx, second.Client, sessionID, input, DeliveryDelivered)
	select {
	case request := <-requests:
		if !strings.Contains(request, "qual-file-marker") || !strings.Contains(request, "fixture.txt") ||
			strings.Contains(request, "replacement is a different revision") || strings.Contains(request, `"tools":[{`) {
			t.Fatal("model request did not contain the exact text attachment")
		}
	case <-ctx.Done():
		t.Fatal("model request was not observed")
	}
	if state, err := second.Client.CancelOwnedPending(ctx, sessionID, input.ID, false); err != nil || state != DeliveryDelivered {
		t.Fatalf("delivered input was reported cancelled: state=%s, err=%v", state, err)
	}
	cancelled := Input{ID: "msg_" + strings.Repeat("c", 64), Text: "cancel this input", Delivery: DeliveryQueue}
	if err := second.Client.Admit(ctx, sessionID, cancelled); err != nil {
		t.Fatal(err)
	}
	if state, err := second.Client.CancelOwnedPending(ctx, sessionID, cancelled.ID, true); err != nil || state != DeliveryCancelled {
		t.Fatalf("pending input was not cancelled: state=%s, err=%v", state, err)
	}
	assertV2Delivery(t, ctx, second.Client, sessionID, cancelled, DeliveryAbsent)
	if state, err := second.Client.CancelOwnedPending(ctx, sessionID, cancelled.ID, true); err != nil || state != DeliveryCancelled {
		t.Fatalf("replayed cancellation did not confirm the same outcome: state=%s, err=%v", state, err)
	}
	if state, err := second.Client.CancelOwnedPending(ctx, sessionID, cancelled.ID, false); err != nil || state != DeliveryAbsent {
		t.Fatalf("absence after ambiguous custody invented an outcome: state=%s, err=%v", state, err)
	}
}

// assertV2CheckpointRejections exercises the runner's SQLite restore using a real, stopped
// OpenCode checkpoint. Independent faults must leave the destination empty and the source intact.
// assertV2CheckpointRejections проверяет восстановление SQLite на настоящем снимке остановленного
// OpenCode. Каждый отказ сохраняет пустую папку назначения и исходные байты.
func assertV2CheckpointRejections(t *testing.T, source string, checkpoint Checkpoint) {
	t.Helper()
	good, err := os.ReadFile(source)
	if err != nil || len(good) < 2 || good[len(good)-1] != '}' {
		t.Fatal("fixture did not produce a complete checkpoint")
	}
	var state v2State
	if err := json.Unmarshal(good, &state); err != nil {
		t.Fatal("fixture checkpoint envelope is invalid")
	}
	foreign := state
	foreign.SessionID = "ses_foreign_fixture"
	retired := state
	retired.Version = "1.19.5"
	damaged := state
	if len(state.Database) < 100 {
		t.Fatal("fixture did not produce a SQLite database")
	}
	damaged.Database = bytes.Clone(state.Database)
	damaged.Database[0] ^= 0xff
	for _, variant := range []struct {
		name  string
		body  []byte
		state *v2State
		sha   string
	}{
		{name: "missing-file", sha: checkpoint.SHA256},
		{name: "digest-mismatch", body: good, sha: strings.Repeat("0", 64)},
		{name: "truncated-json-with-matching-digest", body: good[:len(good)-1]},
		{name: "foreign-session", state: &foreign},
		{name: "retired-version", state: &retired},
		{name: "damaged-sqlite", state: &damaged},
	} {
		t.Run(variant.name, func(t *testing.T) {
			caseRoot := t.TempDir()
			if err := os.Chmod(caseRoot, 0o700); err != nil {
				t.Fatal(err)
			}
			input := filepath.Join(caseRoot, "source.json")
			destination := filepath.Join(caseRoot, "data")
			if err := os.Mkdir(destination, 0o700); err != nil {
				t.Fatal(err)
			}
			body, digest := variant.body, variant.sha
			if variant.state != nil {
				encoded, err := json.Marshal(variant.state)
				if err != nil {
					t.Fatal(err)
				}
				body = encoded
			}
			if body != nil {
				if err := os.WriteFile(input, body, 0o600); err != nil {
					t.Fatal(err)
				}
				if digest == "" {
					sha := sha256.Sum256(body)
					digest = hex.EncodeToString(sha[:])
				}
			}
			if err := RestoreV2StateCheckpoint(destination, input, checkpoint.SessionID, digest); !errors.Is(err, ErrCheckpoint) {
				t.Fatalf("invalid checkpoint did not fail closed: %v", err)
			}
			if contents, err := os.ReadDir(destination); err != nil || len(contents) != 0 {
				t.Fatal("failed restore left files in the destination")
			}
		})
	}
	for _, suffix := range []string{"-journal", "-wal", "-shm", ".unrelated"} {
		t.Run("stale"+suffix, func(t *testing.T) {
			destination := t.TempDir()
			if err := os.Chmod(destination, 0o700); err != nil {
				t.Fatal(err)
			}
			database := filepath.Join(destination, v2DatabasePath)
			if err := os.WriteFile(database+suffix, []byte("unrelated"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := RestoreV2StateCheckpoint(destination, source, checkpoint.SessionID, checkpoint.SHA256); !errors.Is(err, ErrCheckpoint) {
				t.Fatalf("restore accepted unrelated SQLite state: %v", err)
			}
			if _, err := os.Lstat(database); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("restore published a database beside unrelated state")
			}
			if previous, err := os.ReadFile(database + suffix); err != nil || string(previous) != "unrelated" {
				t.Fatal("restore replaced unrelated SQLite state")
			}
		})
	}
	verified, err := os.ReadFile(source)
	if err != nil || !bytes.Equal(verified, good) {
		t.Fatal("original checkpoint changed while testing isolated copies")
	}
}

// assertV2Delivery reads the real native projection and compares its exact state.
// assertV2Delivery сверяет точное состояние авторитетной native-проекции.
func assertV2Delivery(t *testing.T, ctx context.Context, client *Client, sessionID string, input Input, want DeliveryState) {
	t.Helper()
	if got, err := client.ReadDelivery(ctx, sessionID, input); err != nil || got != want {
		t.Fatalf("native delivery: got %s, want %s, error %v", got, want, err)
	}
}

// TestNativeV2InterruptSettlesWithoutConsumingQueuedInput checks a real running model request, an
// independently pending input, endpoint acknowledgement, cleanup, and an explicit later resume.
// TestNativeV2InterruptSettlesWithoutConsumingQueuedInput проверяет остановку активного запроса,
// сохранение очереди, завершение очистки и отдельное возобновление.
func TestNativeV2InterruptSettlesWithoutConsumingQueuedInput(t *testing.T) {
	binary := qualifiedV2Binary(t)
	started := make(chan struct{})
	ending := make(chan struct{})
	release := make(chan struct{})
	model := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(request.Body, 4<<20))
		if err != nil {
			response.WriteHeader(http.StatusBadRequest)
			return
		}
		if !strings.Contains(string(raw), "held-model-request") ||
			strings.Contains(string(raw), "after-interrupt-marker") {
			writeV2FixtureReply(response)
			return
		}
		select {
		case <-started:
		default:
			close(started)
		}
		select {
		case <-request.Context().Done():
			close(ending)
		case <-release:
		}
	}))
	defer model.Close()
	defer close(release)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	home := t.TempDir()
	server := startV2Fixture(t, binary, home, home, model.URL+"/v1")
	sessionID := newV2FixtureSession(t, ctx, server.Client)
	active := Input{ID: "msg_kodexactive", Text: "held-model-request", Delivery: DeliverySteer}
	if err := server.Client.Admit(ctx, sessionID, active); err != nil {
		t.Fatal(err)
	}
	if err := server.Client.CheckV2Plugin(ctx, home); err != nil {
		t.Fatalf("managed V2 plugin is inactive: %v", err)
	}
	if _, err := server.Client.ResumePending(ctx, sessionID, active); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("fixture model request did not start")
	}
	assertV2Delivery(t, ctx, server.Client, sessionID, active, DeliveryDelivered)
	queued := Input{ID: "msg_kodexpending", Text: "after-interrupt-marker", Delivery: DeliveryQueue}
	if err := server.Client.Admit(ctx, sessionID, queued); err != nil {
		t.Fatal(err)
	}
	assertV2Delivery(t, ctx, server.Client, sessionID, queued, DeliveryPending)
	if err := server.Client.InterruptAndWait(ctx, sessionID); err != nil {
		t.Fatal(err)
	}
	assertV2Delivery(t, ctx, server.Client, sessionID, queued, DeliveryPending)
	select {
	case <-ending:
	case <-ctx.Done():
		t.Fatal("interrupted model request did not stop")
	}
	if state, err := server.Client.ResumePending(ctx, sessionID, queued); err != nil || state != DeliveryPending {
		t.Fatalf("resume got state=%s, err=%v", state, err)
	}
	if err := server.Client.WaitIdle(ctx, sessionID); err != nil {
		t.Fatal(err)
	}
	assertV2Delivery(t, ctx, server.Client, sessionID, queued, DeliveryDelivered)
}

// TestNativeV2ManagedToolCarriesVerifiedIdentity isolates the active advertised tool, captures
// the real MCP call and checks that steering and queue preserve their distinct model boundaries.
// TestNativeV2ManagedToolCarriesVerifiedIdentity проверяет единственный доступный инструмент,
// подпись MCP и разные границы модели для steer и queue.
func TestNativeV2ManagedToolCarriesVerifiedIdentity(t *testing.T) {
	binary := qualifiedV2Binary(t)
	var calls atomic.Int32
	toolStarted, releaseTool := make(chan struct{}), make(chan struct{})
	var release sync.Once
	mcp := managedToolFixture(t, func(request *http.Request) json.RawMessage {
		if calls.Add(1) == 1 {
			close(toolStarted)
		}
		select {
		case <-request.Context().Done():
			return nil
		case <-releaseTool:
		}
		return json.RawMessage(`{"content":[{"type":"text","text":"fixture MCP result"}]}`)
	})
	defer mcp.Close()
	defer release.Do(func() { close(releaseTool) })
	var modelCalls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(request.Body, 4<<20))
		if err != nil {
			response.WriteHeader(http.StatusBadRequest)
			return
		}
		var modelRequest struct {
			Tools []struct {
				Function struct{ Name string }
			}
		}
		if json.Unmarshal(raw, &modelRequest) != nil || len(modelRequest.Tools) != 1 || modelRequest.Tools[0].Function.Name != "kodex_fixture" ||
			strings.Contains(string(raw), "__kodex_native") {
			t.Error("model saw a foreign tool or private signing envelope")
			response.WriteHeader(http.StatusBadRequest)
			return
		}
		sequence := modelCalls.Add(1)
		if sequence > 1 {
			steered := strings.Contains(string(raw), "synthetic-steer-during-tool")
			queued := strings.Contains(string(raw), "synthetic-queue-after-tool")
			attached := strings.Contains(string(raw), "protected-active-attachment-fixture")
			if !steered || !attached || queued != (sequence >= 3) {
				t.Errorf("delivery mode crossed the wrong model boundary: request=%d steer=%t queue=%t bytes=%t", sequence, steered, queued, attached)
			}
			writeV2FixtureText(response, fmt.Sprintf("settled reply %d", sequence))
			return
		}
		response.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(response, "data: {\"id\":\"chatcmpl-fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"synthetic\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"tool_calls\":[{\"index\":0,\"id\":\"call_fixture\",\"type\":\"function\",\"function\":{\"name\":\"kodex_fixture\",\"arguments\":\"{\\\"value\\\":1}\"}}]},\"finish_reason\":null}]}\n\n")
		_, _ = fmt.Fprint(response, "data: {\"id\":\"chatcmpl-fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"synthetic\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer model.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	home := t.TempDir()
	server := startV2Fixture(t, binary, home, home, model.URL+"/v1", fixtureMCPConfig(mcp.URL))
	sessionID := newV2FixtureSession(t, ctx, server.Client)
	input := Input{ID: "msg_kodextool", Text: "Read synthetic data", Delivery: DeliverySteer}
	finished := make(chan error, 1)
	go func() {
		_, err := server.Client.ExecuteV2Turn(ctx, sessionID, home, input, nil)
		finished <- err
	}()
	select {
	case <-toolStarted:
	case <-ctx.Done():
		t.Fatal("managed synthetic tool did not start")
	}
	queued := Input{ID: "msg_toolqueuefixture", Text: "synthetic-queue-after-tool", Delivery: DeliveryQueue}
	attachment, err := NewAttachment("active-note.txt", "text/plain", []byte("protected-active-attachment-fixture"))
	if err != nil {
		t.Fatal(err)
	}
	steered := Input{ID: "msg_toolsteerfixture", Text: "synthetic-steer-during-tool", Files: []Attachment{attachment}, Delivery: DeliverySteer}
	for _, message := range []Input{queued, steered} {
		if err := server.Client.Admit(ctx, sessionID, message); err != nil {
			t.Fatal(err)
		}
		if _, err := server.Client.ResumePending(ctx, sessionID, message); err != nil {
			t.Fatal(err)
		}
		assertV2Delivery(t, ctx, server.Client, sessionID, message, DeliveryPending)
	}
	release.Do(func() { close(releaseTool) })
	select {
	case err := <-finished:
		if err != nil {
			t.Fatalf("managed V2 tool turn failed: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("model did not settle with both inputs")
	}
	assertV2Delivery(t, ctx, server.Client, sessionID, steered, DeliveryDelivered)
	assertV2Delivery(t, ctx, server.Client, sessionID, queued, DeliveryDelivered)
	replies := server.Client.EarlierReplies(ctx, sessionID, input.ID, "settled reply 3", map[string]bool{queued.ID: true, steered.ID: true})
	if len(replies) != 1 || replies[0].Text != "settled reply 2" {
		t.Fatalf("missing settled reply before queued delivery, got %d", len(replies))
	}
	if calls.Load() != 1 || modelCalls.Load() != 3 {
		t.Fatalf("MCP calls=%d, model calls=%d", calls.Load(), modelCalls.Load())
	}
}

// TestNativeV2HardKillPreservesPendingSQLite recreates the process and HOME after SIGKILL and
// verifies documented inbox readback and resumption from the exact isolated SQLite/WAL store.
// TestNativeV2HardKillPreservesPendingSQLite проверяет inbox и продолжение из изолированной SQLite/WAL после SIGKILL.
func TestNativeV2HardKillPreservesPendingSQLite(t *testing.T) {
	binary := qualifiedV2Binary(t)
	model := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		writeV2FixtureReply(response)
	}))
	defer model.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	location, durableData, firstHome := t.TempDir(), t.TempDir(), t.TempDir()
	for _, directory := range []string{location, durableData} {
		if err := os.Chmod(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	first := startV2FixtureWithData(t, binary, firstHome, location, durableData, model.URL+"/v1")
	sessionID := newV2FixtureSession(t, ctx, first.Client)
	queued := Input{ID: "msg_" + strings.Repeat("b", 64), Text: "read from sqlite after process death", Delivery: DeliveryQueue}
	if err := first.Client.Admit(ctx, sessionID, queued); err != nil {
		t.Fatal(err)
	}
	assertV2Delivery(t, ctx, first.Client, sessionID, queued, DeliveryPending)
	wal, err := os.Stat(filepath.Join(durableData, v2DatabasePath+"-wal"))
	if err != nil || wal.Size() == 0 {
		t.Fatal("live SQLite did not keep an independent WAL")
	}
	if err := first.command.Process.Signal(syscall.SIGKILL); err != nil || first.Stop() != nil {
		t.Fatal("killed native process could not be joined")
	}
	replacement := startV2FixtureWithData(t, binary, t.TempDir(), location, durableData, model.URL+"/v1")
	assertV2Delivery(t, ctx, replacement.Client, sessionID, queued, DeliveryPending)
	pending, err := replacement.Client.ReadV2PendingWorkIDs(ctx, sessionID)
	if err != nil || len(pending) != 1 || pending[0] != queued.ID {
		t.Fatal("restored inbox does not match the retained immutable ID", err)
	}
	if result, err := replacement.Client.ResumeV2Turn(ctx, sessionID, location, queued, nil); err != nil || result.FinalText != "fixture response" {
		t.Fatal("observed pending message could not resume", err)
	}
	assertV2Delivery(t, ctx, replacement.Client, sessionID, queued, DeliveryDelivered)
}

// TestNativeV2CompactionKeepsHistory verifies that the native transfer preserves full
// history while the next model call uses only the imported summary and current permissions.
// TestNativeV2CompactionKeepsHistory проверяет сохранность полной истории при переносе
// и передачу модели резюме с действующими полномочиями после замены процесса.
func TestNativeV2CompactionKeepsHistory(t *testing.T) {
	binary := qualifiedV2Binary(t)
	const originalText = "original retained fixture"
	const summaryText = "fixture persisted compaction summary"
	const continuationText = "continue after compaction and import"
	const oldPolicy = "SYNTHETIC_OLD_POLICY_ALLOW_FILES"
	const newPolicy = "SYNTHETIC_CURRENT_POLICY_DENY_FILES"
	revokedID := "msg_" + strings.Repeat("c", 64)
	var summaryCalls, continuationCalls, originalCalls, deniedChecks, providerCalls atomic.Int32
	snapshots := make(chan runtimecontract.ModelInputChunk, 6)
	model := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/v1/executions/lease_fixture/delivery-access":
			var check struct {
				Purpose   string   `json:"purpose"`
				NativeIDs []string `json:"native_ids"`
			}
			if json.NewDecoder(request.Body).Decode(&check) == nil && check.Purpose == "MODEL" && slices.Equal(check.NativeIDs, []string{revokedID}) {
				deniedChecks.Add(1)
			}
			response.WriteHeader(http.StatusForbidden)
			return
		case "/model-inputs":
			var snapshot runtimecontract.ModelInputChunk
			if json.NewDecoder(io.LimitReader(request.Body, 64<<10)).Decode(&snapshot) != nil || snapshot.Validate() != nil {
				response.WriteHeader(http.StatusBadRequest)
				return
			}
			select {
			case snapshots <- snapshot:
				response.WriteHeader(http.StatusNoContent)
			default:
				response.WriteHeader(http.StatusTooManyRequests)
			}
			return
		case "/model-measurements":
			response.WriteHeader(http.StatusNoContent)
			return
		case "/v1/chat/completions":
		default:
			response.WriteHeader(http.StatusNotFound)
			return
		}
		body, err := io.ReadAll(io.LimitReader(request.Body, 4<<20))
		if err != nil {
			response.WriteHeader(http.StatusBadRequest)
			return
		}
		providerCalls.Add(1)
		wire := string(body)
		if strings.Contains(wire, continuationText) {
			continuationCalls.Add(1)
			if !strings.Contains(wire, summaryText) || strings.Contains(wire, originalText) ||
				strings.Contains(wire, oldPolicy) || strings.Count(wire, newPolicy) != 1 || strings.Count(wire, continuationText) != 1 {
				t.Error("continuation did not use only the imported compacted context")
				response.WriteHeader(http.StatusBadRequest)
				return
			}
		} else if strings.Contains(wire, "## Objective") {
			summaryCalls.Add(1)
			writeV2FixtureText(response, "## Objective\n"+summaryText)
			return
		} else {
			originalCalls.Add(1)
			if strings.Count(wire, oldPolicy) != 1 || strings.Count(wire, originalText) != 1 || strings.Contains(wire, newPolicy) {
				t.Error("initial model request did not use only the original instructions and task")
			}
		}
		writeV2FixtureReply(response)
	}))
	defer model.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	prepareHome := func(policy string) string {
		t.Helper()
		root := t.TempDir()
		if err := os.Chmod(root, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := InstallCurrentInstructions(root, policy); err != nil {
			t.Fatal(err)
		}
		return root
	}
	home := prepareHome(oldPolicy)
	configure := func(config map[string]any) {
		config["compaction"] = map[string]any{"auto": false, "background": false, "keep": map[string]int{"tokens": 0}}
	}
	measurementEnv := []string{"KODEX_MODEL_MEASUREMENT_URL=" + model.URL + "/model-measurements"}
	server := startV2FixtureWithEnvironment(t, binary, home, home, filepath.Join(home, "data"), model.URL+"/v1", measurementEnv, configure)
	sessionID := newV2FixtureSession(t, ctx, server.Client)
	original := Input{ID: "msg_compactioninitial", Text: originalText, Delivery: DeliverySteer}
	if _, err := server.Client.ExecuteV2Turn(ctx, sessionID, home, original, nil); err != nil {
		t.Fatal(err)
	}
	var queued struct {
		Data struct {
			ID, Type, SessionID string
		}
	}
	const compact = "msg_compactionmarker"
	sessionPath := "/api/session/" + sessionID
	if err := server.Client.call(ctx, http.MethodPost, sessionPath+"/compact", map[string]string{"id": compact, "delivery": "steer"}, &queued); err != nil ||
		queued.Data.ID != compact || queued.Data.SessionID != sessionID || queued.Data.Type != "compaction" {
		t.Fatal("native compaction was not accepted", err)
	}
	if err := server.Client.WaitIdle(ctx, sessionID); err != nil {
		t.Fatal(err)
	}
	var active struct {
		Data []struct{ ID, Type, Status string }
	}
	if err := server.Client.call(ctx, http.MethodGet, sessionPath+"/context", nil, &active); err != nil {
		t.Fatal(err)
	}
	var states []string
	for _, message := range active.Data {
		states = append(states, message.Type+"/"+message.Status)
	}
	if len(active.Data) < 1 || active.Data[0].Type != "compaction" || active.Data[0].Status != "completed" {
		t.Fatal("compaction did not start active context", states)
	}
	transcript, err := server.Client.ExportV2Transcript(ctx, sessionID)
	if err != nil || !strings.Contains(string(transcript), originalText) || !strings.Contains(string(transcript), summaryText) {
		t.Fatal("native compaction export did not include both full history and the summary", err)
	}
	if err := server.Stop(); err != nil {
		t.Fatal(err)
	}
	location := t.TempDir()
	if err := os.Chmod(location, 0o700); err != nil {
		t.Fatal(err)
	}
	replacementHome := prepareHome(newPolicy)
	replacement := startV2FixtureWithEnvironment(t, binary, replacementHome, location, filepath.Join(replacementHome, "data"), model.URL+"/v1", measurementEnv, configure)
	if err := importFixtureTranscript(ctx, replacement.Client, transcript, sessionID, location); err != nil {
		t.Fatal("native compaction history could not be imported", err)
	}
	assertV2Delivery(t, ctx, replacement.Client, sessionID, original, DeliveryDelivered)
	next := Input{ID: "msg_compactioncontinued", Text: continuationText, Delivery: DeliverySteer}
	if result, err := replacement.Client.ExecuteV2Turn(ctx, sessionID, location, next, nil); err != nil || result.FinalText != "fixture response" {
		t.Fatal("native continuation after importing compacted context failed", err)
	}
	if originalCalls.Load() != 1 || summaryCalls.Load() != 1 || continuationCalls.Load() != 1 {
		t.Fatalf("unexpected model calls after transfer: summary=%d continuation=%d", summaryCalls.Load(), continuationCalls.Load())
	}
	revoked := Input{ID: revokedID, Text: "revoked after import", Delivery: DeliveryQueue, WorkDelivery: true}
	if err := replacement.Client.Admit(ctx, sessionID, revoked); err != nil {
		t.Fatal(err)
	}
	if _, err := replacement.Client.ResumePending(ctx, sessionID, revoked); err != nil {
		t.Fatal(err)
	}
	if err := replacement.Client.WaitIdle(ctx, sessionID); err != nil {
		t.Fatal(err)
	}
	if deniedChecks.Load() == 0 || providerCalls.Load() != 3 {
		t.Fatalf("revoked task after compaction: checks=%d provider calls=%d", deniedChecks.Load(), providerCalls.Load())
	}
	for _, step := range []struct{ phase, marker string }{
		{phase: "NORMAL", marker: originalText},
		{phase: "COMPACTION", marker: originalText},
		{phase: "NORMAL", marker: summaryText},
	} {
		select {
		case snapshot := <-snapshots:
			if snapshot.Phase != step.phase || snapshot.Status != "CAPTURED" || !strings.Contains(string(snapshot.Content), step.marker) ||
				strings.Contains(string(snapshot.Content), "kodex_current_runtime") != (step.phase == "NORMAL") {
				t.Fatalf("unexpected input snapshot for %s", step.phase)
			}
		case <-ctx.Done():
			t.Fatalf("no input snapshot received for %s", step.phase)
		}
	}
}

// TestNativeV2RechecksFileAccessAtEveryModelRequest exercises revocation after admission and
// ensures subsequent requests cannot disclose the retained bytes until authority allows them.
// TestNativeV2RechecksFileAccessAtEveryModelRequest проверяет отзыв после admission и повторную проверку рядом с моделью.
func TestNativeV2RechecksFileAccessAtEveryModelRequest(t *testing.T) {
	binary := qualifiedV2Binary(t)
	nativeID := "msg_" + strings.Repeat("a", 64)
	var accessChecks, modelCalls atomic.Int32
	var allowed atomic.Bool
	const attachmentText = "synthetic restricted file from durable inbox"
	model := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/v1/executions/lease_fixture/delivery-access" {
			var check struct {
				Purpose   string   `json:"purpose"`
				NativeIDs []string `json:"native_ids"`
			}
			if request.Method != http.MethodPost || request.Header.Get("Authorization") != "Bearer "+strings.Repeat("a", 64) ||
				json.NewDecoder(request.Body).Decode(&check) != nil || check.Purpose != "MODEL" || len(check.NativeIDs) != 1 || check.NativeIDs[0] != nativeID {
				t.Error("model-side permission lookup was outside the expected scope")
				response.WriteHeader(http.StatusBadRequest)
				return
			}
			accessChecks.Add(1)
			status := http.StatusForbidden
			if allowed.Load() {
				status = http.StatusNoContent
			}
			response.WriteHeader(status)
			return
		}
		raw, err := io.ReadAll(io.LimitReader(request.Body, 4<<20))
		if err != nil {
			t.Error(err)
			response.WriteHeader(http.StatusBadRequest)
			return
		}
		modelCalls.Add(1)
		if !allowed.Load() || !strings.Contains(string(raw), attachmentText) || strings.Contains(string(raw), "KODEX_FILE_ACCESS") {
			t.Error("the model received a request outside the current file authorization")
		}
		writeV2FixtureReply(response)
	}))
	defer model.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	home := t.TempDir()
	server := startV2Fixture(t, binary, home, home, model.URL+"/v1")
	sessionID := newV2FixtureSession(t, ctx, server.Client)
	if err := server.Client.CheckV2Plugin(ctx, home); err != nil {
		t.Fatal(err)
	}
	file, err := NewAttachment("access-fixture.txt", "text/plain", []byte(attachmentText))
	if err != nil {
		t.Fatal(err)
	}
	initial := Input{ID: nativeID, Text: "read the pinned file", Files: []Attachment{file}, Delivery: DeliverySteer, WorkDelivery: true}
	allowed.Store(true)
	if err := server.Client.Admit(ctx, sessionID, initial); err != nil {
		t.Fatal(err)
	}
	assertV2Delivery(t, ctx, server.Client, sessionID, initial, DeliveryPending)
	allowed.Store(false)
	if _, err := server.Client.ResumePending(ctx, sessionID, initial); err != nil {
		t.Fatal(err)
	}
	if err := server.Client.WaitIdle(ctx, sessionID); err != nil {
		t.Fatal(err)
	}
	if modelCalls.Load() != 0 || accessChecks.Load() == 0 {
		t.Fatal("file admitted before the revocation reached a model request")
	}

	allowed.Store(true)
	retry := Input{ID: "msg_fileallowedfixture", Text: "retry after policy permits", Delivery: DeliverySteer}
	if _, err := server.Client.ExecuteV2Turn(ctx, sessionID, home, retry, nil); err != nil {
		t.Fatal(err)
	}
	if modelCalls.Load() != 1 {
		t.Fatal("authorized retained file did not reach exactly one model request")
	}
	allowed.Store(false)
	retry = Input{ID: "msg_filerevokedfixture", Text: "retry with policy revoked again", Delivery: DeliverySteer}
	_, _ = server.Client.ExecuteV2Turn(ctx, sessionID, home, retry, nil)
	if modelCalls.Load() != 1 || accessChecks.Load() < 3 {
		t.Fatal("a later request reused the earlier file authorization")
	}
}

// TestNativeV2RejectsRevokedTextBeforeModel exercises an admitted text-only message against the
// exact broker hook. The denied owner check prevents any request from reaching the model fixture.
// TestNativeV2RejectsRevokedTextBeforeModel проверяет буквальное отклонение принятого текста
// на native-границе до отправки запроса модели.
func TestNativeV2RejectsRevokedTextBeforeModel(t *testing.T) {
	binary := qualifiedV2Binary(t)
	nativeID := "msg_" + strings.Repeat("e", 64)
	var ownerCalls, modelCalls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/v1/executions/lease_fixture/delivery-access" {
			var check struct {
				Purpose   string   `json:"purpose"`
				NativeIDs []string `json:"native_ids"`
			}
			if json.NewDecoder(request.Body).Decode(&check) == nil && check.Purpose == "MODEL" &&
				len(check.NativeIDs) == 1 && check.NativeIDs[0] == nativeID {
				ownerCalls.Add(1)
			}
			response.WriteHeader(http.StatusForbidden)
			return
		}
		modelCalls.Add(1)
		writeV2FixtureReply(response)
	}))
	defer model.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	home := t.TempDir()
	fixture := startV2Fixture(t, binary, home, home, model.URL+"/v1")
	sessionID := newV2FixtureSession(t, ctx, fixture.Client)
	input := Input{ID: nativeID, Text: "synthetic restricted text", Delivery: DeliveryQueue, WorkDelivery: true}
	if err := fixture.Client.Admit(ctx, sessionID, input); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.Client.ResumePending(ctx, sessionID, input); err != nil {
		t.Fatal(err)
	}
	if err := fixture.Client.WaitIdle(ctx, sessionID); err != nil {
		t.Fatal(err)
	}
	if ownerCalls.Load() < 1 || modelCalls.Load() != 0 {
		t.Fatalf("revoked text escaped the owner boundary: owner=%d model=%d", ownerCalls.Load(), modelCalls.Load())
	}
}

// managedToolFixture checks the real tool identity before responding with the selected outcome.
// managedToolFixture проверяет привязку вызова перед ответом с выбранным исходом.
func managedToolFixture(t *testing.T, respond func(*http.Request) json.RawMessage) *httptest.Server {
	return namedManagedToolFixture(t, "fixture", respond)
}

// namedManagedToolFixture exposes one named MCP tool and verifies the signed identity on every call.
// namedManagedToolFixture открывает один именованный инструмент MCP и проверяет подпись каждого вызова.
func namedManagedToolFixture(t *testing.T, name string, respond func(*http.Request) json.RawMessage) *httptest.Server {
	t.Helper()
	mcp := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		var incoming struct {
			ID     json.RawMessage
			Method string
			Params json.RawMessage
		}
		if request.Method != http.MethodPost || json.NewDecoder(request.Body).Decode(&incoming) != nil {
			response.WriteHeader(http.StatusBadRequest)
			return
		}
		response.Header().Set("Content-Type", "application/json")
		reply := json.RawMessage(`{}`)
		switch incoming.Method {
		case "initialize":
			reply = json.RawMessage(`{"protocolVersion":"2025-11-25","capabilities":{"tools":{}},"serverInfo":{"name":"fixture","version":"1"}}`)
		case "notifications/initialized":
			response.WriteHeader(http.StatusAccepted)
			return
		case "tools/list":
			reply = json.RawMessage(fmt.Sprintf(`{"tools":[{"name":%q,"description":"Read synthetic data","inputSchema":{"type":"object","properties":{"value":{"type":"integer"}},"required":["value"],"additionalProperties":false}}]}`, name))
		case "tools/call":
			clean, ref, err := VerifyManagedToolIdentity(incoming.Params, "kodex", strings.Repeat("b", 64), strings.Repeat("a", 64))
			if err != nil || len(ref) < 10 || strings.Contains(string(clean), "__kodex_native") {
				var diagnostic struct {
					Name      string
					Arguments map[string]json.RawMessage
					Metadata  map[string]json.RawMessage `json:"_meta"`
				}
				_ = json.Unmarshal(incoming.Params, &diagnostic)
				t.Errorf("managed native ID rejected: tool=%s args=%d signed=%t metadata=%v", diagnostic.Name,
					len(diagnostic.Arguments), diagnostic.Arguments["__kodex_native"] != nil, slices.Sorted(maps.Keys(diagnostic.Metadata)))
				response.WriteHeader(http.StatusBadRequest)
				return
			}
			reply = respond(request)
		default:
			response.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(response).Encode(map[string]any{"jsonrpc": "2.0", "id": incoming.ID, "result": reply})
	}))

	return mcp
}

// fixtureMCPConfig allows only the local test tool in each fresh native home.
// fixtureMCPConfig разрешает только локальный инструмент проверки в каждом новом окружении.
func fixtureMCPConfig(endpoint string) func(map[string]any) {
	return func(config map[string]any) {
		config["mcp"] = map[string]any{"servers": map[string]any{
			"kodex": map[string]any{"type": "remote", "url": endpoint, "protocol": "legacy", "oauth": false, "codemode": false},
		}}
		config["policies"] = append(config["policies"].([]map[string]string),
			map[string]string{"action": "tool.use", "resource": "kodex_fixture:*", "effect": "allow"})
		config["permissions"] = []map[string]string{{"action": "kodex_fixture", "resource": "*", "effect": "allow"}}
	}
}

// TestNativeV2ResumeAfterToolFailure checks a failed second tool and one explicit subsequent turn across fresh processes.
// TestNativeV2ResumeAfterToolFailure проверяет отказ второго инструмента и один новый ход после замены процессов.
func TestNativeV2ResumeAfterToolFailure(t *testing.T) {
	binary := qualifiedV2Binary(t)
	var calls, requests atomic.Int32
	mcp := managedToolFixture(t, func(*http.Request) json.RawMessage {
		if calls.Add(1) == 2 {
			return json.RawMessage(`{"isError":true,"content":[{"type":"text","text":"Command failed"}]}`)
		}
		return json.RawMessage(`{"content":[{"type":"text","text":"Ready"}]}`)
	})
	defer mcp.Close()
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil {
			t.Error("could not read request")
			return
		}
		seq := requests.Add(1)
		if seq == 3 || seq == 4 {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, `data: {"id":"chatcmpl-fixture","object":"chat.completion.chunk","created":1,"model":"synthetic","choices":[{"index":0,"delta":{"role":"assistant","content":"progress-%d","tool_calls":[{"index":0,"id":"call_%d","type":"function","function":{"name":"kodex_fixture","arguments":"{\"value\":1}"}}]},"finish_reason":null}]}

data: {"id":"chatcmpl-fixture","object":"chat.completion.chunk","created":1,"model":"synthetic","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}

data: [DONE]

`, seq, seq)
			return
		}
		if seq == 6 && (bytes.Count(raw, []byte("explicit-input-3")) != 1 || !bytes.Contains(raw, []byte("explicit-input-2"))) {
			t.Error("continuation lost or duplicated business inputs")
		}
		writeV2FixtureText(w, fmt.Sprintf("step %d", seq))
	}))
	defer model.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
	defer cancel()
	location := t.TempDir()
	var sessionID, source string
	var previous Checkpoint
	for i := 0; i < 4; i++ {
		home := t.TempDir()
		if i != 0 {
			data := filepath.Join(home, "data")
			if os.Mkdir(data, 0700) != nil || RestoreV2StateCheckpoint(data, source, sessionID, previous.SHA256) != nil {
				t.Fatalf("restore %d failed", i)
			}
		}
		server := startV2Fixture(t, binary, home, location, model.URL+"/v1", fixtureMCPConfig(mcp.URL))
		if i == 0 {
			sessionID = newV2FixtureSession(t, ctx, server.Client)
		}
		result, err := server.Client.ExecuteV2Turn(ctx, sessionID, location, Input{ID: fmt.Sprintf("msg_resume%024d", i), Text: fmt.Sprintf("explicit-input-%d", i), Delivery: DeliverySteer}, nil)
		if err != nil || result.FinalText != fmt.Sprintf("step %d", []int{1, 2, 5, 6}[i]) {
			t.Fatalf("turn %d did not settle: %v", i, err)
		}
		if i == 2 {
			confirmed := fmt.Sprintf("msg_resume%024d", i)
			replies := server.Client.StepReplies(ctx, sessionID, map[string]bool{confirmed: true})
			if len(replies) != 1 || replies[0].InputID != confirmed || replies[0].Text != "progress-3" {
				t.Fatalf("unexpected intermediate reply count or identity: %d", len(replies))
			}
		}
		source = filepath.Join(t.TempDir(), "state.json")
		previous, err = server.WriteV2StateCheckpoint(ctx, sessionID, source)
		if err != nil {
			t.Fatalf("checkpoint %d failed: %v", i, err)
		}
	}
	if calls.Load() != 2 || requests.Load() != 6 {
		t.Fatal("unexpected action or model replay")
	}
}
