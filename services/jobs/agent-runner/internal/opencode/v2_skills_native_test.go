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
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// allowFixtureSkills enables only the fixture's current native IDs and its managed relative resource reader.
// allowFixtureSkills разрешает только текущие ID тестовых навыков и управляемое чтение их относительных ресурсов.
func allowFixtureSkills(ids ...string) func(map[string]any) {
	return func(config map[string]any) {
		policies := append(config["policies"].([]map[string]string),
			map[string]string{"action": "skill.use", "resource": "*", "effect": "deny"},
			map[string]string{"action": "tool.use", "resource": "skill:*", "effect": "allow"},
			map[string]string{"action": "tool.use", "resource": "read_skill_file:*", "effect": "allow"})
		permissions := []map[string]string{
			{"action": "*", "resource": "*", "effect": "deny"},
			{"action": "read_skill_file", "resource": "*", "effect": "allow"},
		}
		for _, id := range ids {
			policies = append(policies, map[string]string{"action": "skill.use", "resource": id, "effect": "allow"})
			permissions = append(permissions, map[string]string{"action": "skill", "resource": id, "effect": "allow"})
		}
		config["policies"], config["permissions"] = policies, permissions
	}
}

// TestNativeV2AdvertisesOnlyCurrentSkillIDs checks both wire schemas and an exact selection after rejection of the display name.
// TestNativeV2AdvertisesOnlyCurrentSkillIDs проверяет обе схемы на проводе, отказ для отображаемого имени и выбор по точному ID.
func TestNativeV2AdvertisesOnlyCurrentSkillIDs(t *testing.T) {
	binary := qualifiedV2Binary(t)
	home, cwd := t.TempDir(), t.TempDir()
	for _, directory := range []string{home, cwd} {
		if err := os.Chmod(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	ids := []string{"skill-1", "skill-2"}
	catalog := make([]map[string]any, 0, len(ids))
	for index, id := range ids {
		name := fmt.Sprintf("fixture-display-%d", index+1)
		body := []byte(fmt.Sprintf("manifest-result-%s", id))
		digest := sha256.Sum256(body)
		source := filepath.Join(t.TempDir(), "SKILL.md")
		if err := os.WriteFile(source, body, 0o400); err != nil {
			t.Fatal(err)
		}
		catalog = append(catalog, map[string]any{"id": id, "name": name, "description": "Managed selector test skill",
			"manifest": map[string]any{"path": "SKILL.md", "source": source, "bytes": len(body), "digest": "sha256:" + hex.EncodeToString(digest[:])},
			"files":    []any{}})
	}
	rawCatalog, err := json.Marshal(catalog)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := InstallCurrentSkills(home, string(rawCatalog)); err != nil {
		t.Fatal(err)
	}
	mirror := newNativeInputMirror(t)
	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(request.Body, 4<<20))
		if err != nil {
			response.WriteHeader(http.StatusBadRequest)
			return
		}
		sequence := requests.Add(1)
		if sequence <= 3 {
			mirror.requests <- raw
		}
		wire := string(raw)
		switch sequence {
		case 1:
			var payload struct {
				Tools []struct {
					Function struct {
						Name       string `json:"name"`
						Parameters struct {
							Properties map[string]struct {
								Enum        []string `json:"enum"`
								Description string   `json:"description"`
							} `json:"properties"`
							Required []string `json:"required"`
						} `json:"parameters"`
					} `json:"function"`
				} `json:"tools"`
			}
			if json.Unmarshal(raw, &payload) != nil {
				t.Error("invalid model wire request")
			}
			checked := make(map[string]bool)
			for _, tool := range payload.Tools {
				function := tool.Function
				if function.Name != "skill" && function.Name != "read_skill_file" {
					continue
				}
				id := function.Parameters.Properties["id"]
				checked[function.Name] = slices.Equal(id.Enum, ids) && slices.Contains(function.Parameters.Required, "id") &&
					strings.Contains(id.Description, "ID from the available skills list") && strings.Contains(id.Description, "display label")
			}
			if !checked["skill"] || !checked["read_skill_file"] {
				t.Error("model wire schemas did not publish the exact managed selectors")
			}
			writeV2FixtureToolCall(response, sequence, "skill", `{"id":"fixture-display-2"}`)
		case 2:
			if !strings.Contains(wire, "Managed skill access is invalid or unavailable") || strings.Contains(wire, "manifest-result-skill-") {
				t.Error("display name was accepted as an ID")
			}
			writeV2FixtureToolCall(response, sequence, "skill", `{"id":"skill-2"}`)
		case 3:
			if !strings.Contains(wire, "manifest-result-skill-2") || strings.Contains(wire, "manifest-result-skill-1") {
				t.Error("exact selector did not load the expected manifest")
			}
			writeV2FixtureReply(response)
		default:
			response.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer upstream.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	native := startV2FixtureWithEnvironment(t, binary, home, cwd, filepath.Join(home, "data"), upstream.URL+"/v1", mirror.environment, allowFixtureSkills(ids...))
	id := newV2FixtureSession(t, ctx, native.Client)
	if _, err := native.Client.ExecuteV2Turn(ctx, id, cwd, Input{ID: "msg_skillselectors", Text: "Load the second skill", Delivery: DeliverySteer}, nil); err != nil {
		t.Fatal(err)
	}
	mirror.verify(t, ctx, 3)
	if requests.Load() != 3 {
		t.Fatalf("unexpected model request count %d", requests.Load())
	}
}

// TestNativeV2OnlyCurrentSkillsAreAvailable uses the real process to read pinned reference and
// script sources. Executable formats, unlisted paths and withdrawn skill content remain closed.
// TestNativeV2OnlyCurrentSkillsAreAvailable читает закреплённый справочник и исходник скрипта
// через реальный процесс. Исполняемый формат, посторонние пути и отозванный навык закрыты.
func TestNativeV2OnlyCurrentSkillsAreAvailable(t *testing.T) {
	binary := qualifiedV2Binary(t)
	home, cwd := t.TempDir(), t.TempDir()
	for _, directory := range []string{home, cwd} {
		if err := os.Chmod(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	files := t.TempDir()
	const resource = "bound-reference-marker"
	const script = "printf '%s' bound-script-marker"
	pin := func(path, source, body string) map[string]any {
		t.Helper()
		if err := os.WriteFile(source, []byte(body), 0o400); err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256([]byte(body))
		return map[string]any{"path": path, "source": source, "bytes": len(body), "digest": "sha256:" + hex.EncodeToString(digest[:])}
	}
	catalog, err := json.Marshal([]any{map[string]any{
		"id": "skill-1", "name": "Fixture skill", "description": "Bound native skill description",
		"manifest": pin("SKILL.md", filepath.Join(files, "SKILL.md"), "bound-manifest-marker"),
		"files": []any{
			pin("references/template.txt", filepath.Join(files, "internal-bundle-ref.txt"), resource),
			pin("scripts/check.sh", filepath.Join(files, "internal-shell-source.sh"), script),
			pin("scripts/quarantined.sh", filepath.Join(files, "internal-quarantined.sh"), "#!/bin/sh\nprintf '%s' quarantined-script-marker"),
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := InstallCurrentSkills(home, string(catalog)); err != nil {
		t.Fatal(err)
	}

	var requests atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(request.Body, 4<<20))
		if err != nil {
			response.WriteHeader(http.StatusBadRequest)
			return
		}
		wire := string(raw)
		if strings.Contains(wire, "internal-bundle-ref") || strings.Contains(wire, "internal-shell-source") ||
			strings.Contains(wire, "quarantined-script-marker") || strings.Contains(wire, `"name":"read"`) ||
			strings.Contains(wire, `"name":"bash"`) || strings.Contains(wire, "__kodex_native") {
			t.Error("model saw an unrelated tool or private file location")
		}
		sequence := requests.Add(1)
		switch sequence {
		case 1:
			if !strings.Contains(wire, "Bound native skill description") || strings.Contains(wire, "bound-manifest-marker") {
				t.Error("skill description was missing or body was loaded before selection")
			}
			writeV2FixtureToolCall(response, sequence, "skill", `{"id":"skill-1"}`)
		case 2:
			if !strings.Contains(wire, "bound-manifest-marker") || !strings.Contains(wire, "references/template.txt") {
				t.Error("native skill did not return its manifest and bound resource paths")
			}
			writeV2FixtureToolCall(response, sequence, "read_skill_file", `{"id":"skill-1","path":"references/template.txt"}`)
		case 3:
			if !strings.Contains(wire, resource) {
				t.Error("exact relative file bytes did not reach the model")
			}
			writeV2FixtureToolCall(response, sequence, "read_skill_file", `{"id":"skill-1","path":"scripts/check.sh"}`)
		case 4:
			if !strings.Contains(wire, script) {
				t.Error("pinned script source did not reach the model as text")
			}
			writeV2FixtureToolCall(response, sequence, "read_skill_file", `{"id":"skill-1","path":"scripts/quarantined.sh"}`)
		case 5:
			if !strings.Contains(wire, "Managed skill access is invalid or unavailable") {
				t.Error("script with an executable header did not produce the closed error")
			}
			writeV2FixtureToolCall(response, sequence, "read_skill_file", `{"id":"skill-1","path":"../../private.txt"}`)
		case 6:
			if !strings.Contains(wire, "Managed skill access is invalid") {
				t.Error("unlisted file attempt did not produce the closed error")
			}
			writeV2FixtureReply(response)
		case 7:
			if strings.Contains(wire, "Bound native skill description") || strings.Contains(wire, "bound-manifest-marker") ||
				strings.Contains(wire, resource) || strings.Contains(wire, script) {
				t.Error("rejoin sent data from a withdrawn skill to the model")
			}
			writeV2FixtureReply(response)
		default:
			response.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer upstream.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	native := startV2Fixture(t, binary, home, cwd, upstream.URL+"/v1", allowFixtureSkills("skill-1"))
	id := newV2FixtureSession(t, ctx, native.Client)
	if _, err := native.Client.ExecuteV2Turn(ctx, id, cwd, Input{ID: "msg_skillsfixture", Text: "Read approved skill", Delivery: DeliverySteer}, nil); err != nil {
		t.Fatal(err)
	}
	transcript, err := native.Client.ExportV2Transcript(ctx, id)
	if err != nil || !strings.Contains(string(transcript), resource) || !strings.Contains(string(transcript), script) {
		t.Fatalf("native history did not retain the settled skill result: %v", err)
	}
	if err := native.Stop(); err != nil {
		t.Fatal(err)
	}
	replacement := startV2Fixture(t, binary, t.TempDir(), cwd, upstream.URL+"/v1")
	if err := importFixtureTranscript(ctx, replacement.Client, transcript, id, cwd); err != nil {
		t.Fatal(err)
	}
	if _, err := replacement.Client.ExecuteV2Turn(ctx, id, cwd, Input{ID: "msg_withdrawnskill", Text: "Continue after withdrawal", Delivery: DeliverySteer}, nil); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 7 {
		t.Fatalf("unexpected model request count %d", requests.Load())
	}
}
