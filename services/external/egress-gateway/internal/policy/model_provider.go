package policy

import (
	"errors"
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
	local  map[string]runtimecontract.ModelProviderRoute
}

// NewModelProviderAccess validates the independent catalog and stores a detached route index. It
// does not modify the base allowlist or issue runtime grants.
// NewModelProviderAccess проверяет независимый каталог и сохраняет отдельный индекс маршрутов.
// Функция не меняет базовый список адресатов и не выдаёт допуски исполнения.
func NewModelProviderAccess(base *Active, catalog *runtimecontract.ModelProviderCatalog) (*ModelProviderAccess, error) {
	if base == nil || base.profile != nil || catalog == nil || catalog.Validate() != nil {
		return nil, errors.New("model provider policy input is invalid")
	}
	result := &ModelProviderAccess{Active: base, routes: make(map[string][]runtimecontract.ModelProviderRoute, len(catalog.Providers)), local: make(map[string]runtimecontract.ModelProviderRoute)}
	for _, provider := range catalog.Providers {
		route, err := provider.Route()
		if err != nil {
			return nil, err
		}
		host := route.ProxyHostname()
		if _, exists := result.local[host]; exists || host == "" {
			return nil, errors.New("model provider proxy hostname is invalid")
		}
		if runtimecontract.IsLocalModelProviderURL(route.BaseURL) {
			if len(result.routes[host]) != 0 || base.Allows(host, 443) {
				return nil, errors.New("local model provider alias conflicts with a TLS destination")
			}
			result.local[host] = route
			continue
		}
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

// HasLocalModelProviders enables the isolated broker listener only for an installed local route.
// HasLocalModelProviders включает отдельный вход брокера только при наличии локального маршрута.
func (access *ModelProviderAccess) HasLocalModelProviders() bool {
	return access != nil && len(access.local) != 0
}

// LocalModelProviderRoute selects a detached HTTP route by its internal TLS name only.
// LocalModelProviderRoute выдаёт копию HTTP-маршрута только по его внутреннему TLS-имени.
func (access *ModelProviderAccess) LocalModelProviderRoute(host string) *runtimecontract.ModelProviderRoute {
	route, found := access.local[host]
	if !found {
		return nil
	}
	route.AddressCIDRs = slices.Clone(route.AddressCIDRs)
	return &route
}

// MatchesModelProviderRoute verifies the entire signed route against one entry for the requested host.
// MatchesModelProviderRoute сверяет весь подписанный маршрут с одной записью для запрошенного хоста.
func (access *ModelProviderAccess) MatchesModelProviderRoute(host string, claim *runtimecontract.ModelProviderRoute) bool {
	if claim == nil {
		return false
	}
	routes := access.routes[host]
	if local, ok := access.local[host]; ok {
		routes = []runtimecontract.ModelProviderRoute{local}
	}
	for _, route := range routes {
		if route.ConfigurationSHA256 == claim.ConfigurationSHA256 && route.BaseURL == claim.BaseURL &&
			route.API == claim.API && slices.Equal(route.AddressCIDRs, claim.AddressCIDRs) {
			return true
		}
	}
	return false
}
