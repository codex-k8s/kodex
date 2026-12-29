package providercredential

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestLocalCatalogProjection checks provider-owned capabilities, missing fields and untrusted responses.
// TestLocalCatalogProjection проверяет сведения провайдера, отсутствие полей и недоверенные ответы.
func TestLocalCatalogProjection(t *testing.T) {
	key := []byte("fixture-secret")
	models, ok := localCatalogModels([]byte(`{"data":[{"id":"qwen/office","context_length":40960,"top_provider":{"max_completion_tokens":2048},"architecture":{"input_modalities":["text","image"],"output_modalities":["text"]}},{"id":"plain"},{"id":"other","context_window_tokens":32768,"maximum_output_tokens":4000,"output_modalities":["audio"]}]}`), key)
	if !ok || len(models) != 3 || *models[0].ContextWindowTokens != 40960 || *models[0].MaximumOutputTokens != 2048 || !slices.Equal(models[0].InputModalities, []string{"text", "image"}) || models[1].ContextWindowTokens != nil || models[1].OutputModalities != nil || *models[2].ContextWindowTokens != 32768 || *models[2].MaximumOutputTokens != 4000 || models[2].OutputModalities[0] != "audio" {
		t.Fatal("provider capabilities changed")
	}
	for _, reject := range []string{
		`{"data":[]}`, `{"data":[{"id":"a"},{"id":"a"}]}`, `{"data":[{"id":"a"}],"has_more":true}`, `{"data":[{"id":"a","input_modalities":["url"]}]}`, `{"data":[{"id":"a","context_length":999999999}]}`, `{"data":[{"id":"a","output_modalities":["image","image"]}]}`, `{"data":[{"id":"fixture\u002dsecret"}]}`, `{"data":[{"id":"a","context_length":16,"max_output_tokens":17}]}`,
	} {
		if _, ok := localCatalogModels([]byte(reject), key); ok {
			t.Error("untrusted catalog accepted")
		}
	}
}

// TestLocalGatewayModelDiscovery checks the exact TLS alias for listing and model probes.
// TestLocalGatewayModelDiscovery проверяет точный адрес TLS при чтении каталога и проверке модели.
func TestLocalGatewayModelDiscovery(t *testing.T) {
	c := gatewayCatalogFixture()
	c.ProviderID = "local"
	c.API = runtimecontract.ModelAPIChatCompletions
	c.RouteKind = "DIRECT"
	c.Models = []runtimecontract.ModelProviderModel{}
	c.BaseURL = "http://192.168.10.50:8080/api/v1"
	c.AddressCIDRs = []string{"192.168.10.50/32"}
	catalog := gatewayProviderCatalogFixture(gatewayCatalogFixture(), c)
	s := &Service{}
	if err := s.ConfigureModelProviderCatalog(catalog); err != nil {
		t.Fatal(err)
	}
	key, err := runtimecontract.EncodeGatewayProviderAuthentication(c.DefinitionKey(), []byte("synthetic-gateway-key"))
	if err != nil {
		t.Fatal(err)
	}
	httpClient := s.gatewayHTTP[c.DefinitionKey()].(*http.Client)
	transport := httpClient.Transport.(*http.Transport)
	proxy, err := transport.Proxy(nil)
	if err != nil || proxy.Port() != "8089" || transport.TLSClientConfig.RootCAs == nil || transport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("catalog proxy settings changed")
	}
	s.gatewayHTTP[c.DefinitionKey()] = catalogHTTPFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.URL.String() != c.ProxyBaseURL()+"/models" || r.Header.Get("Authorization") != "Bearer synthetic-gateway-key" {
			t.Error("catalog route or credential changed")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"llama","context_length":16000}]}`))}, nil
	})
	result, err := s.observeGatewayCatalog(t.Context(), c.DefinitionKey(), key)
	if err != nil || len(result.Models) != 1 || *result.Models[0].ContextWindowTokens != 16000 {
		t.Fatal("listing failed")
	}
	m, ok := c.Model("llama")
	target, _, err := modelProbeInput(c, m)
	if !ok || err != nil || target != c.ProxyBaseURL()+"/chat/completions" {
		t.Fatal("manual probe and listing used different routes")
	}
}

// TestLocalNativeModelList checks the native list shape separately from the OpenAI transport.
// TestLocalNativeModelList проверяет родную форму выдачи отдельно от формата OpenAI.
func TestLocalNativeModelList(t *testing.T) {
	key := []byte("fixture-secret")
	models, ok := localCatalogModels([]byte(`{"models":[
        {"type":"embedding","key":"vector"},
        {"type":"llm","key":"local/vision","max_context_length":32768,"capabilities":{"vision":true},
         "loaded_instances":[{"id":"instance-1","config":{"context_length":4096}}]},
        {"type":"llm","key":"local/plain"},
        {"type":"decision","key":"router"}
    ]}`), key)
	if !ok || len(models) != 2 || models[0].ID != "local/vision" || models[0].ContextWindowTokens == nil ||
		*models[0].ContextWindowTokens != 32768 || !slices.Equal(models[0].InputModalities, []string{"image"}) ||
		models[0].MaximumOutputTokens != nil || models[1].ContextWindowTokens != nil || len(models[1].InputModalities) != 0 {
		t.Fatal("native model metadata changed")
	}
	for _, body := range []string{
		`{"data":[{"id":"a"}],"models":[{"type":"llm","key":"b"}]}`,
		`{"models":[{"type":"llm","key":"fixture\u002dsecret"}]}`,
		`{"models":[{"type":"llm","key":"a","max_context_length":-1}]}`,
		`{"models":[{"type":"embedding","key":"vector"}]}`,
	} {
		if _, ok := localCatalogModels([]byte(body), key); ok {
			t.Fatal("ambiguous or invalid model list was accepted")
		}
	}
}

// TestLlamaDualCatalog checks both projections of one llama-server response and the live slot size.
// TestLlamaDualCatalog проверяет две проекции одного ответа llama-server и рабочий размер контекста.
func TestLlamaDualCatalog(t *testing.T) {
	key := []byte("fixture-secret")
	const body = `{
	  "models":[{"name":"office","model":"office","type":"model","capabilities":["completion","multimodal"]}],
	  "object":"list",
	  "data":[{"id":"office","object":"model","owned_by":"llamacpp","meta":{"n_ctx":8192,"n_ctx_train":131072},
		"architecture":{"input_modalities":["text","image"],"output_modalities":["text"]}}]
	}`
	models, ok := localCatalogModels([]byte(body), key)
	if !ok || len(models) != 1 || models[0].ID != "office" || models[0].ContextWindowTokens == nil ||
		*models[0].ContextWindowTokens != 8192 || models[0].MaximumOutputTokens != nil ||
		!slices.Equal(models[0].InputModalities, []string{"text", "image"}) {
		t.Fatal("expected a single model with the configured slot size")
	}
	for _, changed := range []string{
		strings.Replace(body, `"model":"office"`, `"model":"other"`, 1),
		strings.Replace(body, `"name":"office"`, `"name":"other"`, 1),
		strings.Replace(body, `"type":"model"`, `"type":"llm"`, 1),
		strings.Replace(body, `"models":[`, `"models":[{},`, 1),
		strings.Replace(body, `"n_ctx":8192`, `"n_ctx":-1`, 1),
	} {
		if _, ok := localCatalogModels([]byte(changed), key); ok {
			t.Fatal("accepted inconsistent projections or invalid context")
		}
	}
}
