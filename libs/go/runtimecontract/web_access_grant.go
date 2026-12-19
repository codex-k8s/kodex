package runtimecontract

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	// runtimeWebAccessGrantVersion pins the proxy grant payload schema.
	// runtimeWebAccessGrantVersion закрепляет схему разрешения для proxy.
	runtimeWebAccessGrantVersion = 1
	// maximumWebAccessGrantBytes bounds the decoded proxy grant payload.
	// maximumWebAccessGrantBytes ограничивает размер разобранного разрешения proxy.
	maximumWebAccessGrantBytes = 16 << 10
	// runtimeProxyAudience protects the existing web and provider proxy grants from use outside runtime egress.
	// runtimeProxyAudience ограничивает существующие web- и provider-grants контуром runtime egress.
	runtimeProxyAudience = "kodex-runtime-egress"
	// runtimeWebReadAudience partitions the exact HTTPS reader from general web and provider grants.
	// runtimeWebReadAudience отделяет точное чтение HTTPS от общих web- и provider-grants.
	runtimeWebReadAudience = "kodex-runtime-egress-web-read"
)

// RuntimeWebAccessGrant binds proxy access to the exact workload and immutable network-policy digest;
// its signed value travels only in Proxy-Authorization, never in logs or user events.
// RuntimeWebAccessGrant связывает доступ proxy с точной нагрузкой и неизменным дайджестом сетевой политики;
// подписанное значение передаётся лишь в Proxy-Authorization, не в логах или событиях пользователя.
type RuntimeWebAccessGrant struct {
	Version       int                  `json:"v"`
	Audience      string               `json:"aud"`
	WorkloadRef   string               `json:"workload_ref"`
	NetworkDigest string               `json:"network_digest"`
	WebAccess     RuntimeWebAccess     `json:"web_access"`
	ModelProvider *ModelProviderRoute  `json:"model_provider,omitempty"`
	WebRead       *RuntimeWebReadGrant `json:"web_read,omitempty"`
}

// SignRuntimeWebAccessGrant validates bounded claims and signs their JSON bytes with HMAC-SHA256.
// SignRuntimeWebAccessGrant проверяет ограниченные поля и подписывает их JSON-байты через HMAC-SHA256.
func SignRuntimeWebAccessGrant(key []byte, workloadRef, networkDigest string, access RuntimeWebAccess) (string, error) {
	claims := RuntimeWebAccessGrant{Version: runtimeWebAccessGrantVersion, Audience: runtimeProxyAudience,
		WorkloadRef: workloadRef, NetworkDigest: networkDigest, WebAccess: access}
	return signRuntimeProxyClaims(key, claims)
}

// SignRuntimeProxyAccessGrant adds exact model-gateway pins to the existing workload/web grant.
// A nil provider preserves the original payload bytes and built-in Codex transport behavior.
// SignRuntimeProxyAccessGrant добавляет exact model-gateway pins к прежнему workload/web grant.
// Nil provider сохраняет прежние payload bytes и встроенный transport Codex.
func SignRuntimeProxyAccessGrant(key []byte, workloadRef, networkDigest string, access RuntimeWebAccess, provider *ModelProviderConfiguration) (string, error) {
	if provider == nil {
		return SignRuntimeWebAccessGrant(key, workloadRef, networkDigest, access)
	}
	route, err := provider.Route()
	if err != nil {
		return "", err
	}
	claims := RuntimeWebAccessGrant{Version: runtimeWebAccessGrantVersion, Audience: runtimeProxyAudience,
		WorkloadRef: workloadRef, NetworkDigest: networkDigest, WebAccess: access, ModelProvider: &route}
	return signRuntimeProxyClaims(key, claims)
}

