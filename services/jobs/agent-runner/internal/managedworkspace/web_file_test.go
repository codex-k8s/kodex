package managedworkspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/filetransfer"
)

// downloadFixture enables a single synthetic GET origin and supplies a controller stream without networking.
// downloadFixture разрешает один тестовый источник GET и подставляет поток контроллера без обращения к сети.
func downloadFixture(t *testing.T, data []byte) (*Handler, *[]runtimecontract.NativeToolCall) {
	t.Helper()
	h, calls := handlerFixture(t)
	policy := runtimecontract.DefaultRuntimeEnvironmentPolicyWithoutDigests()
	policy.ManagedWorkspace = true
	policy.Network.WebAccess = runtimecontract.RuntimeWebAccess{Mode: runtimecontract.RuntimeWebAccessAllowlistReadOnly, Rules: []runtimecontract.RuntimeWebAccessRule{
		{DomainPattern: "example.com", Protocol: "HTTPS", Port: 443, HTTPMethods: []string{"GET"}},
	}}
	var err error
	h.store.input.EnvironmentPolicy, err = runtimecontract.NormalizeRuntimeEnvironmentPolicy(policy)
	if err != nil || !runtimecontract.RuntimeWebDownloadAvailable(h.store.input) {
		t.Fatal("web file fixture unavailable", err)
	}
	h.openWebFile = func(_ context.Context, input runtimecontract.RunnerInput, raw string, _ ...string) (filetransfer.WebFile, error) {
		if raw != "https://example.com/image?q=NEVER" || input.InputDigest != h.store.input.InputDigest {
			t.Fatal("unexpected target or input")
		}
		sum := sha256.Sum256(data)
		return filetransfer.WebFile{Body: io.NopCloser(bytes.NewReader(data)), Digest: func() string { return hex.EncodeToString(sum[:]) }}, nil
	}
	return h, calls
}

// TestWorkspaceWebDownloadToOutbox checks opaque downloads, exact original bytes through the
// existing publication path and a redacted activity record for each supported media type.
// TestWorkspaceWebDownloadToOutbox проверяет загрузку и точное копирование исходных байтов
// в каталог публикации и безопасную запись действия для всех поддерживаемых форматов.
func TestWorkspaceWebDownloadToOutbox(t *testing.T) {
	for _, test := range []struct{ ext, prefix string }{
		{"pdf", "%PDF-1.7"}, {"zip", "PK\x03\x04"}, {"bin", "\x00\xff"}, {"svg", "<svg>"}, {"jpg", "\xff\xd8\xff"}, {"png", "\x89PNG\r\n\x1a\n"},
		{"gif", "GIF89a"}, {"webp", "RIFF\x00\x00\x00\x00WEBPVP8 "},
	} {
		t.Run(test.ext, func(t *testing.T) {
			content := append([]byte(test.prefix), bytes.Repeat([]byte("NEVER"), 200000)...)
			if test.ext == "bin" {
				content = append(content, make([]byte, (16<<20)+1-len(content))...)
			}
			h, calls := downloadFixture(t, content)
			name := "product." + test.ext
			if test.ext == "bin" {
				name = "binary-without-extension"
			}
			args := json.RawMessage(`{"path":"work/products/` + name + `","url":"https://example.com/image?q=NEVER"}`)
			ctx := t.Context()
			got, err := h.call(ctx, "workspace-download-import", runtimecontract.WorkspaceToolDownload, args)
			sum := sha256.Sum256(content)
			if err != nil || got.(map[string]any)["sha256"] != hex.EncodeToString(sum[:]) || got.(map[string]any)["size_bytes"] != int64(len(content)) {
				t.Fatal("file write failed", err)
			}
			if _, err := h.call(ctx, "workspace-download-duplicate", runtimecontract.WorkspaceToolDownload, args); err == nil {
				t.Fatal("replaced existing file")
			}
			result, err := h.call(ctx, "workspace-download-publish", runtimecontract.WorkspaceToolWrite, json.RawMessage(`{"path":"outbox/`+name+`","source_path":"work/products/`+name+`","expected_sha256":"ABSENT","explanation":"Product file"}`))
			if err != nil || result.(map[string]any)["status"] != "STAGED" {
				t.Fatal("file staging failed", err)
			}
			for _, relative := range []string{"work/products/", ".kodex/outbox/"} {
				data, err := os.ReadFile(filepath.Join(h.store.root, relative, name))
				if err != nil || !bytes.Equal(data, content) {
					t.Fatal("file bytes changed", err)
				}
			}
			raw, err := json.Marshal([]any{got, result, calls})
			if err != nil || bytes.Contains(raw, []byte("NEVER")) || len(raw) > 10000 {
				t.Fatal("web request or content escaped in receipt")
			}
		})
	}
}

