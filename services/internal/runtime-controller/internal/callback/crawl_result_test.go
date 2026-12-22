package callback

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestCrawlToolResult delivers the bounded owner summary and reader failure to both MCP formats without putting image lists into the receipt.
// TestCrawlToolResult передаёт ограниченный результат владельца и отказ чтения в обе формы MCP без списка изображений в квитанции.
func TestCrawlToolResult(t *testing.T) {
	for _, state := range []string{"SUCCEEDED", "FAILED"} {
		t.Run(state, func(t *testing.T) {
			client, server, input := newIntegrationErrorFixture()
			client.invocation = "inv_fixture"
			grant := &input.IntegrationGrants[0]
			grant.DefinitionKey = "openapi-mcp"
			grant.DefinitionVersion = "1.2.0"
			grant.DefinitionDigest = "be4c826242c564ec535f4ee228202e8dae1a3f101514d98e513139394d32c61b"
			grant.Risk, grant.ApprovalPolicy = "READ", "NONE"
			grant.CapabilityKey = "op.52f7ff1b17fb2b34"
			grant.Operation = "openapi." + grant.CapabilityKey
			if !runtimecontract.SearchActivityGrant(*grant) {
				t.Fatal("reader grant is unknown")
			}
			response := &cp.GetIntegrationInvocationResponse{State: state}
			if state == "SUCCEEDED" {
				images := make([]map[string]string, 50)
				for i := range images {
					images[i] = map[string]string{"url": fmt.Sprintf("https://cdn.example.org/%s%02d.jpg", strings.Repeat("a/", 145), i)}
				}
				body, _ := json.Marshal(map[string]any{"images": images, "images_truncated": true, "markdown": "Fixture"})
				summary, _ := json.Marshal(map[string]string{"body_json": string(body)})
				if len(body) <= 16<<10 || len(body) > 20<<10 {
					t.Fatal("reader fixture is outside the expected size range")
				}
				response.ResultSummary = string(summary)
			} else {
				response.SafeErrorCode = "CRAWL_POLICY"
			}
			client.admissionResponse = response
			args := map[string]any{"grant_ref": grant.Ref, "input": map[string]any{"query": map[string]any{"url": "https://example.org/article", "f": "raw", "follow": "safe"}}}
			params, _ := json.Marshal(map[string]any{"name": "invoke_integration", "arguments": args})
			writer := httptest.NewRecorder()
			server.callTool(writer, httptest.NewRequest("POST", "/", nil), mcpRequest{ID: json.RawMessage(`"read"`), Params: params}, input)
			var wire struct {
				Result struct {
					Structured map[string]any `json:"structuredContent"`
					Content    []struct {
						Text string `json:"text"`
					} `json:"content"`
				} `json:"result"`
			}
			var plain map[string]any
			if json.Unmarshal(writer.Body.Bytes(), &wire) != nil || len(wire.Result.Content) != 1 || json.Unmarshal([]byte(wire.Result.Content[0].Text), &plain) != nil {
				t.Fatal("reader result missing")
			}
			for _, result := range []map[string]any{wire.Result.Structured, plain} {
				if result["ok"] != (state == "SUCCEEDED") || state == "SUCCEEDED" && result["result"] != response.ResultSummary || state == "FAILED" && result["error_code"] != "CRAWL_POLICY" {
					t.Fatal("incomplete reader response")
				}
			}
			if client.projection == nil || strings.Contains(client.projection.GetSafeResult(), "cdn.example.org") {
				t.Fatal("malformed reader receipt")
			}
		})
	}
}
