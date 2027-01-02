package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/services/jobs/role-image-builder/internal/nodepullidentity"
)

// TestPullRegistryProxyTimeoutsBoundLargeBlobStreams pins the pull command's header, active-stream and idle budgets.
// Common client/server mechanics are covered by streamproxy tests while pull-specific policy tests remain here.
// TestPullRegistryProxyTimeoutsBoundLargeBlobStreams закрепляет бюджеты заголовков, активного потока и простоя pull-команды.
// Общая механика клиента и сервера покрыта тестами streamproxy, а отдельная политика чтения проверяется здесь.
func TestPullRegistryProxyTimeoutsBoundLargeBlobStreams(t *testing.T) {
	t.Parallel()
	if pullRegistryHeaderTimeout != 5*time.Second || pullRegistryStreamTimeout != 15*time.Minute || pullRegistryIdleTimeout != 30*time.Second {
		t.Fatal("pull registry transfer budgets changed")
	}
}

// TestPullClientCertificateAcceptsVerifiedChain uses synthetic TLS state to
// verify leaf selection with intermediates; it does not execute a TLS handshake.
// TestPullClientCertificateAcceptsVerifiedChain использует искусственное TLS-состояние
// для выбора первого сертификата с промежуточным; TLS-рукопожатие здесь не выполняется.
func TestPullClientCertificateAcceptsVerifiedChain(t *testing.T) {
	t.Parallel()
	leaf := &x509.Certificate{Subject: pkix.Name{CommonName: "role-image-builder-input-read"}}
	issuer := &x509.Certificate{Subject: pkix.Name{CommonName: "Kodex installation CA"}}
	request := &http.Request{TLS: &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf, issuer}}}

	got, failure := pullClientCertificate(request)
	if failure != "" || got != leaf {
		t.Fatalf("verified client chain was rejected: failure=%q certificate=%p", failure, got)
	}
}

// TestPullClientCertificateRejectsMissingTLSIdentity distinguishes absent TLS
// state from an empty peer list using closed diagnostic reasons.
// TestPullClientCertificateRejectsMissingTLSIdentity различает отсутствие TLS-
// состояния и пустой список сертификатов закрытыми диагностическими причинами.
func TestPullClientCertificateRejectsMissingTLSIdentity(t *testing.T) {
	t.Parallel()
	if _, failure := pullClientCertificate(&http.Request{}); failure != "tls_state" {
		t.Fatalf("missing TLS state failure = %q", failure)
	}
	if _, failure := pullClientCertificate(&http.Request{TLS: &tls.ConnectionState{}}); failure != "client_certificate" {
		t.Fatalf("missing client certificate failure = %q", failure)
	}
}

// TestNodePullRepositoriesAreClosedToBootstrapAndRuntime checks a narrow sample
// allowlist accepts manifests/blobs but refuses other repositories, evidence and tags.
// TestNodePullRepositoriesAreClosedToBootstrapAndRuntime проверяет узкий пример списка:
// manifests/blobs допускаются, чужие репозитории, evidence и теги запрещены.
func TestNodePullRepositoriesAreClosedToBootstrapAndRuntime(t *testing.T) {
	t.Parallel()
	repositories := []string{"kodex/agent-runner", "kodex/roles"}
	for _, path := range []string{
		"/v2/kodex/agent-runner/manifests/sha256:abc",
		"/v2/kodex/roles/blobs/sha256:abc",
	} {
		if !pathInRepositories(path, repositories) {
			t.Fatalf("required node pull path was rejected: %s", path)
		}
	}
	for _, path := range []string{
		"/v2/kodex/control-plane/manifests/sha256:abc",
		"/v2/evidence/role-image-admission/manifests/sha256:abc",
		"/v2/kodex/roles/tags/list",
	} {
		if pathInRepositories(path, repositories) {
			t.Fatalf("out-of-scope node pull path was accepted: %s", path)
		}
	}
}

