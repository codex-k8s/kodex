package integration

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/libs/go/securefile"
)

// managedSearchCA fixes the read-only, independently rotated operator trust bundle.
// managedSearchCA задаёт путь к отдельному обновляемому оператором хранилищу доверенных CA.
const managedSearchCA = "/var/run/config/kodex/integration-gateway/search/ca.crt"

// searchClient reloads the operator CA on each invocation, with no public roots, proxy or redirects.
// searchClient при каждом вызове читает CA оператора и исключает общие корни, прокси и перенаправления.
func searchClient(origin, file string, timeout time.Duration) (*http.Client, error) {
	if !integrationpackage.ManagedSearchOrigin(origin) || timeout <= 0 {
		return nil, errors.New("invalid search service profile")
	}
	pem, err := securefile.Read(file, 1<<20)
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		return nil, errors.New("search service CA is unavailable")
	}
	transport := &http.Transport{
		TLSClientConfig:     &tls.Config{ServerName: strings.TrimPrefix(origin, "https://"), RootCAs: roots, MinVersion: tls.VersionTLS13},
		TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: timeout, DisableKeepAlives: true,
	}
	return &http.Client{Transport: transport, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("search service redirect rejected") }}, nil
}
