package codex

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestWorkspaceInputVerificationOnly accepts a digest receipt for both large and small files, never an inline payload.
// TestWorkspaceInputVerificationOnly требует только квитанцию для больших и малых файлов и отклоняет выдачу тела.
func TestWorkspaceInputVerificationOnly(t *testing.T) {
	input := openCodeInputFixture()
	input.LeaseRef = "lease_fixture123"
	input.AttachmentSetRef = "set_input123"
	token := strings.Repeat("a", 64)
	digest := "sha256:" + strings.Repeat("d", 64)
	for _, tc := range []struct {
		status int
		size   int64
		digest string
		ok     bool
	}{
		{204, 35, digest, true}, {204, 23 << 20, digest, true}, {204, 45, "bad", false}, {200, 35, digest, false}, {403, 35, digest, false},
	} {
		input.InputArtifacts = []runtimecontract.RunnerInputArtifact{{Scope: runtimecontract.AttachmentScopeInput, AttachmentSetRef: input.AttachmentSetRef, Ref: "art_sample000", SizeBytes: tc.size, Digest: digest, FileName: "input.xls"}}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || r.URL.Path != "/v1/executions/lease_fixture123/artifacts/art_sample000" || r.Header.Get("Authorization") != "Bearer "+token {
				t.Error("unexpected verification request")
			}
			w.Header().Set("X-Kodex-Artifact-Digest", tc.digest)
			w.WriteHeader(tc.status)
		}))
		err := verifyWorkspaceInputs(t.Context(), input, srv.URL+"/mcp", token)
		srv.Close()
		if (err == nil) != tc.ok {
			t.Fatalf("invalid verification for %d bytes and status %d: %v", tc.size, tc.status, err)
		}
	}
}

// TestInputGuidanceMatchesAuthority checks tool availability separately from provider image support.
// TestInputGuidanceMatchesAuthority сверяет доступность инструментов отдельно от поддержки изображений моделью.
func TestInputGuidanceMatchesAuthority(t *testing.T) {
	input := openCodeInputFixture()
	input.AttachmentSetRef = "set_input123"
	input.ModelProvider.Models[0].ImageInput = true
	config, err := OpenCodeConfiguration(input, "http://127.0.0.1:12345/mcp")
	if err != nil || !bytes.Contains(config, []byte(`"input":["text","image"]`)) {
		t.Fatal("missing model image capability", err)
	}
	if guidance := workspaceInputGuidance(input); strings.Contains(guidance, "workspace command") || !strings.Contains(guidance, "FILES") {
		t.Fatal("unbound files advertised workspace execution")
	}
	input.AttachmentSetRef = ""
	if workspaceInputGuidance(input) != "" {
		t.Fatal("input guidance without attachments")
	}
}
