package runtimecontract

import (
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// PublicWebReadTool identifies the controller-owned bounded public web reader in the primary MCP catalog.
	// PublicWebReadTool обозначает принадлежащий контроллеру ограниченный инструмент чтения публичной сети в основном каталоге MCP.
	PublicWebReadTool = "read_public_web"
	// RuntimeWebReadProxyHost pins the TLS identity of the controller-only proxy listener.
	// RuntimeWebReadProxyHost закрепляет TLS-идентичность прокси для контроллера.
	RuntimeWebReadProxyHost = "egress-gateway.kodex-system.svc"
	// RuntimeWebReadProxyPort keeps controller grants on the dedicated encrypted listener.
	// RuntimeWebReadProxyPort закрепляет допуски контроллера за отдельным TLS-слушателем.
	RuntimeWebReadProxyPort = "8087"
	// maximumRuntimeWebReadURLBytes bounds the exact target before parsing and signing its escaped representation.
	// maximumRuntimeWebReadURLBytes ограничивает точный адрес до разбора и подписи его экранированного представления.
	maximumRuntimeWebReadURLBytes = 2048
	// runtimeWebReadTTL is the maximum interval in which the authenticated proxy may admit the exact target.
	// runtimeWebReadTTL задаёт окно, в котором аутентифицированный прокси вправе принять точный адрес.
	runtimeWebReadTTL = 20 * time.Second
)

// errRuntimeWebReadURL is safe to return before owner authorization without disclosing the supplied address.
// errRuntimeWebReadURL безопасно возвращается до проверки полномочий владельца и не раскрывает переданный адрес.
var errRuntimeWebReadURL = errors.New("runtime public web URL is invalid")

// RuntimeWebReadGrant binds one HTTP(S) request URI to a short lifetime inside the signed proxy grant.
// RuntimeWebReadGrant связывает один HTTP(S) request URI с коротким сроком действия внутри подписанного права прокси.
type RuntimeWebReadGrant struct {
	URL                string `json:"url"`
	IssuedAtUnixMilli  int64  `json:"issued_at_unix_milli"`
	ExpiresAtUnixMilli int64  `json:"expires_at_unix_milli"`
}

// ParseRuntimeWebReadURL canonicalizes the HTTPS origin and preserves the exact escaped request target.
// Public address eligibility still requires the gateway's fresh DNS and TLS checks.
// ParseRuntimeWebReadURL приводит HTTPS origin к канонической форме и сохраняет точный экранированный адрес запроса.
// Допустимость публичного адреса по-прежнему проверяется шлюзом через свежие DNS и TLS.
func ParseRuntimeWebReadURL(raw string) (*url.URL, error) {
	target, err := ParsePublicWebURL(raw)
	if err != nil || target.Scheme != "https" {
		return nil, errRuntimeWebReadURL
	}
	return target, nil
}

// ParsePublicWebURL accepts only public DNS names with their scheme's default port.
// Callers still check the environment policy before signing and the gateway verifies DNS.
// ParsePublicWebURL принимает только публичные DNS-имена со стандартным портом схемы.
// Перед подписью вызывающий проверяет политику окружения, шлюз проверяет DNS.
func ParsePublicWebURL(raw string) (*url.URL, error) {
	if raw == "" || len(raw) > maximumRuntimeWebReadURLBytes || strings.ContainsAny(raw, "#\\") ||
		strings.ContainsFunc(raw, func(character rune) bool { return character < '!' || character > '~' }) {
		return nil, errRuntimeWebReadURL
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" && parsed.Scheme != "http" || parsed.Opaque != "" || parsed.User != nil {
		return nil, errRuntimeWebReadURL
	}
	port := ":443"
	if parsed.Scheme == "http" {
		port = ":80"
	}
	host := strings.ToLower(parsed.Hostname())
	if !validRuntimeWebReadHostname(host) || !strings.EqualFold(parsed.Host, host) && !strings.EqualFold(parsed.Host, host+port) {
		return nil, errRuntimeWebReadURL
	}
	parsed.Host = ""
	if parsed.Path == "" {
		parsed.Path = "/"
	}
	query, err := url.QueryUnescape(parsed.RawQuery)
	if err != nil || !utf8.ValidString(query) || strings.ContainsFunc(query, unicode.IsControl) ||
		strings.ContainsRune(query, '\\') || !RuntimeProxyWebPathAllowed(parsed) {
		return nil, errRuntimeWebReadURL
	}
	parsed.Host = host
	return parsed, nil
}

// validRuntimeWebReadHostname requires a DNS name and excludes reserved local suffixes and alternate IPv4 literals.
// validRuntimeWebReadHostname требует DNS-имя и исключает зарезервированные локальные суффиксы и альтернативные формы IPv4.
func validRuntimeWebReadHostname(host string) bool {
	if !validRuntimeDomainPattern(host) || strings.ContainsRune(host, '*') {
		return false
	}
	suffix := host[strings.LastIndexByte(host, '.')+1:]
	if suffix[0] < 'a' || suffix[0] > 'z' {
		return false
	}
	return !containsString([]string{"local", "localhost", "internal", "invalid", "test", "example", "onion", "lan", "home"}, suffix) &&
		!strings.HasSuffix(host, ".home.arpa")
}

