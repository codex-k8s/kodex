package runtimecontract_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// TestParseRuntimeWebReadURL verifies canonical origin, exact escapes, and rejection of unsafe URL representations.
// TestParseRuntimeWebReadURL проверяет канонический origin, точное экранирование и отклонение небезопасных представлений URL.
func TestParseRuntimeWebReadURL(t *testing.T) {
	target, err := runtimecontract.ParseRuntimeWebReadURL("HTTPS://ExAmPlE.COM:443/@scope%2fpackage?x=a%2Bb&n=1")
	if err != nil || target.String() != "https://example.com/@scope%2fpackage?x=a%2Bb&n=1" ||
		target.RequestURI() != "/@scope%2fpackage?x=a%2Bb&n=1" {
		t.Fatal("HTTPS target was not canonicalized with exact escaping")
	}
	target, err = runtimecontract.ParseRuntimeWebReadURL("https://example.com?")
	if err != nil || target.RequestURI() != "/?" {
		t.Fatal("root URI lost its explicit query delimiter")
	}
	for _, raw := range []string{
		"http://example.com", "//example.com", "https:example.com", "https://example.com:",
		"https://example.com:444", "https://example.com:0443", "https://example.com./",
		"https://example.com/#", "https://user@example.com", "https://user:pass@example.com",
		"https://localhost", "https://foo.local", "https://foo.localhost", "https://foo.svc.cluster.local",
		"https://host.home.arpa", "https://127.0.0.1", "https://[::1]", "https://127.1", "https://0x7f.0x0.0x0.0x1",
		"https://*.example.com", "https://example.com//network", "https://example.com/%2fnetwork",
		"https://example.com/p/%2e%2e/q", "https://example.com/%252f", "https://example.com/%0A", "https://example.com/%FF",
		"https://example.com/%5c", "https://example.com/?x=%2", "https://example.com/?x=%00",
		"https://example.com/?x=%5C", "https://example.com/?x=unescaped space",
		"https://example.com/" + strings.Repeat("x", 2048),
	} {
		if _, err := runtimecontract.ParseRuntimeWebReadURL(raw); err == nil {
			t.Error("unsafe HTTPS target was accepted")
		}
	}
}

// TestRuntimeWebReadGrantLifetimes binds normalized request bytes and time, and rejects signed mixed or ambiguous scopes.
// TestRuntimeWebReadGrantLifetimes связывает канонические байты запроса и время и отклоняет подписанную смешанную или неоднозначную область.
func TestRuntimeWebReadGrantLifetimes(t *testing.T) {
	key := []byte(strings.Repeat("key", 16))
	digest := strings.Repeat("a", 64)
	now := time.UnixMilli(1_800_000_000_123)
	token, err := runtimecontract.SignRuntimeWebReadGrant(key, "test-workload", digest, "https://example.com:443/a%2Fb?x=1", now)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := runtimecontract.VerifyRuntimeWebAccessGrant(key, token)
	if err != nil || claims.WorkloadRef != "test-workload" || claims.NetworkDigest != digest ||
		claims.WebRead == nil || claims.ModelProvider != nil || claims.WebAccess.Mode != runtimecontract.RuntimeWebAccessNone {
		t.Fatal("verified claims did not preserve the exact scope")
	}
	for _, elapsed := range []time.Duration{0, 20*time.Second - time.Millisecond} {
		target, ok := claims.WebRead.TargetAt(now.Add(elapsed))
		if !ok || target.Hostname() != "example.com" || target.RequestURI() != "/a%2Fb?x=1" {
			t.Fatal("read grant was not active for the correct target")
		}
	}
	for _, elapsed := range []time.Duration{-time.Millisecond, 20 * time.Second} {
		if _, ok := claims.WebRead.TargetAt(now.Add(elapsed)); ok {
			t.Fatal("grant accepted before issuance or after expiry")
		}
	}
	if _, err := runtimecontract.VerifyRuntimeWebAccessGrant(key, token+"tampered"); err == nil {
		t.Fatal("tampered grant was accepted")
	}
	encoded, _, _ := strings.Cut(token, ".")
	payload, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	for _, changed := range []string{
		strings.Replace(string(payload), `"mode":"NONE","rules":[]`, `"mode":"FULL_PUBLIC","rules":[]`, 1),
		strings.Replace(string(payload), `"aud":"kodex-runtime-egress-web-read"`, `"aud":"kodex-runtime-egress"`, 1),
		strings.Replace(string(payload), `"v":1`, `"v":1,"v":1`, 1),
		string(payload) + "{}",
	} {
		if changed == string(payload) {
			t.Fatal("negative fixture did not change the signed payload")
		}
		mac := hmac.New(sha256.New, key)
		_, _ = mac.Write([]byte(changed))
		malformed := base64.RawURLEncoding.EncodeToString([]byte(changed)) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
		if _, err := runtimecontract.VerifyRuntimeWebAccessGrant(key, malformed); err == nil {
			t.Fatal("mixed or ambiguous signed read claims crossed the boundary")
		}
	}
}

