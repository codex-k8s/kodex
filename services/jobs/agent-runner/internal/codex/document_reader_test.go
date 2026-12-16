package codex

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"
)

// TestDocumentImageProfile checks the exact endpoint and model, and rejects a binary type mismatch
// before handling the payload. This gate has no network access.
// TestDocumentImageProfile проверяет точный адрес и модель и отклоняет подмену типа до обработки
// байтов. На этом этапе сеть не используется.
func TestDocumentImageProfile(t *testing.T) {
	input := openCodeInputFixture()
	input.Model = "glm-5.3-flash"
	input.ModelProvider.Models[0].ID = input.Model
	input.ModelProvider.ProviderID = "zai-coding-plan"
	if supportsImageInput(input) {
		t.Fatal("untrusted alias enabled images")
	}
	input.ModelProvider.BaseURL = "https://api.z.ai/api/coding/paas/v4"
	config, err := OpenCodeConfiguration(input, "http://127.0.0.1:12345/mcp")
	if err != nil || !supportsImageInput(input) || !bytes.Contains(config, []byte(`"input":["text","image"]`)) {
		t.Fatal("missing image capability", err)
	}
	input.Model = "glm-5.3"
	if supportsImageInput(input) {
		t.Fatal("text profile enabled images")
	}
	var raw bytes.Buffer
	if err := png.Encode(&raw, image.NewGray(image.Rect(0, 0, 9, 10))); err != nil {
		t.Fatal(err)
	}
	if files, err := materializeDocument(t.Context(), "скан.png", "image/png", raw.Bytes(), true); err != nil || len(files) != 1 {
		t.Fatal("valid image rejected")
	}
	if _, err := materializeDocument(t.Context(), "scan.pdf", "application/pdf", raw.Bytes(), true); err == nil {
		t.Fatal("mislabeled binary accepted")
	}
}

// TestDocumentSandboxDoesNotMountRuntime ensures files and secrets never enter the parser environment.
// TestDocumentSandboxDoesNotMountRuntime проверяет отсутствие рабочих томов и секретов в окружении обработчика.
func TestDocumentSandboxDoesNotMountRuntime(t *testing.T) {
	t.Setenv("UNRELATED_PRIVATE_KEY", "should-not-leak")
	c := documentCommand(t.Context(), ".pdf", false)
	args := strings.Join(c.Args, " ")
	if c.Path != "/usr/bin/bwrap" || c.Dir != "/" || len(c.Env) != 1 || !strings.Contains(args, "--unshare-all --unshare-user --die-with-parent --new-session --clearenv") || strings.Contains(args, "/proc") || strings.Contains(args, "--disable-userns") || strings.Contains(args, "/workspace") || strings.Contains(args, "/run/secrets") || strings.Contains(args, "should-not-leak") {
		t.Fatal("unexpected parser isolation")
	}
}
