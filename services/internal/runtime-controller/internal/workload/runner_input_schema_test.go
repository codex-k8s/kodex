package workload

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/libs/go/runtimepolicywire"
	"github.com/google/jsonschema-go/jsonschema"
	"k8s.io/client-go/kubernetes/fake"
)

// TestRunnerInputSchemaV10MatchesRuntimePayload compares the schema shape with
// RunnerInput tags, validates generated turn/warm payloads and distinguishes
// bootstrap profile keys from opaque aggregate references without widening either.
// TestRunnerInputSchemaV10MatchesRuntimePayload сверяет схему с тегами RunnerInput,
// проверяет turn/warm payload и отличает bootstrap profile keys от opaque-ссылок
// агрегатов без расширения допустимых значений обоих видов.
func TestRunnerInputSchemaV10MatchesRuntimePayload(t *testing.T) {
	compiled, properties, required := loadRunnerInputSchema(t)
	assertRunnerInputShape(t, properties, required)

	manager := newTestManager(t, fake.NewSimpleClientset())
	turn, _, err := manager.BuildTurnInput(testExecution(false))
	if err != nil {
		t.Fatalf("BuildTurnInput() error = %v", err)
	}
	validateRunnerInputSchema(t, compiled, turn)

	warm, _, err := manager.BuildWarmInput(testWarmRevision())
	if err != nil {
		t.Fatalf("BuildWarmInput() error = %v", err)
	}
	validateRunnerInputSchema(t, compiled, warm)
	for _, input := range []runtimecontract.RunnerInput{turn, warm} {
		if input.RuntimeProfileRef != "builtin-safe-runtime" {
			t.Fatal("production bootstrap runtime key missing from warm/turn fixture")
		}
		raw, err := runtimecontract.EncodeRunnerInput(input)
		if err != nil {
			t.Fatal(err)
		}
		if decoded, err := runtimecontract.DecodeRunnerInput(raw); err != nil || decoded.RuntimeProfileRef != input.RuntimeProfileRef {
			t.Fatal("runner rejected controller-produced bootstrap profile")
		}
		document := decodeJSONInstance(t, raw).(map[string]any)
		resources := document["environment_policy"].(map[string]any)["resources"].(map[string]any)
		for key, maximum := range map[string]int{
			"image_preparation_seconds": 604800, "turn_seconds": 604800, "model_request_seconds": 604800,
			"model_first_delta_seconds": 604800, "model_idle_seconds": 604800,
			"pod_startup_seconds": 300, "image_pull_seconds": 300, "workspace_init_seconds": 300,
			"tool_seconds": 60, "command_seconds": 45, "stop_seconds": 10, "checkpoint_seconds": 20,
			"result_transfer_seconds": 120, "terminal_report_seconds": 120,
		} {
			resources[key] = float64(maximum + 1)
			if compiled.Validate(document) == nil {
				t.Fatalf("schema admitted oversized %s", key)
			}
			resources[key] = float64(maximum)
			if err := compiled.Validate(document); err != nil {
				t.Fatalf("schema rejected %s at the upper bound: %v", key, err)
			}
		}
		for _, key := range []string{"", "short", strings.Repeat("a", 129), "runtime/key", "runtime.key", "runtime key", "runtime\nkey", "runtime-ключ"} {
			object := decodeJSONInstance(t, raw).(map[string]any)
			object["runtime_profile_ref"] = key
			if compiled.Validate(object) == nil {
				t.Fatal("schema admitted invalid profile key")
			}
		}
		for _, field := range []string{"agent_ref", "role_definition_ref", "provider_account_ref", "runtime_config_ref"} {
			object := decodeJSONInstance(t, raw).(map[string]any)
			object[field] = "builtin-safe-runtime"
			if compiled.Validate(object) == nil {
				t.Fatal("schema widened aggregate reference")
			}
		}
	}
}

