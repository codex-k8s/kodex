package callback

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/repositorybundle/gittransfer"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/filetransfer"
)

// TestGitPartCallback checks a full part in both directions over the real TLS callback transport.
// TestGitPartCallback проверяет полную часть в обе стороны через настоящий TLS-транспорт обратных вызовов.
func TestGitPartCallback(t *testing.T) {
	input := validWarmTurnFixture()
	body := bytes.Repeat([]byte{199}, gittransfer.PartSize)
	digest := gittransfer.Digest(body)
	ref := "gitb_" + digest
	part := gittransfer.Part{Total: gittransfer.PartSize, Digest: digest, Checksum: digest, Content: body}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in gittransfer.Request
		if r.Method != "POST" || r.URL.Path != "/v1/executions/"+input.LeaseRef+"/git-transfer" || r.Header.Get("Authorization") != "Bearer synthetic-ticket" || r.Header.Get("X-Kodex-Callback-Method") != "git-transfer" || json.NewDecoder(r.Body).Decode(&in) != nil {
			t.Error("wrong private Git callback")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if in.Part != nil {
			if !in.Part.Valid() || in.Grant != "grt_fixture" || in.Target != digest {
				t.Error("wrong staged bytes")
			}
			_ = json.NewEncoder(w).Encode(gittransfer.Response{Next: gittransfer.PartSize, Ref: ref})
		} else {
			if in.Ref != ref || in.Invocation != "inv_fixture" {
				t.Error("wrong locator")
			}
			_ = json.NewEncoder(w).Encode(gittransfer.Response{Part: &part})
		}
	}))
	defer server.Close()
	base, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := &Client{base: base, http: server.Client(), files: filetransfer.NewClient(server.Client().Transport.(*http.Transport)), token: "synthetic-ticket"}
	defer client.Close()
	transfer := client.GitTransfer(input)
	_, locator, err := gittransfer.Export(t.Context(), body, gittransfer.Request{Grant: "grt_fixture", Target: digest}, transfer)
	if err != nil || locator != ref {
		t.Fatal("stage", err)
	}
	read, err := gittransfer.Import(t.Context(), "", gittransfer.Request{Ref: ref, Invocation: "inv_fixture"}, transfer)
	if err != nil || !bytes.Equal(body, read) {
		t.Fatal("read", err)
	}
}
