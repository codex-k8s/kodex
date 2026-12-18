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
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/filetransfer"
)

// imageFixture enables a single synthetic GET origin and supplies a controller stream without networking.
// imageFixture разрешает один тестовый источник GET и подставляет поток контроллера без обращения к сети.
func imageFixture(t *testing.T, data []byte, media string) (*Handler, *[]runtimecontract.NativeToolCall) {
	t.Helper()
	h, calls := handlerFixture(t)
	policy := runtimecontract.DefaultRuntimeEnvironmentPolicyWithoutDigests()
	policy.ManagedWorkspace = true
	policy.Network.WebAccess = runtimecontract.RuntimeWebAccess{Mode: runtimecontract.RuntimeWebAccessAllowlistReadOnly, Rules: []runtimecontract.RuntimeWebAccessRule{
		{DomainPattern: "example.com", Protocol: "HTTPS", Port: 443, HTTPMethods: []string{"GET"}},
	}}
	var err error
	h.store.input.EnvironmentPolicy, err = runtimecontract.NormalizeRuntimeEnvironmentPolicy(policy)
	if err != nil || !runtimecontract.RuntimeWebImageAvailable(h.store.input) {
		t.Fatal("web image fixture unavailable", err)
	}
	h.openImage = func(_ context.Context, input runtimecontract.RunnerInput, raw string) (filetransfer.WebImage, error) {
		if raw != "https://example.com/image?q=NEVER" || input.InputDigest != h.store.input.InputDigest {
			t.Fatal("unexpected target or input")
		}
		sum := sha256.Sum256(data)
		return filetransfer.WebImage{Body: io.NopCloser(bytes.NewReader(data)), Size: int64(len(data)), MediaType: media, Digest: hex.EncodeToString(sum[:])}, nil
	}
	return h, calls
}

// TestWorkspaceWebImageToOutbox checks signature detection, exact original bytes through the
// existing publication path and a redacted activity record for each supported media type.
// TestWorkspaceWebImageToOutbox проверяет сигнатуры, точное копирование исходных байтов
// в каталог публикации и безопасную запись действия для всех поддерживаемых форматов.
func TestWorkspaceWebImageToOutbox(t *testing.T) {
	for _, test := range []struct{ ext, media, prefix string }{
		{"jpg", "image/jpeg", "\xff\xd8\xff"}, {"png", "image/png", "\x89PNG\r\n\x1a\n"},
		{"gif", "image/gif", "GIF89a"}, {"webp", "image/webp", "RIFF\x00\x00\x00\x00WEBPVP8 "},
	} {
		t.Run(test.ext, func(t *testing.T) {
			content := append([]byte(test.prefix), bytes.Repeat([]byte("NEVER"), 200000)...)
			if test.ext == "jpg" {
				content = append(content, make([]byte, runtimecontract.MaxWebImageBytes-len(content))...)
			}
			h, calls := imageFixture(t, content, test.media)
			name := "product." + test.ext
			args := json.RawMessage(`{"path":"work/products/` + name + `","source_url":"https://example.com/image?q=NEVER","expected_sha256":"ABSENT"}`)
			ctx := t.Context()
			got, err := h.call(ctx, "workspace-image-import", runtimecontract.WorkspaceToolWrite, args)
			sum := sha256.Sum256(content)
			if err != nil || got.(map[string]any)["sha256"] != hex.EncodeToString(sum[:]) {
				t.Fatal("image write failed", err)
			}
			if _, err := h.call(ctx, "workspace-image-duplicate", runtimecontract.WorkspaceToolWrite, args); err == nil {
				t.Fatal("replaced existing image")
			}
			result, err := h.call(ctx, "workspace-image-publish", runtimecontract.WorkspaceToolWrite, json.RawMessage(`{"path":"outbox/`+name+`","source_path":"work/products/`+name+`","expected_sha256":"ABSENT","explanation":"Product photo"}`))
			if err != nil || result.(map[string]any)["status"] != "STAGED" {
				t.Fatal("image staging failed", err)
			}
			for _, relative := range []string{"work/products/", ".kodex/outbox/"} {
				data, err := os.ReadFile(filepath.Join(h.store.root, relative, name))
				if err != nil || !bytes.Equal(data, content) {
					t.Fatal("image bytes changed", err)
				}
			}
			raw, err := json.Marshal([]any{got, result, calls})
			if err != nil || bytes.Contains(raw, []byte("NEVER")) || bytes.Contains(raw, []byte("example.com")) || len(raw) > 10000 {
				t.Fatal("web request or image escaped in receipt")
			}
		})
	}
}