// TestRunnerInputSchemaV10ManagedPolicies follows the controller turn path from
// protobuf through the runner codec, then rejects incomplete or incompatible
// nested policies in the JSON schema without modifying sealed input in place.
// TestRunnerInputSchemaV10ManagedPolicies проверяет ход контроллера от protobuf
// до кодека runner и отказ JSON-схемы для неполных либо несовместимых вложенных
// политик без изменения закреплённого входа.
func TestRunnerInputSchemaV10ManagedPolicies(t *testing.T) {
	compiled, _, _ := loadRunnerInputSchema(t)
	manager := newTestManager(t, fake.NewSimpleClientset())
	for _, mode := range []string{runtimecontract.RuntimeWebAccessPublicReadOnly, runtimecontract.RuntimeWebAccessAllowlistReadOnly} {
		t.Run(mode, func(t *testing.T) {
			execution := testExecution(false)
			policy := runtimecontract.DefaultRuntimeEnvironmentPolicy()
			policy.ManagedWorkspace = true
			first, idle := int64(1), int64(604800)
			policy.Resources.ModelFirstDeltaSeconds, policy.Resources.ModelIdleSeconds = &first, &idle
			policy.Resources.WorkspacePermissions = &runtimecontract.RuntimeWorkspacePermissions{Read: true, Create: true, Update: true, Remove: true, PublishFiles: true}
			policy.Resources.WorkspacePackages = &runtimecontract.RuntimeWorkspacePackages{
				Mode: runtimecontract.WorkspacePackagesMirrors, PythonIndexURL: "https://packages.example.com/simple/",
				NodeRegistryURL: "https://packages.example.com/npm/", ArtifactDomains: []string{"files.example.com"},
			}
			policy.Network.WebAccess = runtimecontract.RuntimeWebAccess{Mode: mode}
			if mode == runtimecontract.RuntimeWebAccessPublicReadOnly {
				policy.Network.WebAccess.ExcludedDomains = []string{"*.private.example.com"}
			} else {
				policy.Network.WebAccess.Rules = []runtimecontract.RuntimeWebAccessRule{{
					DomainPattern: "packages.example.com", Protocol: runtimecontract.RuntimeWebProtocolHTTPS,
					Port: 443, HTTPMethods: []string{runtimecontract.RuntimeHTTPMethodGet},
				}}
			}
			policy, err := runtimecontract.NormalizeRuntimeEnvironmentPolicy(policy)
			if err != nil {
				t.Fatal(err)
			}
			wire := testRuntimeEnvironmentPolicyProto(policy)
			wire.Resources.ModelFirstDeltaSeconds = policy.Resources.ModelFirstDeltaSeconds
			wire.Resources.ModelIdleSeconds = policy.Resources.ModelIdleSeconds
			wire.Resources.WorkspacePermissions = runtimepolicywire.WorkspacePermissionsToProto(policy.Resources.WorkspacePermissions)
			wire.Resources.WorkspacePackages = runtimepolicywire.WorkspacePackagesToProto(policy.Resources.WorkspacePackages)
			if mode == runtimecontract.RuntimeWebAccessPublicReadOnly {
				wire.Network.WebAccess.Mode = controlplanev1.RuntimeWebAccessMode_RUNTIME_WEB_ACCESS_MODE_PUBLIC_READ_ONLY
				wire.Network.WebAccess.ExcludedDomains = policy.Network.WebAccess.ExcludedDomains
			}
			execution.Revision.EnvironmentPolicy = wire
			image, tools := runtimeEnvironmentContract(execution.Revision)
			execution.Revision.RuntimeEnvironmentDigest, err = runtimecontract.RuntimeEnvironmentDigest(nil, nil, image, tools, policy)
			if err != nil {
				t.Fatal(err)
			}
			sealTestTurnExecution(execution)
			turn, _, err := manager.BuildTurnInput(execution)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := runtimecontract.EncodeRunnerInput(turn)
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := runtimecontract.DecodeRunnerInput(raw)
			if err != nil || !reflect.DeepEqual(decoded.EnvironmentPolicy, policy) {
				t.Fatalf("managed environment did not survive the runner codec: %v", err)
			}
			if err := compiled.Validate(decodeJSONInstance(t, raw)); err != nil {
				t.Fatal(err)
			}
			for name, mutate := range map[string]func(map[string]any){
				"detached": func(p map[string]any) { delete(p, "managed_workspace") },
				"partial": func(p map[string]any) {
					delete(p["resources"].(map[string]any)["workspace_permissions"].(map[string]any), "remove")
				},
				"index": func(p map[string]any) {
					p["resources"].(map[string]any)["workspace_packages"] = map[string]any{"mode": "MIRRORS"}
				},
				"credentials": func(p map[string]any) {
					p["resources"].(map[string]any)["workspace_packages"].(map[string]any)["python_index_url"] = "https://user@packages.example.com/"
				},
				"method": func(p map[string]any) {
					web := p["network"].(map[string]any)["web_access"].(map[string]any)
					if mode == runtimecontract.RuntimeWebAccessPublicReadOnly {
						web["mode"] = "NONE"
						return
					}
					web["rules"].([]any)[0].(map[string]any)["http_methods"] = []any{"POST"}
				},
			} {
				document := decodeJSONInstance(t, raw).(map[string]any)
				mutate(document["environment_policy"].(map[string]any))
				if compiled.Validate(document) == nil {
					t.Fatalf("schema accepted invalid policy %s", name)
				}
			}
		})
	}
}

