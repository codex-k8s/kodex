package runtimecontract_test

import (
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestLocalProviderPins verifies LAN admission, transport isolation and fail-closed model discovery.
// TestLocalProviderPins проверяет допуск в локальную сеть, изоляцию транспорта и ограничения каталога.
func TestLocalProviderPins(t *testing.T) {
	c := modelProviderFixture()
	c.RouteKind = "DIRECT"
	c.API = runtimecontract.ModelAPIChatCompletions
	c.Models = []runtimecontract.ModelProviderModel{}
	c.AddressCIDRs = []string{"192.168.10.50/32"}
	for _, host := range []string{"192.168.10.50", "llama.office.internal"} {
		c.BaseURL = "http://" + host + ":8080/api/v1"
		route, err := c.Route()
		if err != nil || c.ValidateRegistrationFields() != nil || route.Validate() != nil || !route.AllowsRequest(host, "/api/v1/models", "GET") || !route.AllowsRequest(host, "/api/v1/chat/completions", "POST") || route.AllowsRequest(host, "/models", "GET") || !strings.HasSuffix(c.ProxyBaseURL(), ".model.invalid/api/v1") {
			t.Fatal("local provider route rejected", err)
		}
		clone, err := c.Clone()
		if err != nil || clone.Models == nil || clone.ProxyBaseURL() != c.ProxyBaseURL() {
			t.Fatal("route drift on clone")
		}
		old := c.ProxyBaseURL()
		c.BaseURL = "http://" + host + ":8081/api/v1"
		if old == c.ProxyBaseURL() {
			t.Fatal("port changed without proxy identity change")
		}
	}
	for _, authority := range []string{"192.168.10.51:8000", "192.168.10.50:080", "localhost:8080", "192.168.10.50", "127.0.0.1:8080", "169.254.169.254:80", "8.8.8.8:8080", "example.local:65536", "kubernetes.default.svc:443", "kubernetes.default.svc.cluster.local:443", "metadata.google.internal:80", "x@llama.local:8080", "foo.local:0", "foo.local:8080/%2e", "foo.local:8080/..", "foo.local:8080#", "foo.local:8080?"} {
		c.BaseURL = "http://" + authority + "/v1"
		if c.Validate() == nil {
			t.Errorf("accepted authority %s", authority)
		}
	}
	c.BaseURL = "http://llama.office:8080/v1"
	for _, pin := range []string{"127.0.0.1/32", "169.254.169.254/32", "8.8.8.8/32", "10.0.0.0/8", "::1/128"} {
		c.AddressCIDRs = []string{pin}
		if c.Validate() == nil {
			t.Errorf("accepted pin %s", pin)
		}
	}
	c = modelProviderFixture()
	if c.ProxyBaseURL() != c.BaseURL {
		t.Fatal("HTTPS authority changed")
	}
	c.Models = []runtimecontract.ModelProviderModel{}
	if c.Validate() == nil {
		t.Fatal("unbounded HTTPS model list accepted")
	}
}

// TestLocalProviderReviewURL requires every stored LAN address to survive decoding in Control Center.
// TestLocalProviderReviewURL сверяет ограничения адреса с форматом чтения заявок в Control Center.
func TestLocalProviderReviewURL(t *testing.T) {
	label := strings.Repeat("a", 63)
	host := strings.Repeat(label+".", 3) + strings.Repeat("b", 61)
	base := "http://office.lan:8080/"
	longest := base + strings.Repeat("v", 512-len(base))
	for _, address := range []string{
		"http://" + host + ":65535", longest, "http://1.lan:1/Aa0.-~_/_/~/-",
	} {
		if !runtimecontract.IsLocalModelProviderURL(address) {
			t.Errorf("valid review URL rejected: %q", address)
		}
	}
	for _, address := range []string{
		"http://" + host + "a:80", "http://" + label + "a.lan:80", longest + "v",
		"http://office:80", "http://office.3lan:80", "http://office.1:80",
		base + "api+one/v1", base + "api:one/v1", base + ".internal", base + "v1/",
	} {
		if runtimecontract.IsLocalModelProviderURL(address) {
			t.Errorf("unsupported review URL accepted: %q", address)
		}
	}
}