// RuntimeProxyWebPathAllowed shares the escaped-path validation of user web grants and exact public reads.
// It accepts only origin-form paths and preserves their original escapes for forwarding.
// RuntimeProxyWebPathAllowed применяет общую проверку экранированного пути пользовательского доступа и точного чтения.
// Допускает только пути origin-form и сохраняет исходное экранирование для отправки.
func RuntimeProxyWebPathAllowed(target *url.URL) bool {
	if target == nil || target.Opaque != "" || target.Host != "" || target.User != nil || target.Fragment != "" {
		return false
	}
	escaped := target.EscapedPath()
	decoded, err := url.PathUnescape(escaped)
	if err != nil || decoded != target.Path || target.RawPath != "" && escaped != target.RawPath ||
		!strings.HasPrefix(decoded, "/") || strings.HasPrefix(decoded, "//") || !utf8.ValidString(decoded) {
		return false
	}
	for _, character := range decoded {
		if unicode.IsControl(character) || character == '\\' {
			return false
		}
	}
	for _, segment := range strings.Split(decoded, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	for index := 0; index+2 < len(decoded); index++ {
		if decoded[index] == '%' {
			if _, err := url.PathUnescape(decoded[index : index+3]); err == nil {
				return false
			}
		}
	}
	return true
}

// RuntimeWebAccessAllowsGET tests the canonical target against the published GET policy and its existing rule order.
// RuntimeWebAccessAllowsGET проверяет канонический адрес по опубликованной политике GET и действующему порядку её правил.
func RuntimeWebAccessAllowsGET(access RuntimeWebAccess, endpoint *url.URL) bool {
	if endpoint == nil || validateRuntimeWebAccess(access) != nil {
		return false
	}
	raw := endpoint.String()
	target, err := ParsePublicWebURL(raw)
	return err == nil && target.String() == raw && (target.Scheme == "https" || access.Mode == RuntimeWebAccessFullPublic) && RuntimeWebAccessAllowsRequest(access, target.Hostname(), RuntimeHTTPMethodGet)
}

// RuntimeWebReaderAvailable advertises the tool only for an ordinary turn with a pinned network policy allowing GET.
// The owner must authorize the actual request against current execution and policy before any network access.
// RuntimeWebReaderAvailable объявляет инструмент только для обычного хода с закреплённой политикой сети, разрешающей GET.
// До обращения к сети владелец сверяет фактический запрос с текущим исполнением и политикой.
func RuntimeWebReaderAvailable(input RunnerInput) bool {
	network := input.EnvironmentPolicy.Network
	if input.Mode != RunnerModeTurn || input.AssistantScope != AssistantScopeNone || input.Provider != "opencode" ||
		input.ProjectRef == "" || input.LeaseRef == "" || input.LeaseFence == "" || input.LeaseGeneration < 1 ||
		validateRuntimeNetwork(network) != nil || input.EnvironmentPolicy.NetworkDigest != digestRuntimeNetwork(network) {
		return false
	}
	if network.WebAccess.Mode == RuntimeWebAccessFullPublic {
		return true
	}
	for _, rule := range network.WebAccess.Rules {
		if containsString(rule.HTTPMethods, RuntimeHTTPMethodGet) {
			return true
		}
	}
	return false
}

// TargetAt returns the canonical web target only while the exact signed lifetime is active.
// TargetAt выдаёт канонический веб-адрес только в пределах точного подписанного срока.
func (grant RuntimeWebReadGrant) TargetAt(now time.Time) (*url.URL, bool) {
	millis := now.UnixMilli()
	if millis < grant.IssuedAtUnixMilli || millis >= grant.ExpiresAtUnixMilli {
		return nil, false
	}
	target := grant.validTarget()
	return target, target != nil
}

// validTarget validates the signed wire form without consulting the caller's clock.
// validTarget проверяет подписанную форму без обращения к часам вызывающей стороны.
func (grant RuntimeWebReadGrant) validTarget() *url.URL {
	if grant.IssuedAtUnixMilli <= 0 || grant.ExpiresAtUnixMilli <= grant.IssuedAtUnixMilli ||
		grant.ExpiresAtUnixMilli-grant.IssuedAtUnixMilli != runtimeWebReadTTL.Milliseconds() {
		return nil
	}
	target, err := ParsePublicWebURL(grant.URL)
	if err != nil || target.String() != grant.URL {
		return nil
	}
	return target
}

// WebFileDigestTrailer is emitted only after the owner reauthorizes the complete stream.
// WebFileDigestTrailer передаётся только после повторного допуска полного потока владельцем.
const WebFileDigestTrailer = "X-Kodex-SHA256"

// RuntimeWebDownloadAvailable requires both workspace writes and current public GET authorization.
// RuntimeWebDownloadAvailable требует одновременно записи в рабочий каталог и допуска к публичному GET.
func RuntimeWebDownloadAvailable(input RunnerInput) bool {
	return RuntimeWorkspaceToolsAvailable(input) && input.EnvironmentPolicy.Resources.EffectiveWorkspacePermissions().Create && RuntimeWebReaderAvailable(input)
}