// TestWorkspaceWebImageRestrictions rejects malformed selectors and disabled profiles before fetching anything.
// TestWorkspaceWebImageRestrictions исключает некорректные пути и отключённые профили до обращения к источнику.
func TestWorkspaceWebImageRestrictions(t *testing.T) {
	const request = `{"path":"work/x.jpg","source_url":"https://example.com/image?q=NEVER","expected_sha256":"ABSENT"}`
	for _, bad := range []string{"outbox/x.jpg", "work/../x.jpg", "work/.x.jpg", "work/.dir/x.jpg", "work/x.svg", "work/link/x.jpg", "unauthorized", "mixed", "explanation", "existing", "capability", "disabled", "digest", "read-only", "missing", "invalid URL", "wrong host"} {
		t.Run(bad, func(t *testing.T) {
			h, _ := imageFixture(t, nil, "image/jpeg")
			h.openImage = func(context.Context, runtimecontract.RunnerInput, string) (filetransfer.WebImage, error) {
				t.Fatal("unexpected controller call")
				return filetransfer.WebImage{}, errFiles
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
				h.openImage = nil
			case "unauthorized":
				h.owner = func(context.Context, string, string, map[string]any) (map[string]any, error) { return nil, errFiles }
			case "existing":
				if err := os.WriteFile(filepath.Join(h.store.root, "work/x.jpg"), []byte("unchanged"), 0600); err != nil {
					t.Fatal(err)
				}
			case "digest":
				raw = strings.Replace(raw, "ABSENT", strings.Repeat("a", 64), 1)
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
			if _, err := h.call(t.Context(), "workspace-image-invalid", runtimecontract.WorkspaceToolWrite, json.RawMessage(raw)); err == nil {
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

// TestWorkspaceWebImageRollback refuses partial, corrupted, cancelled and revoked writes, including
// a terminal activity failure after installation. No temporary file or external data remains.
// TestWorkspaceWebImageRollback отклоняет неполные и повреждённые записи, отмену и отзыв прав,
// включая отказ записи итогового действия. Временные файлы и внешнее содержимое не сохраняются.
func TestWorkspaceWebImageRollback(t *testing.T) {
	for _, failure := range []string{"digest", "short", "long", "size", "quota", "signature", "extension", "cancel", "publish", "after", "record", "denied"} {
		t.Run(failure, func(t *testing.T) {
			h, _ := imageFixture(t, append([]byte("GIF89a"), make([]byte, 1024)...), "image/gif")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			open, owner, record := h.openImage, h.owner, h.record
			if failure == "quota" {
				h.store.input.WorkspacePolicy.MaximumWritableBytes = 512
			}
			h.openImage = func(ctx context.Context, input runtimecontract.RunnerInput, target string) (filetransfer.WebImage, error) {
				image, err := open(ctx, input, target)
				switch failure {
				case "digest":
					image.Digest = strings.Repeat("1", 64)
				case "short":
					image.Size++
				case "long":
					image.Size--
				case "size":
					image.Size = runtimecontract.MaxWebImageBytes + 1
				case "extension":
					image.MediaType = "image/jpeg"
				case "signature":
					image.Body = io.NopCloser(strings.NewReader(strings.Repeat("x", int(image.Size))))
				case "cancel":
					cancel()
				case "denied":
					return filetransfer.WebImage{}, filetransfer.ErrImageDenied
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
			result, err := h.call(ctx, "workspace-image-failure", runtimecontract.WorkspaceToolWrite, json.RawMessage(`{"path":"work/x.gif","source_url":"https://example.com/image?q=NEVER","expected_sha256":"ABSENT"}`))
			if result != nil || err == nil || failure == "denied" && !errors.Is(err, filetransfer.ErrImageDenied) {
				t.Fatal("invalid download accepted", err)
			}
			entries, err := os.ReadDir(filepath.Join(h.store.root, "work"))
			if err != nil || len(entries) != 0 {
				t.Fatal("failed write retained files", err)
			}
		})
	}
}

// TestWorkspaceWebImageCatalog checks both discovery and schema when GET access is missing,
// while preserving ordinary local writes for the same managed workspace.
// TestWorkspaceWebImageCatalog проверяет объявление инструмента и схему при отсутствии
// допуска к GET. Обычная запись в ту же рабочую папку должна остаться доступной.
func TestWorkspaceWebImageCatalog(t *testing.T) {
	h, _ := imageFixture(t, nil, "image/jpeg")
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
			found := false
			for _, tool := range Tools(input) {
				if tool["name"] != runtimecontract.WorkspaceToolWrite {
					continue
				}
				found = true
				schema := tool["inputSchema"].(map[string]any)["properties"].(map[string]any)
				_, enabled := schema["source_url"]
				if enabled != (profile == "enabled") || strings.Contains(tool["description"].(string), "source_url") != enabled ||
					schema["text"] == nil || schema["source_path"] == nil {
					t.Fatal("workspace tool permits an unexpected source")
				}
			}
			if writable != found {
				t.Fatal("workspace write availability mismatch")
			}
		})
	}
}