// TestRunnerInputSchemaV10CarriesOnlySecretDescriptors validates synthetic env
// descriptors without copying Secret bytes, then rejects injected secret values
// and unknown fields; fixture hashes do not prove a real Secret read or scan.
// TestRunnerInputSchemaV10CarriesOnlySecretDescriptors проверяет синтетические env
// descriptors без копирования Secret bytes, затем отвергает внедрённое значение
// секрета и неизвестные поля; fixture hashes не доказывают чтение Secret или scan.
func TestRunnerInputSchemaV10CarriesOnlySecretDescriptors(t *testing.T) {
	compiled, _, _ := loadRunnerInputSchema(t)
	secretValue := []byte("runner-schema-secret-fixture")
	digest := sha256.Sum256(secretValue)
	values := []runtimecontract.RuntimeEnvironmentValue{{Name: "FEATURE_FLAG", Value: "enabled"}}
	projections := []runtimecontract.RuntimeSecretProjection{{
		Name: "SERVICE_TOKEN", SecretName: "runtime-agent-environment-r1", SecretKey: "token",
		SecretUID: "20000000-0000-4000-8000-000000000001", SecretResourceVersion: "7",
		ContentSHA256: hex.EncodeToString(digest[:]),
	}}
	execution := testExecution(false)
	image, tools := runtimeEnvironmentContract(execution.Revision)
	environmentDigest, err := runtimecontract.RuntimeEnvironmentDigest(values, projections, image, tools)
	if err != nil {
		t.Fatalf("RuntimeEnvironmentDigest() error = %v", err)
	}
	execution.Revision.EnvironmentValues = []*controlplanev1.RuntimeEnvironmentValue{{Name: values[0].Name, Value: values[0].Value}}
	execution.Revision.SecretProjections = []*controlplanev1.RuntimeSecretDescriptor{{
		Name: projections[0].Name, SecretName: projections[0].SecretName, SecretKey: projections[0].SecretKey,
		SecretUid: projections[0].SecretUID, SecretResourceVersion: projections[0].SecretResourceVersion,
		ContentSha256: projections[0].ContentSHA256,
	}}
	execution.Revision.RuntimeEnvironmentDigest = environmentDigest
	sealTestTurnExecution(execution)
	manager := newTestManager(t, fake.NewSimpleClientset())
	input, _, err := manager.BuildTurnInput(execution)
	if err != nil {
		t.Fatalf("BuildTurnInput() error = %v", err)
	}
	raw, err := runtimecontract.EncodeRunnerInput(input)
	if err != nil {
		t.Fatalf("EncodeRunnerInput() error = %v", err)
	}
	if bytes.Contains(raw, secretValue) {
		t.Fatal("runner input contains a runtime Secret value")
	}
	instance := decodeJSONInstance(t, raw)
	if err := compiled.Validate(instance); err != nil {
		t.Fatalf("runner input with an exact Secret descriptor does not match v10 schema: %v", err)
	}

	object := instance.(map[string]any)
	secret := object["secret_projections"].([]any)[0].(map[string]any)
	secret["value"] = string(secretValue)
	if err := compiled.Validate(object); err == nil {
		t.Fatal("v10 schema accepted a Secret value inside runner input")
	}
	delete(secret, "value")
	object["unexpected"] = true
	if err := compiled.Validate(object); err == nil {
		t.Fatal("v10 schema accepted an unknown top-level field")
	}
}

// TestRunnerInputSchemaV10RejectsDetachedAttachmentLineage mutates a valid JSON
// instance to remove turn/set links or mismatch provenance, requiring schema
// rejection; it does not substitute for owner-side attachment eligibility.
// TestRunnerInputSchemaV10RejectsDetachedAttachmentLineage убирает связи turn/set
// или меняет provenance корректного JSON и требует отказа схемы;
// это не замена проверки допустимости вложения у владельца.
func TestRunnerInputSchemaV10RejectsDetachedAttachmentLineage(t *testing.T) {
	compiled, _, _ := loadRunnerInputSchema(t)
	manager := newTestManager(t, fake.NewSimpleClientset())
	input, _, err := manager.BuildTurnInput(testExecution(false))
	if err != nil {
		t.Fatalf("BuildTurnInput() error = %v", err)
	}
	raw, err := runtimecontract.EncodeRunnerInput(input)
	if err != nil {
		t.Fatalf("EncodeRunnerInput() error = %v", err)
	}

	tests := map[string]func(map[string]any){
		"missing turn lineage": func(object map[string]any) {
			delete(object["attachment_sets"].([]any)[0].(map[string]any), "turn_ref")
		},
		"invalid set provenance": func(object map[string]any) {
			object["attachment_sets"].([]any)[0].(map[string]any)["provenance"] = "SESSION_HISTORY"
		},
		"missing artifact set": func(object map[string]any) {
			delete(object["input_artifacts"].([]any)[0].(map[string]any), "attachment_set_ref")
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			object := decodeJSONInstance(t, raw).(map[string]any)
			mutate(object)
			if err := compiled.Validate(object); err == nil {
				t.Fatal("v10 schema accepted detached attachment provenance")
			}
		})
	}
}