// TestInstallationNodePullProfileIsBounded pins the installer's credential file
// and exact 24-entry node repository registry without widening other profiles.
// TestInstallationNodePullProfileIsBounded закрепляет файл реквизитов установщика
// и точный реестр из 24 репозиториев узлов, не расширяя остальные профили.
func TestInstallationNodePullProfileIsBounded(t *testing.T) {
	t.Parallel()
	profile, ok := pullProfiles()["kodex-node-pull-installer"]
	if !ok {
		t.Fatal("installation node pull profile is absent")
	}
	if profile.configFile != "/identity/pull-dockerconfigjson" {
		t.Fatalf("installation credential path = %q", profile.configFile)
	}
	if !reflect.DeepEqual(profile.repositories, nodePullRepositories()) || len(profile.repositories) != 24 {
		t.Fatalf("installation repositories = %v", profile.repositories)
	}
}

// TestPlatformArchivePullIsLimitedToNodeIdentities limits builder/archive images
// to the installer profile and rejects sibling names or tag-list operations.
// TestPlatformArchivePullIsLimitedToNodeIdentities ограничивает образы builder/archive
// профилем установщика и отклоняет похожие имена и операции списка тегов.
func TestPlatformArchivePullIsLimitedToNodeIdentities(t *testing.T) {
	t.Parallel()
	for name, profile := range pullProfiles() {
		if allowed := pathInRepositories("/v2/kodex/role-image-builder/manifests/sha256:abc", profile.repositories); allowed != (name == "kodex-node-pull-installer") {
			t.Fatalf("platform builder pull profile %s allowed=%v", name, allowed)
		}
		allowed := pathInRepositories("/v2/kodex/session-archive/manifests/sha256:abc", profile.repositories)
		if allowed != (name == "kodex-node-pull-installer") {
			t.Fatalf("platform archive pull profile %s allowed=%v", name, allowed)
		}
		for _, path := range []string{
			"/v2/kodex/session-archive-other/manifests/sha256:abc",
			"/v2/kodex/session-archive/tags/list",
			"/v2/kodex/role-image-builder-other/manifests/sha256:abc",
			"/v2/kodex/role-image-builder/tags/list",
		} {
			if pathInRepositories(path, profile.repositories) {
				t.Fatalf("unrelated archive path allowed for %s", name)
			}
		}
	}
}

// TestPlatformRepositoriesDoNotExpandOtherPullProfiles checks every shipped
// repository against each profile and prevents caller mutation of the node list.
// TestPlatformRepositoriesDoNotExpandOtherPullProfiles проверяет каждый поставляемый
// репозиторий во всех профилях и запрещает изменение реестра узлов вызывающим кодом.
func TestPlatformRepositoriesDoNotExpandOtherPullProfiles(t *testing.T) {
	t.Parallel()
	for name, profile := range pullProfiles() {
		for _, repository := range nodePullRepositories() {
			allowed := name == "kodex-node-pull-installer" ||
				name == "kodex-image-registry-pull-probe" && repository == "kodex/control-plane" ||
				name == "kodex-buildkit-base-pull" && repository == "kodex/agent-runner"
			for _, operation := range []string{"manifests", "blobs"} {
				path := "/v2/" + repository + "/" + operation + "/sha256:abc"
				if actual := pathInRepositories(path, profile.repositories); actual != allowed {
					t.Fatalf("profile %s repository %s allowed=%v want=%v", name, repository, actual, allowed)
				}
			}
		}
	}
	repositories := nodePullRepositories()
	repositories[0] = "foreign/repository"
	if nodePullRepositories()[0] != "kodex/agent-runner" {
		t.Fatal("caller mutation changed the node repository registry")
	}
}

// TestPullRepositorySelectorsCannotEscapeTheirExactRepository rejects empty,
// traversal, encoded/slashed, query and fragment selectors for every node repository.
// TestPullRepositorySelectorsCannotEscapeTheirExactRepository отклоняет пустые,
// обходящие путь, кодированные/составные селекторы, запросы и фрагменты во всех репозиториях узлов.
func TestPullRepositorySelectorsCannotEscapeTheirExactRepository(t *testing.T) {
	t.Parallel()
	for _, repository := range nodePullRepositories() {
		for _, operation := range []string{"manifests", "blobs"} {
			for _, selector := range []string{"", ".", "..", "../../role-image-inputs", "sha256:abc/extra", "%2fother", "\\other", "tag?other", "tag#other"} {
				if pathInRepositories("/v2/"+repository+"/"+operation+"/"+selector, nodePullRepositories()) {
					t.Fatalf("escaping selector accepted for repository %s", repository)
				}
			}
		}
	}
}

