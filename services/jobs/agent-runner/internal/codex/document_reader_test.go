package codex

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"
)

// TestDocumentImageProfile checks opt-in by exact model in the assigned profile and mismatched input.
// TestDocumentImageProfile проверяет допуск точной модели из назначенного профиля и подмену типа.
func TestDocumentImageProfile(t *testing.T) {
	input := openCodeInputFixture()
	if supportsImageInput(input) {
		t.Fatal("missing image capability was accepted")
	}
	input.ModelProvider.Models[0].ImageInput = true
	config, err := OpenCodeConfiguration(input, "http://127.0.0.1:12345/mcp")
	if err != nil || !supportsImageInput(input) || !bytes.Contains(config, []byte(`"input":["text","image"]`)) {
		t.Fatal("missing image capability", err)
	}
	input.Model = "another-model"
	if supportsImageInput(input) {
		t.Fatal("image capability leaked to another model")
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