// loadRunnerInputSchema strictly decodes the repository v10 schema as one JSON
// document, resolves it and separately returns its property/required lists.
// It fails the calling test on unsupported fields, trailing data or resolution.
// loadRunnerInputSchema строго декодирует v10-схему репозитория как один JSON,
// разрешает её и отдельно возвращает списки свойств и обязательных полей.
// Неизвестные поля, лишние данные и ошибка разрешения завершают тест.
func loadRunnerInputSchema(t *testing.T) (*jsonschema.Resolved, map[string]json.RawMessage, []string) {
	t.Helper()
	root := filepath.Join("..", "..", "..", "..", "..")
	raw, err := os.ReadFile(filepath.Join(root, "contracts", "runtime-controller", "v10", "agent-runner-input.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var compiled jsonschema.Schema
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&compiled); err != nil {
		t.Fatalf("runner input schema is unsupported: %v", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		t.Fatal("runner input schema contains trailing data")
	}
	resolved, err := compiled.Resolve(nil)
	if err != nil {
		t.Fatalf("runner input schema cannot be resolved: %v", err)
	}
	var shape struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if err := json.Unmarshal(raw, &shape); err != nil {
		t.Fatal(err)
	}
	return resolved, shape.Properties, shape.Required
}

// assertRunnerInputShape compares sorted schema property/required names with
// reflected RunnerInput JSON tags, sorting the supplied required slice in place.
// It checks field presence, not semantic equivalence of every property rule.
// assertRunnerInputShape сравнивает отсортированные имена свойств и обязательных
// полей схемы с JSON-тегами RunnerInput, сортируя переданный required на месте.
// Проверяется состав полей, не смысловое равенство всех правил свойств.
func assertRunnerInputShape(t *testing.T, properties map[string]json.RawMessage, required []string) {
	t.Helper()
	typeOfInput := reflect.TypeOf(runtimecontract.RunnerInput{})
	wantProperties := make([]string, 0, typeOfInput.NumField())
	wantRequired := make([]string, 0, typeOfInput.NumField())
	for index := 0; index < typeOfInput.NumField(); index++ {
		tag := typeOfInput.Field(index).Tag.Get("json")
		parts := strings.Split(tag, ",")
		wantProperties = append(wantProperties, parts[0])
		if len(parts) == 1 || parts[1] != "omitempty" {
			wantRequired = append(wantRequired, parts[0])
		}
	}
	gotProperties := make([]string, 0, len(properties))
	for name := range properties {
		gotProperties = append(gotProperties, name)
	}
	sort.Strings(gotProperties)
	sort.Strings(wantProperties)
	sort.Strings(required)
	sort.Strings(wantRequired)
	if !reflect.DeepEqual(gotProperties, wantProperties) {
		t.Fatalf("schema properties do not match RunnerInput JSON fields:\n got %v\nwant %v", gotProperties, wantProperties)
	}
	if !reflect.DeepEqual(required, wantRequired) {
		t.Fatalf("schema required fields do not match RunnerInput JSON tags:\n got %v\nwant %v", required, wantRequired)
	}
}

// validateRunnerInputSchema uses the real runner encoder, decodes its JSON as
// an instance and requires validation against the supplied resolved schema;
// serialization or schema failure terminates the calling test.
// validateRunnerInputSchema кодирует input настоящим runner encoder, переводит
// JSON в instance и требует соответствия переданной разрешённой схеме;
// ошибка кодирования или проверки завершает вызывающий тест.
func validateRunnerInputSchema(t *testing.T, schema *jsonschema.Resolved, input runtimecontract.RunnerInput) {
	t.Helper()
	raw, err := runtimecontract.EncodeRunnerInput(input)
	if err != nil {
		t.Fatalf("EncodeRunnerInput() error = %v", err)
	}
	if err := schema.Validate(decodeJSONInstance(t, raw)); err != nil {
		t.Fatalf("actual %s runner input does not match v10 schema: %v", input.Mode, err)
	}
}

// decodeJSONInstance unmarshals one JSON value into Go's generic representation
// for schema mutation tests; it does not enforce duplicate-key or domain rules.
// decodeJSONInstance декодирует JSON в общее Go-представление для тестовых
// мутаций схемы, не проверяя повторные ключи и доменные правила.
func decodeJSONInstance(t *testing.T, raw []byte) any {
	t.Helper()
	var instance any
	if err := json.Unmarshal(raw, &instance); err != nil {
		t.Fatal(err)
	}
	return instance
}