// TestNodeRepositoriesMatchShippedPodImagesWithoutBuildInputs compares the node
// allowlist with repo-owned image inventory while excluding build-only inputs and duplicates.
// TestNodeRepositoriesMatchShippedPodImagesWithoutBuildInputs сопоставляет список узлов
// с реестром образов репозитория, исключая только сборочные входы и повторения.
func TestNodeRepositoriesMatchShippedPodImagesWithoutBuildInputs(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "tools", "release", "images.json"))
	if err != nil {
		t.Fatal(err)
	}
	var inventory struct {
		Images []struct {
			Component string `json:"component"`
		} `json:"images"`
	}
	if err := json.Unmarshal(data, &inventory); err != nil {
		t.Fatal(err)
	}
	expected := map[string]bool{"kodex/roles": true, "kodex/image-admission-tools": true}
	for _, image := range inventory.Images {
		if image.Component != "dockerfile" && image.Component != "role-base-documents" {
			expected["kodex/"+image.Component] = true
		}
	}
	actual := make(map[string]bool)
	profiles, valid := pullProfilesForRuntime("opencode")
	if !valid {
		t.Fatal("optional runtime inventory rejected")
	}
	for _, repository := range profiles["kodex-node-pull-installer"].repositories {
		if actual[repository] {
			t.Fatal("duplicate node repository")
		}
		actual[repository] = true
	}
	if !reflect.DeepEqual(expected, actual) {
		t.Fatalf("node repositories disagree with shipped pod images: got=%v want=%v", actual, expected)
	}
}