// SignRuntimeWebReadGrant signs one exact HTTP(S) target without broad web or model-provider authority.
// The controller calls it only after authorizing the current workload and target.
// SignRuntimeWebReadGrant подписывает один точный HTTP(S)-адрес без общих сетевых полномочий или прав провайдера.
// Контроллер вызывает её после проверки текущего workload и адреса.
func SignRuntimeWebReadGrant(key []byte, workloadRef, networkDigest, rawURL string, now time.Time) (string, error) {
	target, err := ParsePublicWebURL(rawURL)
	if err != nil {
		return "", err
	}
	claims := RuntimeWebAccessGrant{
		Version: runtimeWebAccessGrantVersion, Audience: runtimeWebReadAudience,
		WorkloadRef: workloadRef, NetworkDigest: networkDigest,
		WebAccess: RuntimeWebAccess{Mode: RuntimeWebAccessNone, Rules: []RuntimeWebAccessRule{}},
		WebRead: &RuntimeWebReadGrant{
			URL: target.String(), IssuedAtUnixMilli: now.UnixMilli(),
			ExpiresAtUnixMilli: now.Add(runtimeWebReadTTL).UnixMilli(),
		},
	}
	return signRuntimeProxyClaims(key, claims)
}

// signRuntimeProxyClaims validates the complete bounded claim before signing canonical typed JSON.
// signRuntimeProxyClaims проверяет bounded claim целиком до подписи canonical typed JSON.
func signRuntimeProxyClaims(key []byte, claims RuntimeWebAccessGrant) (string, error) {
	if err := validateRuntimeWebAccessGrant(claims); err != nil || len(key) < 32 {
		return "", errors.New("runtime web access grant input is invalid")
	}
	payload, err := json.Marshal(claims)
	if err != nil || len(payload) > maximumWebAccessGrantBytes {
		return "", errors.New("encode runtime web access grant")
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// VerifyRuntimeWebAccessGrant verifies size, encoding, constant-time MAC, and strict claim shape.
// VerifyRuntimeWebAccessGrant проверяет размер, кодировку, MAC в постоянное время и строгую форму полей.
func VerifyRuntimeWebAccessGrant(key []byte, token string) (RuntimeWebAccessGrant, error) {
	if len(key) < 32 || len(token) == 0 || len(token) > maximumWebAccessGrantBytes*2 {
		return RuntimeWebAccessGrant{}, errors.New("runtime web access grant is invalid")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return RuntimeWebAccessGrant{}, errors.New("runtime web access grant is invalid")
	}
	payload, payloadErr := base64.RawURLEncoding.DecodeString(parts[0])
	signature, signatureErr := base64.RawURLEncoding.DecodeString(parts[1])
	if payloadErr != nil || signatureErr != nil || len(payload) == 0 || len(payload) > maximumWebAccessGrantBytes || len(signature) != sha256.Size {
		return RuntimeWebAccessGrant{}, errors.New("runtime web access grant is invalid")
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(payload)
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return RuntimeWebAccessGrant{}, errors.New("runtime web access grant is invalid")
	}
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.DisallowUnknownFields()
	var claims RuntimeWebAccessGrant
	if decoder.Decode(&claims) != nil || validateRuntimeWebAccessGrant(claims) != nil {
		return RuntimeWebAccessGrant{}, errors.New("runtime web access grant is invalid")
	}
	if claims.WebRead != nil {
		canonical, err := json.Marshal(claims)
		if err != nil || !bytes.Equal(payload, canonical) {
			return RuntimeWebAccessGrant{}, errors.New("runtime web access grant is invalid")
		}
	}
	return claims, nil
}

// validateRuntimeWebAccessGrant rejects wrong audience, workload, digest, or access policy.
// validateRuntimeWebAccessGrant отклоняет неверные audience, нагрузку, дайджест или политику доступа.
func validateRuntimeWebAccessGrant(claims RuntimeWebAccessGrant) error {
	if claims.Version != runtimeWebAccessGrantVersion ||
		claims.WorkloadRef == "" || len(claims.WorkloadRef) > 512 ||
		len(claims.NetworkDigest) != sha256.Size*2 || strings.ToLower(claims.NetworkDigest) != claims.NetworkDigest ||
		validateRuntimeWebAccess(claims.WebAccess) != nil || claims.ModelProvider != nil && claims.ModelProvider.Validate() != nil {
		return errors.New("runtime web access grant claims are invalid")
	}
	if _, err := hex.DecodeString(claims.NetworkDigest); err != nil {
		return errors.New("runtime web access grant digest is invalid")
	}
	if claims.WebRead == nil && claims.Audience == runtimeProxyAudience {
		return nil
	}
	if claims.WebRead == nil || claims.Audience != runtimeWebReadAudience ||
		claims.ModelProvider != nil || claims.WebAccess.Mode != RuntimeWebAccessNone ||
		claims.NetworkDigest == strings.Repeat("0", sha256.Size*2) || claims.WebRead.validTarget() == nil {
		return errors.New("runtime web access grant claims are invalid")
	}
	return nil
}

// isPublic selects the two managed web profiles with optional exclusions.
// isPublic выбирает два режима управляемой публичной сети с возможностью исключений.
func (access RuntimeWebAccess) isPublic() bool {
	return access.Mode == RuntimeWebAccessFullPublic || access.Mode == RuntimeWebAccessPublicReadOnly
}

// RuntimeWebAccessAllowsHost checks a domain rule or unrestricted public-mode host access.
// RuntimeWebAccessAllowsHost проверяет доменное правило или доступ к хосту в полном публичном режиме.
func RuntimeWebAccessAllowsHost(access RuntimeWebAccess, hostname string) bool {
	hostname = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(hostname), "."))
	if strings.Contains(hostname, "*") || !validRuntimeDomainPattern(hostname) {
		return false
	}
	if access.isPublic() {
		for _, domain := range access.ExcludedDomains {
			if runtimeDomainMatches(domain, hostname) {
				return false
			}
		}
		return true
	}
	return runtimeWebAccessRule(access, hostname) != nil
}