// TestWorkspaceWebDownloadRestrictions rejects malformed selectors and disabled profiles before fetching anything.
// TestWorkspaceWebDownloadRestrictions исключает некорректные пути и отключённые профили до обращения к источнику.
func TestWorkspaceWebDownloadRestrictions(t *testing.T) {
	const request = `{"path":"work/x.jpg","url":"https://example.com/image?q=NEVER"}`
	for _, bad := range []string{"outbox/x.jpg", "work/../x.jpg", "work/.x.jpg", "work/.dir/x.jpg", "work/link/x.jpg", "unauthorized", "mixed", "explanation", "existing", "capability", "disabled", "digest", "read-only", "missing", "invalid URL", "wrong host"} {
		t.Run(bad, func(t *testing.T) {
			h, _ := downloadFixture(t, nil)
			h.openWebFile = func(context.Context, runtimecontract.RunnerInput, string, ...string) (filetransfer.WebFile, error) {
				t.Fatal("unexpected controller call")
				return filetransfer.WebFile{}, errFiles
			}
			raw := request
			switch bad {
			case "disabled":
				h.store.input.EnvironmentPolicy.NetworkDigest = ""
			case "capability":
				h.store.input.Capabilities = nil
			case "read-only":
				h.store.input.WorkspaceAccess = "read-only"
			case "missing":
				h.openWebFile = nil
			case "unauthorized":
				h.owner = func(context.Context, string, string, map[string]any) (map[string]any, error) { return nil, errFiles }
			case "existing":
				if err := os.WriteFile(filepath.Join(h.store.root, "work/x.jpg"), []byte("unchanged"), 0600); err != nil {
					t.Fatal(err)
				}
			case "digest":
				raw = strings.Replace(raw, "}", `,"expected_sha256":"ABSENT"}`, 1)
			case "mixed":
				raw = strings.Replace(raw, "}", `,"text":"data"}`, 1)
			case "explanation":
				raw = strings.Replace(raw, "}", `,"explanation":""}`, 1)
			case "invalid URL":
				raw = strings.Replace(raw, "https://", "http://", 1)
			case "wrong host":
				raw = strings.Replace(raw, "example.com", "other.example.com", 1)
			default:
				raw = strings.Replace(raw, "work/x.jpg", bad, 1)
				if bad == "work/link/x.jpg" {
					if err := os.Symlink(t.TempDir(), filepath.Join(h.store.root, "work/link")); err != nil {
						t.Fatal(err)
					}
				}
			}
			if _, err := h.call(t.Context(), "workspace-download-invalid", runtimecontract.WorkspaceToolDownload, json.RawMessage(raw)); err == nil {
				t.Fatal("invalid import accepted")
			}
			if bad == "existing" {
				data, err := os.ReadFile(filepath.Join(h.store.root, "work/x.jpg"))
				if err != nil || string(data) != "unchanged" {
					t.Fatal("existing file lost")
				}
			}
		})
	}
}

