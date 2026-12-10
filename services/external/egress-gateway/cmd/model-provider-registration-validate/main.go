package main

import (
	"fmt"
	"io"
	"net/netip"
	"os"

	"github.com/codex-k8s/kodex/libs/go/mailpolicy"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// main validates one complete candidate and applies the public address boundary only to the route being registered.
// main проверяет полный каталог и применяет правило публичных адресов только к регистрируемому маршруту.
func main() {
	if len(os.Args) != 2 || !validRegistrationRoute(os.Stdin, os.Args[1]) {
		fmt.Fprintln(os.Stderr, "Model provider registration route rejected")
		os.Exit(1)
	}
}

// validRegistrationRoute verifies the installed catalog contract and the selected route's public HTTPS
// hostname and exact literal address pins. It does not resolve a hostname or open a connection.
// validRegistrationRoute проверяет контракт установочного каталога, публичное имя HTTPS-хоста
// и точные адресные привязки выбранного маршрута. DNS и сетевые соединения не используются.
func validRegistrationRoute(source io.Reader, definitionKey string) bool {
	raw, err := io.ReadAll(io.LimitReader(source, runtimecontract.MaximumModelProviderCatalogBytes+1))
	if err != nil {
		return false
	}
	catalog, err := runtimecontract.DecodeModelProviderCatalog(raw)
	if err != nil {
		return false
	}
	route, exists := catalog.Provider(definitionKey)
	if !exists {
		return false
	}
	if _, err := runtimecontract.ParseRuntimeWebReadURL(route.BaseURL); err != nil {
		return false
	}
	addresses := make([]netip.Addr, 0, len(route.AddressCIDRs))
	for _, literal := range route.AddressCIDRs {
		prefix, err := netip.ParsePrefix(literal)
		if err != nil {
			return false
		}
		addresses = append(addresses, prefix.Addr())
	}
	return mailpolicy.ValidateAddresses(addresses) == nil
}