// RuntimeWebAccessAllowsRequest checks the exact HTTP method after managed proxy TLS termination;
// checking only the CONNECT hostname would turn read-only access into an unrestricted tunnel.
// RuntimeWebAccessAllowsRequest проверяет точный HTTP-метод после TLS-терминации управляемым proxy;
// проверка лишь CONNECT-хоста превратила бы режим чтения в неограниченный туннель.
func RuntimeWebAccessAllowsRequest(access RuntimeWebAccess, hostname, method string) bool {
	method = strings.ToUpper(strings.TrimSpace(method))
	if access.isPublic() {
		return RuntimeWebAccessAllowsHost(access, hostname) && containsString(runtimeWebAccessMethods(access.Mode), method)
	}
	rule := runtimeWebAccessRule(access, hostname)
	if rule == nil {
		return false
	}
	return containsString(rule.HTTPMethods, method)
}

// runtimeWebAccessRule selects an exact, one-level, or recursive domain rule after normalization.
// runtimeWebAccessRule выбирает точное, одноуровневое или рекурсивное доменное правило после нормализации.
func runtimeWebAccessRule(access RuntimeWebAccess, hostname string) *RuntimeWebAccessRule {
	hostname = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(hostname), "."))
	if !validRuntimeDomainPattern(hostname) {
		return nil
	}
	if access.Mode != RuntimeWebAccessAllowlistReadOnly && access.Mode != RuntimeWebAccessAllowlistFull {
		return nil
	}
	for index := range access.Rules {
		rule := &access.Rules[index]
		if runtimeDomainMatches(rule.DomainPattern, hostname) {
			return rule
		}
	}
	return nil
}

// runtimeDomainMatches tests a normalized host against a validated exact or scoped DNS pattern.
// runtimeDomainMatches сравнивает нормализованный узел с проверенным именем или шаблоном поддоменов.
func runtimeDomainMatches(pattern, hostname string) bool {
	if strings.HasPrefix(pattern, "**.") {
		suffix := strings.TrimPrefix(pattern, "**.")
		return hostname == suffix || strings.HasSuffix(hostname, "."+suffix)
	}
	if strings.HasPrefix(pattern, "*.") {
		prefix, found := strings.CutSuffix(hostname, strings.TrimPrefix(pattern, "*"))
		return found && prefix != "" && !strings.Contains(prefix, ".")
	}
	return pattern == hostname
}