// TestWorkspaceWebDownloadRollback refuses partial, corrupted, cancelled and revoked writes, including
// a terminal activity failure after installation. No temporary file or external data remains.
// TestWorkspaceWebDownloadRollback отклоняет неполные и повреждённые записи, отмену и отзыв прав,
// включая отказ записи итогового действия. Временные файлы и внешнее содержимое не сохраняются.
func TestWorkspaceWebDownloadRollback(t *testing.T) {
	for _, failure := range []string{"digest", "missing", "partial", "quota", "corrupt", "cancel", "publish", "after", "record", "denied"} {
		t.Run(failure, func(t *testing.T) {
			h, _ := downloadFixture(t, append([]byte("GIF89a"), make([]byte, 1024)...))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			open, owner, record := h.openWebFile, h.owner, h.record
			if failure == "quota" {
				quota, err := runtimecontract.RuntimeWorkspacePolicyWithLimits(&runtimecontract.RuntimeWorkspaceLimits{MaxBytes: 512, MaxFiles: 10})
				if err != nil {
					t.Fatal(err)
				}
				h.store.input.WorkspacePolicy = quota
			}
			h.openWebFile = func(ctx context.Context, input runtimecontract.RunnerInput, target string, _ ...string) (filetransfer.WebFile, error) {
				image, err := open(ctx, input, target)
				switch failure {
				case "digest":
					image.Digest = func() string { return strings.Repeat("1", 64) }
				case "missing":
					image.Digest = nil
				case "partial":
					image.Body = io.NopCloser(strings.NewReader("short"))
				case "corrupt":
					image.Body = io.NopCloser(strings.NewReader(strings.Repeat("x", 1030)))
				case "cancel":
					cancel()
				case "denied":
					return filetransfer.WebFile{}, filetransfer.ErrDownloadDenied
				}
				return image, err
			}
			h.owner = func(ctx context.Context, id, tool string, args map[string]any) (map[string]any, error) {
				if strings.HasSuffix(id, "-"+failure) {
					return nil, errFiles
				}
				return owner(ctx, id, tool, args)
			}
			h.record = func(ctx context.Context, call runtimecontract.NativeToolCall) error {
				if failure == "record" && call.Revision == 2 {
					return errFiles
				}
				return record(ctx, call)
			}
			result, err := h.call(ctx, "workspace-download-failure", runtimecontract.WorkspaceToolDownload, json.RawMessage(`{"path":"work/x.gif","url":"https://example.com/image?q=NEVER"}`))
			if result != nil || err == nil || failure == "denied" && !errors.Is(err, filetransfer.ErrDownloadDenied) {
				t.Fatal("invalid download accepted", err)
			}
			entries, err := os.ReadDir(filepath.Join(h.store.root, "work"))
			if err != nil || len(entries) != 0 {
				t.Fatal("failed write retained files", err)
			}
		})
	}
}

// TestWorkspaceWebDownloadCatalog checks both discovery and schema when GET access is missing,
// while preserving ordinary local writes for the same managed workspace.
// TestWorkspaceWebDownloadCatalog проверяет объявление инструмента и схему при отсутствии
// допуска к GET. Обычная запись в ту же рабочую папку должна остаться доступной.
func TestWorkspaceWebDownloadCatalog(t *testing.T) {
	h, _ := downloadFixture(t, nil)
	for _, profile := range []string{"enabled", "no-web", "read-only", "no-files", "lease-incomplete"} {
		t.Run(profile, func(t *testing.T) {
			input := h.store.input
			switch profile {
			case "no-web":
				policy := runtimecontract.DefaultRuntimeEnvironmentPolicyWithoutDigests()
				policy.ManagedWorkspace = true
				var err error
				input.EnvironmentPolicy, err = runtimecontract.NormalizeRuntimeEnvironmentPolicy(policy)
				if err != nil {
					t.Fatal(err)
				}
			case "read-only":
				input.WorkspaceAccess = "read-only"
			case "no-files":
				input.Capabilities = nil
			case "lease-incomplete":
				input.LeaseFence = ""
			}
			writable := profile == "enabled" || profile == "no-web"
			found, download := false, false
			for _, tool := range Tools(input) {
				schema := tool["inputSchema"].(map[string]any)["properties"].(map[string]any)
				switch tool["name"] {
				case runtimecontract.WorkspaceToolDownload:
					download = true
					if len(schema) != 2 || schema["url"] == nil || schema["path"] == nil {
						t.Fatal("unexpected download selectors")
					}
				case runtimecontract.WorkspaceToolWrite:
					found = true
					if schema["source_url"] != nil || schema["text"] == nil || schema["source_path"] == nil {
						t.Fatal("unexpected write selectors")
					}
				}
			}
			if writable != found || download != (profile == "enabled") {
				t.Fatal("workspace tool availability mismatch")
			}
		})
	}
}