// TestRuntimeWebReaderCatalog exposes the same read-only capability to the caller and the catalog consumer.
// TestRuntimeWebReaderCatalog одинаково объявляет право чтения вызывающей стороне и потребителю каталога.
func TestRuntimeWebReaderCatalog(t *testing.T) {
	for _, fixture := range []struct {
		name   string
		method string
		edit   func(*runtimecontract.RunnerInput)
		want   bool
	}{
		{name: "ordinary", method: "GET", want: true},
		{name: "head_only", method: "HEAD"},
		{name: "warm", method: "GET", edit: func(input *runtimecontract.RunnerInput) { input.Mode = runtimecontract.RunnerModeWarm }},
		{name: "assistant", method: "GET", edit: func(input *runtimecontract.RunnerInput) { input.AssistantScope = runtimecontract.AssistantScopeSystem }},
		{name: "no_fence", method: "GET", edit: func(input *runtimecontract.RunnerInput) { input.LeaseFence = "" }},
		{name: "unpinned", method: "GET", edit: func(input *runtimecontract.RunnerInput) {
			input.EnvironmentPolicy.NetworkDigest = strings.Repeat("0", 64)
		}},
		{name: "full_public", want: true, method: "GET", edit: func(input *runtimecontract.RunnerInput) {
			input.EnvironmentPolicy.Network.WebAccess = runtimecontract.RuntimeWebAccess{Mode: runtimecontract.RuntimeWebAccessFullPublic}
			input.EnvironmentPolicy, _ = runtimecontract.NormalizeRuntimeEnvironmentPolicy(input.EnvironmentPolicy)
		}},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			input := runtimecontract.RunnerInput{
				Mode: runtimecontract.RunnerModeTurn, Provider: "opencode", AssistantScope: runtimecontract.AssistantScopeNone,
				ProjectRef: "test-project", LeaseRef: "test-lease", LeaseFence: "test-fence", LeaseGeneration: 1,
			}
			policy := runtimecontract.DefaultRuntimeEnvironmentPolicyWithoutDigests()
			policy.Network.WebAccess = runtimecontract.RuntimeWebAccess{
				Mode: runtimecontract.RuntimeWebAccessAllowlistReadOnly,
				Rules: []runtimecontract.RuntimeWebAccessRule{
					{DomainPattern: "example.com", Protocol: "HTTPS", Port: 443, HTTPMethods: []string{fixture.method}},
				},
			}
			var err error
			input.EnvironmentPolicy, err = runtimecontract.NormalizeRuntimeEnvironmentPolicy(policy)
			if err != nil {
				t.Fatal(err)
			}
			if fixture.edit != nil {
				fixture.edit(&input)
			}
			if runtimecontract.RuntimeWebReaderAvailable(input) != fixture.want ||
				slices.Contains(runtimecontract.RuntimeMCPToolNames(input), runtimecontract.PublicWebReadTool) != fixture.want {
				t.Fatal("web reader eligibility and catalog disagreed with the expected profile")
			}
		})
	}
}

// TestRuntimeWebAccessAllowsGET preserves the existing bounded domain matching across all allowlist modes.
// TestRuntimeWebAccessAllowsGET сохраняет действующую проверку доменов в обоих режимах разрешённых списков.
func TestRuntimeWebAccessAllowsGET(t *testing.T) {
	for _, fixture := range []struct {
		pattern, method, mode, host string
		port                        int32
		want                        bool
	}{
		{pattern: "docs.example.com", method: "GET", host: "docs.example.com", port: 443, want: true},
		{pattern: "*.example.com", method: "GET", host: "docs.example.com", port: 443, want: true},
		{pattern: "*.example.com", method: "GET", host: "api.docs.example.com", port: 443},
		{pattern: "**.example.com", method: "GET", host: "api.docs.example.com", port: 443, want: true},
		{pattern: "docs.example.com", method: "HEAD", host: "docs.example.com", port: 443},
		{pattern: "docs.example.com", method: "GET", host: "other.example.com", port: 443},
		{pattern: "docs.example.com", method: "GET", host: "docs.example.com", port: 8443},
		{pattern: "docs.example.com", method: "GET", mode: runtimecontract.RuntimeWebAccessAllowlistFull, want: true, host: "docs.example.com", port: 443},
	} {
		mode := fixture.mode
		if mode == "" {
			mode = runtimecontract.RuntimeWebAccessAllowlistReadOnly
		}
		access := runtimecontract.RuntimeWebAccess{Mode: mode, Rules: []runtimecontract.RuntimeWebAccessRule{
			{DomainPattern: fixture.pattern, Protocol: "HTTPS", Port: fixture.port, HTTPMethods: []string{fixture.method}},
		}}
		endpoint, err := runtimecontract.ParseRuntimeWebReadURL("https://" + fixture.host + "/doc")
		if err != nil {
			t.Fatal(err)
		}
		if runtimecontract.RuntimeWebAccessAllowsGET(access, endpoint) != fixture.want {
			t.Fatalf("unexpected GET eligibility for %s in %s", fixture.host, mode)
		}
	}
}

// TestPublicWebGETPolicy keeps explicit HTTP separate from HTTPS-only destinations and grants.
// TestPublicWebGETPolicy отделяет явное обращение по HTTP от назначений и прав только для HTTPS.
func TestPublicWebGETPolicy(t *testing.T) {
	public := runtimecontract.RuntimeWebAccess{Mode: runtimecontract.RuntimeWebAccessFullPublic}
	allow := runtimecontract.RuntimeWebAccess{Mode: runtimecontract.RuntimeWebAccessAllowlistFull, Rules: []runtimecontract.RuntimeWebAccessRule{
		{DomainPattern: "example.com", Protocol: "HTTPS", Port: 443, HTTPMethods: []string{"GET"}},
	}}
	target, err := runtimecontract.ParsePublicWebURL("http://Example.com:80/file")
	if err != nil || target.String() != "http://example.com/file" || runtimecontract.RuntimeWebAccessAllowsGET(allow, target) || !runtimecontract.RuntimeWebAccessAllowsGET(public, target) {
		t.Fatal("HTTP escaped full public mode or failed normalization")
	}
	for _, raw := range []string{"http://127.0.0.1/", "http://host.local/", "http://example.com:443/", "http://example.com:8080/", "http://user@example.com/", "ftp://example.com/"} {
		if _, err := runtimecontract.ParsePublicWebURL(raw); err == nil {
			t.Fatal("invalid HTTP target accepted")
		}
	}
}
