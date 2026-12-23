package integration

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
)

// crawlCapability reproduces the closed read binding and output field from the imported package without a live connection.
// crawlCapability воспроизводит закрытую привязку чтения и поле результата импортируемого пакета без живого подключения.
func crawlCapability() integrationpackage.Capability {
	return integrationpackage.Capability{
		Operation: integrationpackage.CrawlReadOperation, Risk: "READ", ApprovalPolicy: "NONE",
		Execution:    integrationpackage.Execution{TimeoutSeconds: 20, MaxAttempts: 2},
		OpenAPI:      &integrationpackage.OpenAPIHTTP{OperationID: "crawlRead", Method: "GET", Path: "/md", ServerOrigin: integrationpackage.Crawl4AIOrigin, AuthScheme: "BEARER"},
		OutputFields: []integrationpackage.Field{{Key: "body_json", Type: "STRING", Format: "PLAIN", Required: true, MaximumLength: 32768}},
	}
}

// TestCrawlReadProjection preserves fifty maximum-length URLs through schema validation and enforces the raw and escaped limits.
// TestCrawlReadProjection сохраняет пятьдесят предельных адресов при проверке схемы и ограничивает исходный и экранированный ответы.
func TestCrawlReadProjection(t *testing.T) {
	c := crawlCapability()
	request := Request{Operation: c.Operation, EffectKey: "eff_read", InputDigest: strings.Repeat("a", 64)}
	images := make([]map[string]string, 50)
	for i := range images {
		image := fmt.Sprintf("https://cdn.example.org/%02d/", i)
		images[i] = map[string]string{"url": image + strings.Repeat("a/", 143) + "abc.jpg"}
	}
	body, _ := json.Marshal(map[string]any{"images": images, "images_truncated": true, "markdown": ""})
	if len(body) <= maximumHTTPSJSONBodyBytes {
		t.Fatal("fixture no longer crosses generic limit")
	}
	body = []byte(strings.Replace(string(body), `"markdown":""`, `"markdown":"`+strings.Repeat("x", (20<<10)-len(body))+`"`, 1))
	result, err := projectOpenAPIResponse(request, c, body)
	result, err = validateExecutionResult(c, request, result, err)
	var envelope map[string]string
	if err != nil || json.Unmarshal([]byte(result.Summary), &envelope) != nil || envelope["body_json"] != string(body) {
		t.Fatalf("read projection lost response: %v", err)
	}
	escaped := []byte(`{"markdown":"` + strings.Repeat("<", 4000) + `"}`)
	for _, excess := range [][]byte{append(body, ' '), escaped} {
		if _, err := projectOpenAPIResponse(request, c, excess); err == nil {
			t.Fatal("oversized read accepted")
		}
	}
	c.OpenAPI.ServerOrigin = "https://other.example.org"
	if _, err := projectOpenAPIResponse(request, c, body); err == nil {
		t.Fatal("foreign origin got reader budget")
	}
}

// TestCrawlReadFailures checks the authenticated provider transport, rejecting extra fields and non-reader failure claims.
// TestCrawlReadFailures проверяет транспорт с авторизацией, отклоняя лишние поля и чужие заявления об ошибках чтения.
func TestCrawlReadFailures(t *testing.T) {
	adapter := testAdapter(t)
	call := providerCall{BaseURL: integrationpackage.Crawl4AIOrigin, Path: "/md", Method: http.MethodGet, AuthScheme: "BEARER", Credential: testCredential(t, adapter, "fixture-reader"), Capability: crawlCapability()}
	var body string
	call.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer fixture-reader" {
			t.Fatal("missing bearer")
		}
		return &http.Response{StatusCode: 422, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	for _, reason := range []string{"TIMEOUT", "DNS", "HTTP_STATUS", "REDIRECT", "POLICY", "MIME", "LIMIT", "EMPTY", "ENCODING", "TRANSPORT", "CONVERSION"} {
		body = `{"error":"CRAWL_` + reason + `"}`
		result, err := adapter.callProviderResponse(t.Context(), call)
		if ok, code := Outcome(err); ok || result != nil || code != "CRAWL_"+reason {
			t.Fatalf("unexpected failure for %s: %v", reason, err)
		}
	}
	for _, invalid := range []string{`{"error":"CRAWL_LIMIT","url":"PRIVATE"}`, `{"error":"CRAWL_LIMIT","error":"CRAWL_DNS"}`, `{"error":"CRAWL_OTHER"}`} {
		body = invalid
		_, err := adapter.callProviderResponse(t.Context(), call)
		if ok, code := Outcome(err); ok || code != "INTEGRATION_REQUEST_REJECTED" {
			t.Fatalf("invalid reader failure: %v", err)
		}
	}
	call.Capability.Operation = "openapi.op.2297b043a784ec57"
	body = `{"error":"CRAWL_LIMIT"}`
	_, err := adapter.callProviderResponse(t.Context(), call)
	if _, code := Outcome(err); code == "CRAWL_LIMIT" {
		t.Fatal("reader failure crossed operation boundary")
	}
}
