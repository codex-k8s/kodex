package policy

import (
	"errors"
	"net/url"
	"slices"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// ModelProviderAccess adds exact operator-pinned destinations to the broker listener. The embedded
// base retains its original identity for the other listeners and their owner projections.
// ModelProviderAccess добавляет закреплённые оператором адресаты слушателю брокера. Вложенная
// базовая политика сохраняет свой отпечаток для других слушателей и их проекций владельцев.
type ModelProviderAccess struct {
	*Active
	routes map[string][]runtimecontract.ModelProviderRoute
}

// NewModelProviderAccess validates the independent catalog and stores a detached route index. It
// does not modify the base allowlist or issue runtime grants.
// NewModelProviderAccess проверяет независимый каталог и сохраняет отдельный индекс маршрутов.
// Функция не меняет базовый список адресатов и не выдаёт допуски исполнения.
func NewModelProviderAccess(base *Active, catalog *runtimecontract.ModelProviderCatalog) (*ModelProviderAccess, error) {
	if base == nil || base.profile != nil || catalog == nil || catalog.Validate() != nil {
		return nil, errors.New("model provider policy input is invalid")
	}
	result := &ModelProviderAccess{Active: base, routes: make(map[string][]runtimecontract.ModelProviderRoute, len(catalog.Providers))}
	for _, provider := range catalog.Providers {
		route, err := provider.Route()
		if err != nil {
			return nil, err
		}
		endpoint, err := url.Parse(route.BaseURL)
		if err != nil {
			return nil, errors.New("model provider endpoint is invalid")
		}
		host := endpoint.Hostname()
		result.routes[host] = append(result.routes[host], route)
	}
	return result, nil
}

// Allows admits a broker CONNECT to either a base destination or a catalog host with literal TLS
// address pins. The broker dial path uses ModelProviderRoute before attempting any DNS lookup.
// Allows допускает CONNECT брокера к базовому адресату либо хосту каталога с точными IP для TLS.
// Слушатель брокера проверяет ModelProviderRoute до любых попыток разрешения DNS.
func (access *ModelProviderAccess) Allows(host string, port int) bool {
	return access.Active.Allows(host, port) || port == 443 && len(access.routes[host]) != 0
}

// ModelProviderRoute returns detached literal pins for the broker. All routes on the same host have
// the same address set as required by the catalog contract.
// ModelProviderRoute возвращает отдельную копию точных IP для брокера. У маршрутов одного хоста
// совпадает набор адресов по контракту каталога.
func (access *ModelProviderAccess) ModelProviderRoute(host string) *runtimecontract.ModelProviderRoute {
	routes := access.routes[host]
	if len(routes) == 0 {
		return nil
	}
	route := routes[0]
	route.AddressCIDRs = slices.Clone(route.AddressCIDRs)
	return &route
}

// MatchesModelProviderRoute verifies the entire signed route against one entry for the requested host.
// MatchesModelProviderRoute сверяет весь подписанный маршрут с одной записью для запрошенного хоста.
func (access *ModelProviderAccess) MatchesModelProviderRoute(host string, claim *runtimecontract.ModelProviderRoute) bool {
	if claim == nil {
		return false
	}
	for _, route := range access.routes[host] {
		if route.ConfigurationSHA256 == claim.ConfigurationSHA256 && route.BaseURL == claim.BaseURL &&
			route.API == claim.API && slices.Equal(route.AddressCIDRs, claim.AddressCIDRs) {
			return true
		}
	}
	return false
}