// TestPlatformArchiveActualNodeAuthorization signs synthetic RSA-PSS node
// credentials and checks actual path/method decisions, including missing-credential refusal.
// TestPlatformArchiveActualNodeAuthorization подписывает искусственные RSA-PSS реквизиты
// узла и проверяет решения по путям/методам, включая отказ без реквизитов.
func TestPlatformArchiveActualNodeAuthorization(t *testing.T) {
	t.Parallel()
	const host = "pull.fixture.invalid"
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	name := nodepullidentity.CommonName("fixture-node", 1)
	digest := sha256.Sum256([]byte(name + "\n1\n" + host))
	signature, err := rsa.SignPSS(rand.Reader, key, crypto.SHA256, digest[:], nil)
	if err != nil {
		t.Fatal(err)
	}
	certificate := &x509.Certificate{Subject: pkix.Name{CommonName: name},
		IPAddresses: []net.IP{net.ParseIP("192.0.2.1")}, PublicKey: &key.PublicKey}
	// pullCase pairs a synthetic request with its expected closed failure code;
	// an empty failure denotes authorization, not a real registry download.
	// pullCase связывает искусственный запрос с ожидаемым закрытым кодом отказа;
	// пустой отказ означает разрешение, а не настоящую загрузку из реестра.
	type pullCase struct {
		method, path, failure string
	}
	cases := []pullCase{
		{http.MethodGet, "/v2/kodex/session-archive/manifests/sha256:abc", ""},
		{http.MethodGet, "/v2/kodex/role-image-builder/manifests/sha256:abc", ""},
		{http.MethodHead, "/v2/kodex/role-image-builder/blobs/sha256:abc", ""},
		{http.MethodPost, "/v2/kodex/role-image-builder/blobs/uploads/", "request_shape"},
		{http.MethodDelete, "/v2/kodex/role-image-builder/manifests/sha256:abc", "request_shape"},
		{http.MethodGet, "/v2/kodex/role-image-builder-other/manifests/sha256:abc", "node_repository"},
		{http.MethodGet, "/v2/kodex/role-image-builder/tags/list", "node_repository"},
		{http.MethodHead, "/v2/kodex/session-archive/blobs/sha256:abc", ""},
		{http.MethodPost, "/v2/kodex/session-archive/blobs/uploads/", "request_shape"},
		{http.MethodDelete, "/v2/kodex/session-archive/manifests/sha256:abc", "request_shape"},
		{http.MethodGet, "/v2/kodex/session-archive-other/manifests/sha256:abc", "node_repository"},
		{http.MethodGet, "/v2/kodex/session-archive/tags/list", "node_repository"},
		{http.MethodGet, "/v2/kodex/control-plane/manifests/sha256:abc", ""},
		{http.MethodHead, "/v2/kodex/staff-control-center/manifests/stable-fixture", ""},
		{http.MethodGet, "/v2/kodex/registry-pull-authorizer/blobs/sha256:abc", ""},
		{http.MethodPost, "/v2/kodex/control-plane/blobs/uploads/", "request_shape"},
		{http.MethodDelete, "/v2/kodex/staff-control-center/manifests/sha256:abc", "request_shape"},
		{http.MethodGet, "/v2/kodex/control-plane-other/manifests/sha256:abc", "node_repository"},
		{http.MethodGet, "/v2/kodex/control-plane/manifests/../secrets", "node_repository"},
		{http.MethodGet, "/v2/kodex/control-plane/manifests/%2e%2e%2fsecrets", "node_repository"},
		{http.MethodGet, "/v2/kodex/control-plane/tags/list", "node_repository"},
		{http.MethodGet, "/v2/kodex/role-image-inputs/manifests/sha256:abc", "node_repository"},
		{http.MethodGet, "/v2/evidence/role-image-admission/manifests/sha256:abc", "node_repository"},
	}
	for _, repository := range nodePullRepositories() {
		cases = append(cases, pullCase{http.MethodGet, "/v2/" + repository + "/manifests/sha256:abc", ""},
			pullCase{http.MethodHead, "/v2/" + repository + "/blobs/sha256:abc", ""})
	}
	for _, fixture := range cases {
		request := httptest.NewRequest(fixture.method, "https://"+host+fixture.path, nil)
		request.RemoteAddr = "192.0.2.1:1234"
		request.SetBasicAuth(name, "v1.1."+base64.RawURLEncoding.EncodeToString(signature))
		if got := decidePullAuthorization(request, certificate, host); got.failure != fixture.failure {
			t.Fatalf("node path/method decision=%s want=%s", got.failure, fixture.failure)
		}
		request.Header.Del("Authorization")
		if got := decidePullAuthorization(request, certificate, host); got.failure == "" {
			t.Fatal("missing node application credential allowed")
		}
	}
}