// TestPublicDownloadModes checks a fresh extensionless download after a failed transfer,
// without implicitly granting integration calls or process execution.
// TestPublicDownloadModes проверяет загрузку без расширения после сбоя передачи,
// исключая неявное предоставление доступа к интеграциям или запуску программ.
func TestPublicDownloadModes(t *testing.T) {
	for _, mode := range []string{runtimecontract.RuntimeWebAccessAllowlistFull, runtimecontract.RuntimeWebAccessAllowlistReadOnly, runtimecontract.RuntimeWebAccessFullPublic} {
		t.Run(mode, func(t *testing.T) {
			data := []byte{0, 255, 1, 7}
			h, _ := downloadFixture(t, data)
			input := &h.store.input
			policy := runtimecontract.DefaultRuntimeEnvironmentPolicyWithoutDigests()
			policy.ManagedWorkspace = true
			policy.Network.WebAccess = input.EnvironmentPolicy.Network.WebAccess
			policy.Network.WebAccess.Mode = mode
			raw := "https://example.com/image?q=NEVER"
			if mode == runtimecontract.RuntimeWebAccessFullPublic {
				policy.Network.WebAccess.Rules = []runtimecontract.RuntimeWebAccessRule{}
				raw = "http://arbitrary.example.org/file"
			}
			var err error
			input.EnvironmentPolicy, err = runtimecontract.NormalizeRuntimeEnvironmentPolicy(policy)
			if err != nil {
				t.Fatal(err)
			}
			if slices.Contains(runtimecontract.RuntimeMCPToolNames(*input), "invoke_integration") || !slices.Contains(runtimecontract.RuntimeWorkspaceToolNames(*input), runtimecontract.WorkspaceToolDownload) {
				t.Fatal("incorrect network or integration scope")
			}
			input.WorkspacePolicy, err = runtimecontract.RuntimeWorkspacePolicyWithLimits(&runtimecontract.RuntimeWorkspaceLimits{MaxBytes: int64(len(data)), MaxFiles: 10})
			if err != nil {
				t.Fatal(err)
			}

			attempts := 0
			h.openWebFile = func(_ context.Context, _ runtimecontract.RunnerInput, url string, _ ...string) (filetransfer.WebFile, error) {
				attempts++
				if url != raw {
					t.Fatal("unexpected target")
				}
				if attempts == 1 {
					return filetransfer.WebFile{}, io.ErrUnexpectedEOF
				}
				sum := sha256.Sum256(data)
				return filetransfer.WebFile{Body: io.NopCloser(bytes.NewReader(data)), Digest: func() string { return hex.EncodeToString(sum[:]) }}, nil
			}
			args := json.RawMessage(`{"path":"work/binary","url":"` + raw + `"}`)
			if _, err := h.call(t.Context(), "workspace-failed-download", runtimecontract.WorkspaceToolDownload, args); err == nil || attempts != 1 {
				t.Fatal("failed download retried or accepted")
			}
			dst := filepath.Join(h.store.root, "work/binary")
			if _, err := os.Stat(dst); !os.IsNotExist(err) {
				t.Fatal("partial file visible")
			}
			if _, err := h.call(t.Context(), "workspace-explicit-retry", runtimecontract.WorkspaceToolDownload, args); err != nil || attempts != 2 {
				t.Fatal("fresh download failed", err)
			}
			got, err := os.ReadFile(dst)
			if err != nil || !bytes.Equal(got, data) {
				t.Fatal("extensionless file changed")
			}
		})
	}
}

