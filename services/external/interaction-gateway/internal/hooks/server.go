package hooks

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/httpserver"
	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/libs/go/serviceruntime"
)

// serverName binds the installation certificate to the single public ingress backend.
// serverName связывает сертификат установки с единственной внутренней целью публичного прокси.
const serverName = "interaction-gateway.kodex-system.svc.cluster.local"

// ingressName identifies the public proxy only after validating its complete client chain.
// ingressName определяет публичный прокси только после проверки полной клиентской цепочки.
const ingressName = "kodex-public-ingress"

// errTLS avoids exposing projected file names or certificate diagnostics on handshake failure.
// errTLS исключает раскрытие путей проекций и диагностики сертификатов при сбое соединения.
var errTLS = errors.New("interaction HTTPS credentials are invalid")

// Config contains only deployment-owned paths, public origin and bounded worker deadlines.
// Config содержит только пути из развёртывания, публичный адрес и ограниченные сроки работы.
type Config struct {
	Origin, Certificate, Key, CA      string
	OperationTimeout, ShutdownTimeout time.Duration
}

// credentials checks the currently projected generation at startup and on each handshake.
// credentials проверяет текущее поколение проекций при запуске и установке каждого соединения.
func (c Config) credentials(hello *tls.ClientHelloInfo) (*tls.Config, error) {
	if hello != nil && hello.ServerName != serverName {
		return nil, errTLS
	}
	pair, err := tls.LoadX509KeyPair(c.Certificate, c.Key)
	if err != nil || pair.Leaf == nil {
		return nil, errTLS
	}
	pem, err := os.ReadFile(c.CA)
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		return nil, errTLS
	}
	chain := x509.NewCertPool()
	for _, der := range pair.Certificate[1:] {
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			return nil, errTLS
		}
		chain.AddCert(cert)
	}
	if _, err = pair.Leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: chain, DNSName: serverName}); err != nil {
		return nil, errTLS
	}
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}, ClientAuth: tls.RequireAndVerifyClientCert,
		ClientCAs: roots, SessionTicketsDisabled: true, NextProtos: []string{"http/1.1"},
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.VerifiedChains) == 0 || state.PeerCertificates[0].Subject.CommonName != ingressName {
				return errTLS
			}
			return nil
		}}, nil
}

// Worker validates mTLS before readiness, then serves bounded requests and joins handlers before client closure.
// Worker проверяет mTLS до готовности, затем ограничивает приём и дожидается обработчиков до закрытия клиента.
func Worker(listener net.Listener, c Config, owner cp.InteractionWorkServiceClient, ready *serviceruntime.Readiness) (serviceruntime.Worker, error) {
	if integrationpackage.ValidateTelegramPublicOrigin(c.Origin) != nil || owner == nil || ready == nil {
		return nil, errors.New("interaction HTTPS dependencies are invalid")
	}
	if _, err := c.credentials(nil); err != nil {
		return nil, err
	}
	gate, err := httpserver.NewRequestGate(handler{owner: owner, origin: c.Origin, timeout: c.OperationTimeout, ready: ready}, 16)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context) error {
		server := &http.Server{
			Handler: gate, BaseContext: func(net.Listener) context.Context { return ctx },
			TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, GetConfigForClient: c.credentials},
			ErrorLog:  log.New(io.Discard, "", 0), MaxHeaderBytes: 16 << 10,
			ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15*time.Second + c.OperationTimeout, IdleTimeout: 30 * time.Second,
		}
		err := httpserver.ShutdownWorker(func() error { return server.ServeTLS(listener, "", "") }, func(shutdown context.Context) error {
			return errors.Join(gate.Close(), server.Shutdown(shutdown))
		}, c.ShutdownTimeout/2)(ctx)
		if !gate.Closed() {
			err = errors.Join(err, gate.Close())
		}
		join, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.ShutdownTimeout/2)
		defer cancel()
		return errors.Join(err, server.Close(), gate.Wait(join))
	}, nil
}