// TestPullProfileBasicAuthenticationBoundary checks missing/wrong/valid dummy
// profile credentials, HTTP status/challenge and fixed safe denial text.
// TestPullProfileBasicAuthenticationBoundary проверяет отсутствующие/неверные/правильные
// условные реквизиты профиля, HTTP-статус/запрос аутентификации и безопасный текст отказа.
func TestPullProfileBasicAuthenticationBoundary(t *testing.T) {
	t.Parallel()
	const registryHost = "images.kodex.works"
	profile := pullProfile{
		configFile: writeDockerConfig(t, map[string]string{
			registryHost: base64.StdEncoding.EncodeToString([]byte("profile-user:profile-password")),
		}),
		repositories: []string{"kodex/dockerfile"},
	}

	tests := []struct {
		name              string
		authorization     string
		wantAllowed       bool
		wantStatus        int
		wantAuthenticate  string
		wantFailureReason string
	}{
		{
			name:              "missing credential receives challenge",
			wantStatus:        http.StatusUnauthorized,
			wantAuthenticate:  pullBasicAuthenticationChallenge,
			wantFailureReason: "profile_credential_missing",
		},
		{
			name:              "wrong credential remains forbidden",
			authorization:     "Basic " + base64.StdEncoding.EncodeToString([]byte("profile-user:wrong-password")),
			wantStatus:        http.StatusForbidden,
			wantFailureReason: "profile_credential",
		},
		{
			name:          "valid credential is allowed",
			authorization: "Basic " + base64.StdEncoding.EncodeToString([]byte("profile-user:profile-password")),
			wantAllowed:   true,
		},
	}

	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			request := httptest.NewRequest(http.MethodGet, "https://"+registryHost+"/v2/kodex/dockerfile/manifests/sha256:abc", nil)
			if test.authorization != "" {
				request.Header.Set("Authorization", test.authorization)
			}

			decision := decidePullProfileAuthorization(request, profile, registryHost)
			if test.wantAllowed {
				if decision.failure != "" || decision.statusCode != 0 || decision.authChallenge != "" {
					t.Fatalf("valid profile credential was rejected: %+v", decision)
				}
				return
			}
			if decision.failure != test.wantFailureReason {
				t.Fatalf("failure reason = %q, want %q", decision.failure, test.wantFailureReason)
			}
			recorder := httptest.NewRecorder()
			writePullAuthorizationDenial(recorder, decision)
			if recorder.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d", recorder.Code, test.wantStatus)
			}
			if got := recorder.Header().Get("WWW-Authenticate"); got != test.wantAuthenticate {
				t.Fatalf("WWW-Authenticate = %q, want %q", got, test.wantAuthenticate)
			}
			if body := recorder.Body.String(); body != "request denied\n" {
				t.Fatalf("response body exposes unexpected detail: %q", body)
			}
		})
	}
}

// TestPullProfileValidCredentialDoesNotBypassRepositoryBoundary denies a foreign
// repository even with valid dummy credentials, without offering another challenge.
// TestPullProfileValidCredentialDoesNotBypassRepositoryBoundary запрещает чужой
// репозиторий даже с правильными условными реквизитами без повторного запроса аутентификации.
func TestPullProfileValidCredentialDoesNotBypassRepositoryBoundary(t *testing.T) {
	t.Parallel()
	const registryHost = "images.kodex.works"
	profile := pullProfile{
		configFile: writeDockerConfig(t, map[string]string{
			registryHost: base64.StdEncoding.EncodeToString([]byte("profile-user:profile-password")),
		}),
		repositories: []string{"kodex/dockerfile"},
	}
	request := httptest.NewRequest(http.MethodGet, "https://"+registryHost+"/v2/kodex/roles/manifests/sha256:abc", nil)
	request.SetBasicAuth("profile-user", "profile-password")

	decision := decidePullProfileAuthorization(request, profile, registryHost)
	if decision.failure != "profile_repository" || decision.statusCode != http.StatusForbidden || decision.authChallenge != "" {
		t.Fatalf("out-of-scope repository decision = %+v", decision)
	}
}

// TestDockerCredentialMatchesInternalAndPromotedHosts accepts the selected
// public/internal pair and rejects a changed password in a temporary dummy config.
// TestDockerCredentialMatchesInternalAndPromotedHosts допускает выбранную пару
// внешнего/внутреннего хостов и отклоняет другой пароль во временной условной конфигурации.
func TestDockerCredentialMatchesInternalAndPromotedHosts(t *testing.T) {
	t.Parallel()
	const promotedHost = "images.kodex.works"
	path := writeDockerConfig(t, map[string]string{
		internalPullRegistryHost: base64.StdEncoding.EncodeToString([]byte("pull-user:pull-password")),
		promotedHost:             base64.StdEncoding.EncodeToString([]byte("pull-user:pull-password")),
	})

	if !dockerCredentialMatches(path, "pull-user", "pull-password", promotedHost) {
		t.Fatal("exact promoted registry credential was rejected")
	}
	if dockerCredentialMatches(path, "pull-user", "wrong-password", promotedHost) {
		t.Fatal("wrong promoted registry credential was accepted")
	}
}

