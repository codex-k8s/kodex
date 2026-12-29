package runtimecontract

import (
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// localModelPathPattern keeps each canonical segment readable by the Control Center review form.
// localModelPathPattern разрешает только те сегменты пути, которые читает форма проверки в Control Center.
var localModelPathPattern = regexp.MustCompile(`^(/[a-zA-Z0-9_~-][a-zA-Z0-9._~-]*)*$`)

// IsLocalModelProviderURL recognizes an explicit LAN endpoint. DNS names still require approved private pins.
// IsLocalModelProviderURL распознаёт явный локальный адрес. Для DNS нужны также согласованные частные IP.
func IsLocalModelProviderURL(value string) bool {
	if !strings.HasPrefix(value, "http://") || len(value) > 512 || strings.ContainsAny(value, "%\\?#;\r\n\t\x00") {
		return false
	}
	u, err := url.Parse(value)
	if err != nil || u.User != nil || u.Opaque != "" || u.RawPath != "" || u.String() != value || !localModelPathPattern.MatchString(u.Path) {
		return false
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	host := u.Hostname()
	if err != nil || port == 0 || u.Host != host+":"+strconv.FormatUint(port, 10) {
		return false
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Is4() && ip.IsPrivate()
	}
	if !validRuntimeDomainPattern(host) || strings.Contains(host, "*") {
		return false
	}
	if first := host[strings.LastIndexByte(host, '.')+1]; first < 'a' || first > 'z' {
		return false
	}
	for _, suffix := range []string{"localhost", "svc", "cluster.local", "arpa", "onion", "invalid", "localhost.localdomain", "metadata.google.internal"} {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return false
		}
	}
	return true
}

// validProviderPins prevents a locally approved route from dialing a public or substituted address.
// validProviderPins запрещает локальному маршруту выход на публичный или подменённый адрес.
func validProviderPins(base string, pins []string) bool {
	if !ValidOperatorAddressPins(pins) {
		return false
	}
	if !IsLocalModelProviderURL(base) {
		return true
	}
	endpoint, _ := url.Parse(base)
	literal, _ := netip.ParseAddr(endpoint.Hostname())
	for _, pin := range pins {
		p, _ := netip.ParsePrefix(pin)
		if !p.Addr().Is4() || !p.Addr().IsPrivate() || (literal.IsValid() && p.Addr() != literal) {
			return false
		}
	}
	return true
}

// ProxyHostname binds CONNECT and TLS to one approved route without resolving its internal alias.
// ProxyHostname связывает CONNECT и TLS с одним согласованным маршрутом без DNS для служебного имени.
func (route ModelProviderRoute) ProxyHostname() string {
	if route.Validate() != nil {
		return ""
	}
	if IsLocalModelProviderURL(route.BaseURL) {
		return route.ConfigurationSHA256[:32] + ".model.invalid"
	}
	u, _ := url.Parse(route.BaseURL)
	return u.Hostname()
}

// ProxyBaseURL keeps credentials inside TLS up to the gateway even for a LAN HTTP destination.
// ProxyBaseURL сохраняет TLS до шлюза даже при обращении к локальному HTTP-серверу.
func (config ModelProviderConfiguration) ProxyBaseURL() string {
	if !IsLocalModelProviderURL(config.BaseURL) {
		return config.BaseURL
	}
	route, err := config.Route()
	if err != nil {
		return ""
	}
	u, _ := url.Parse(config.BaseURL)
	return "https://" + route.ProxyHostname() + u.Path
}

// ValidModelCharacteristics accepts only bounded optional provider claims. They confer no execution rights.
// ValidModelCharacteristics ограничивает необязательные характеристики провайдера. Они не дают права на запуск.
func ValidModelCharacteristics(context, output *int32, inputModalities, outputModalities []string) bool {
	for _, n := range []*int32{context, output} {
		if n != nil && (*n < 1 || *n > MaximumModelContextWindowTokens) {
			return false
		}
	}
	for _, values := range [][]string{inputModalities, outputModalities} {
		seen := map[string]bool{}
		for _, v := range values {
			if seen[v] {
				return false
			}
			switch v {
			case "text", "image", "audio", "video", "file":
				seen[v] = true
			default:
				return false
			}
		}
	}
	return context == nil || output == nil || *output <= *context
}
