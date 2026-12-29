package main

import (
	"fmt"
	"io"
	"net/netip"
	"os"

	"github.com/codex-k8s/kodex/libs/go/mailpolicy"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// main checks the candidate catalog and applies the chosen address policy to the new route.
// main проверяет каталог и применяет выбранную политику адресов к новому маршруту.
func main() {
	if len(os.Args) != 2 || !validRegistrationRoute(os.Stdin, os.Args[1]) {
		fmt.Fprintln(os.Stderr, "Model provider registration route rejected")
		os.Exit(1)
	}
}

// validRegistrationRoute requires an installed route with private HTTP pins or public HTTPS addresses.
// Catalog validation checks every local pin and binds literal hosts before any network access.
// validRegistrationRoute требует установленный маршрут с частными адресами HTTP или публичными HTTPS.
// Валидация каталога проверяет каждый локальный IP и его соответствие адресу из URL до доступа к сети.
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
	if runtimecontract.IsLocalModelProviderURL(route.BaseURL) {
		return route.ValidateRegistrationFields() == nil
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