// TestDockerCredentialMatchesInternalProfile verifies the internal-host entry
// can supply the selected profile's dummy credential when no public entry exists.
// TestDockerCredentialMatchesInternalProfile проверяет условные реквизиты профиля
// из внутреннего хоста при отсутствии записи внешнего хоста.
func TestDockerCredentialMatchesInternalProfile(t *testing.T) {
	t.Parallel()
	const promotedHost = "images.kodex.works"
	path := writeDockerConfig(t, map[string]string{
		internalPullRegistryHost: base64.StdEncoding.EncodeToString([]byte("buildkit-user:buildkit-password")),
	})

	if !dockerCredentialMatches(path, "buildkit-user", "buildkit-password", promotedHost) {
		t.Fatal("internal-only profile credential was rejected")
	}
}

// TestDockerCredentialMatchesRejectsUnexpectedRegistryEntry inserts a third
// host into the dummy config and requires refusal instead of partial acceptance.
// TestDockerCredentialMatchesRejectsUnexpectedRegistryEntry добавляет третий
// хост в условную конфигурацию и требует отказа вместо частичного принятия.
func TestDockerCredentialMatchesRejectsUnexpectedRegistryEntry(t *testing.T) {
	t.Parallel()
	const promotedHost = "images.kodex.works"
	auth := base64.StdEncoding.EncodeToString([]byte("pull-user:pull-password"))
	path := writeDockerConfig(t, map[string]string{
		internalPullRegistryHost: auth,
		promotedHost:             auth,
		"unexpected.example":     auth,
	})

	if dockerCredentialMatches(path, "pull-user", "pull-password", promotedHost) {
		t.Fatal("Docker config with an unexpected registry entry was accepted")
	}
}

// writeDockerConfig serializes only supplied synthetic auth entries into a
// test-owned temporary 0600 file, returning its path without reading host credentials.
// writeDockerConfig записывает только переданные искусственные auth-записи
// во временный файл теста 0600 и возвращает путь без чтения реквизитов хоста.
func writeDockerConfig(t *testing.T, auths map[string]string) string {
	t.Helper()
	document := struct {
		Auths map[string]struct {
			Auth string `json:"auth"`
		} `json:"auths"`
	}{Auths: make(map[string]struct {
		Auth string `json:"auth"`
	}, len(auths))}
	for host, auth := range auths {
		document.Auths[host] = struct {
			Auth string `json:"auth"`
		}{Auth: auth}
	}
	value, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("marshal Docker config: %v", err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, value, 0o600); err != nil {
		t.Fatalf("write Docker config: %v", err)
	}
	return path
}

// TestApplicationReaderOnlyAdmittedDigests separates exact application reads from node and role credentials.
// TestApplicationReaderOnlyAdmittedDigests отделяет чтение точных образов приложения от прав узлов и ролей.
func TestApplicationReaderOnlyAdmittedDigests(t *testing.T) {
	t.Parallel()
	host := "registry.invalid"
	path := filepath.Join(t.TempDir(), "reader.json")
	cn := "integration-gateway-application-read"
	auth := base64.StdEncoding.EncodeToString([]byte("fixture:reader"))
	raw, _ := json.Marshal(map[string]any{"auths": map[string]any{host: map[string]string{"auth": auth}}})
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	profiles := pullProfiles()
	profile := profiles[cn]
	profile.configFile = path
	profiles[cn] = profile
	cert := &x509.Certificate{Subject: pkix.Name{CommonName: cn}}
	digest := "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	for _, tc := range []struct {
		path    string
		allowed bool
	}{
		{"/v2/kodex/applications/manifests/" + digest, true}, {"/v2/kodex/applications/blobs/" + digest, true},
		{"/v2/kodex/applications/manifests/latest", false}, {"/v2/kodex/applications/manifests/" + digest + "?tag=x", false},
		{"/v2/kodex/roles/manifests/" + digest, false}, {"/v2/staging/applications/blobs/" + digest, false},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.SetBasicAuth("fixture", "reader")
		if result := decidePullAuthorizationForProfiles(req, cert, host, profiles); (result.failure == "") != tc.allowed {
			t.Fatal("application repository scope changed")
		}
	}
}