// TestWorkspaceLargeWebDownload verifies that a streamed response without a declared length
// can fill the configured quota exactly and that one additional byte leaves no visible file.
// TestWorkspaceLargeWebDownload проверяет загрузку потока неизвестного размера до самой квоты
// и отсутствие частичного файла при превышении квоты на один байт.
func TestWorkspaceLargeWebDownload(t *testing.T) {
	data := bytes.Repeat([]byte{0, 255, 17, 127}, (4<<20)+1)
	args := json.RawMessage(`{"path":"work/binary","url":"https://example.com/image?q=NEVER"}`)
	for _, over := range []bool{false, true} {
		h, _ := downloadFixture(t, data)
		limit := int64(len(data))
		if over {
			limit--
		}
		policy, err := runtimecontract.RuntimeWorkspacePolicyWithLimits(&runtimecontract.RuntimeWorkspaceLimits{MaxBytes: limit, MaxFiles: 10})
		if err != nil {
			t.Fatal(err)
		}
		h.store.input.WorkspacePolicy = policy
		result, err := h.call(t.Context(), "workspace-large-download", runtimecontract.WorkspaceToolDownload, args)
		work := filepath.Join(h.store.root, "work")
		if over {
			if err == nil || result != nil {
				t.Fatal("oversized download accepted")
			}
			if entries, err := os.ReadDir(work); err != nil || len(entries) != 0 {
				t.Fatal("incomplete download was not discarded", err)
			}
			continue
		}
		sum := sha256.Sum256(data)
		if err != nil || result.(map[string]any)["sha256"] != hex.EncodeToString(sum[:]) {
			t.Fatal("large download failed", err)
		}
		got, err := os.ReadFile(filepath.Join(work, "binary"))
		if err != nil || !bytes.Equal(got, data) {
			t.Fatal("large binary file changed", err)
		}
	}
}

// TestWorkspaceDownloadAndIntegrationsAreIndependent verifies both directions of catalog isolation.
// TestWorkspaceDownloadAndIntegrationsAreIndependent проверяет независимость допусков в обоих каталогах.
func TestWorkspaceDownloadAndIntegrationsAreIndependent(t *testing.T) {
	h, _ := downloadFixture(t, nil)
	input := h.store.input
	policy := runtimecontract.DefaultRuntimeEnvironmentPolicyWithoutDigests()
	policy.ManagedWorkspace = true
	var err error
	input.EnvironmentPolicy, err = runtimecontract.NormalizeRuntimeEnvironmentPolicy(policy)
	if err != nil {
		t.Fatal(err)
	}
	input.IntegrationGrants = []runtimecontract.RunnerIntegrationGrant{{Ref: "fixture", Operation: "search", CapabilityKey: "search", Risk: "READ"}}
	for _, network := range []bool{false, true} {
		if network {
			input.EnvironmentPolicy = h.store.input.EnvironmentPolicy
		}
		for _, integration := range []bool{true, false} {
			test := input
			if !integration {
				test.IntegrationGrants = nil
			}
			primary := runtimecontract.RuntimeMCPToolNames(test)
			local := runtimecontract.RuntimeWorkspaceToolNames(test)
			if slices.Contains(primary, "invoke_integration") != integration || slices.Contains(primary, runtimecontract.PublicWebReadTool) != network || slices.Contains(local, runtimecontract.WorkspaceToolDownload) != network {
				t.Fatal("web and integration tool scopes diverged")
			}
		}
	}
}
