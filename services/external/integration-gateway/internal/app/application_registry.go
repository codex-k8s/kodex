package app

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/sshcompose"
)

// applicationRegistry fixes both the in-cluster endpoint and the only admitted repository.
// applicationRegistry закрепляет внутреннюю точку доступа и единственный допущенный репозиторий.
const applicationRegistry = "kodex-image-registry.kodex-system.svc.cluster.local:5000"

// applicationRegistryRepository is excluded from node and ordinary role-image pull profiles.
// applicationRegistryRepository исключён из прав узлов и обычного чтения образов ролей.
const applicationRegistryRepository = "kodex/applications"

// applicationReadDirectory contains only this reader's rotating client identity and dedicated registry roots.
// applicationReadDirectory содержит только сменяемую идентичность читателя и доверенные корни реестра.
const applicationReadDirectory = "/var/run/secrets/kodex/integration-gateway/application-read/"

// openApplicationRegistry reopens projected credentials per object without environment proxies or redirects.
// openApplicationRegistry открывает выделенные реквизиты для каждого объекта без прокси окружения и перенаправлений.
func openApplicationRegistry(ctx context.Context, path string) (io.ReadCloser, error) {
	pair, err := tls.LoadX509KeyPair(applicationReadDirectory+"tls.crt", applicationReadDirectory+"tls.key")
	if err != nil || pair.Leaf == nil || pair.Leaf.Subject.CommonName != "integration-gateway-application-read" {
		return nil, sshcompose.ErrorInvalid
	}
	roots := x509.NewCertPool()
	ca, err := os.ReadFile(applicationReadDirectory + "ca.pem")
	if err != nil || !roots.AppendCertsFromPEM(ca) {
		return nil, sshcompose.ErrorInvalid
	}
	raw, err := os.ReadFile(applicationReadDirectory + "config.json")
	defer clear(raw)
	var credentials struct {
		Auths map[string]struct{ Auth string }
	}
	if err != nil || len(raw) > 1<<20 || json.Unmarshal(raw, &credentials) != nil || len(credentials.Auths) != 1 {
		return nil, sshcompose.ErrorInvalid
	}
	auth := credentials.Auths[applicationRegistry].Auth
	data, err := base64.StdEncoding.Strict().DecodeString(auth)
	defer clear(data)
	if err != nil || len(data) == 0 || len(data) > 4096 || base64.StdEncoding.EncodeToString(data) != auth {
		return nil, sshcompose.ErrorInvalid
	}
	transport := &http.Transport{DisableCompression: true, DisableKeepAlives: true, MaxResponseHeaderBytes: 32768, TLSHandshakeTimeout: 3 * time.Second, ResponseHeaderTimeout: 4 * time.Second,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, Certificates: []tls.Certificate{pair}, ServerName: strings.Split(applicationRegistry, ":")[0]}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+applicationRegistry+"/v2/"+path, nil)
	if err != nil {
		return nil, sshcompose.ErrorInvalid
	}
	req.Header.Set("Authorization", "Basic "+auth)
	req.Header.Set("Accept", "application/vnd.oci.image.index.v1+json, application/vnd.oci.image.manifest.v1+json, application/octet-stream")
	response, err := transport.RoundTrip(req)
	if err != nil {
		return nil, sshcompose.ErrorInvalid
	}
	if response.StatusCode != http.StatusOK || response.ContentLength > sshcompose.MaximumApplicationBytes || response.Header.Get("Content-Encoding") != "" {
		_ = response.Body.Close()
		return nil, sshcompose.ErrorInvalid
	}
	return response.Body, nil
}

// checkApplicationRegistry validates the actual mTLS and credential path before enabling the consumer.
// checkApplicationRegistry проверяет штатный путь mTLS и реквизитов до запуска потребителя.
func checkApplicationRegistry(timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	body, err := openApplicationRegistry(ctx, "")
	if err != nil {
		return err
	}
	return body.Close()
}

// applicationReader checks the pinned admission for every object and keeps authorization fresh on long layers.
// applicationReader сверяет допуск для каждого объекта и продлевает права при чтении больших слоёв.
func (worker *sshComposeWorker) applicationReader(binding *cp.SSHComposeLeaseBinding, snapshot sshcompose.Snapshot) sshcompose.ApplicationBlobReader {
	return func(ctx context.Context, manifest bool, digest string) (io.ReadCloser, error) {
		sum, ok := strings.CutPrefix(digest, "sha256:")
		if !ok || len(sum) != 64 || strings.ToLower(sum) != sum || snapshot.Application == nil {
			return nil, sshcompose.ErrorInvalid
		}
		if _, err := hex.DecodeString(sum); err != nil {
			return nil, sshcompose.ErrorInvalid
		}
		verify := func() (time.Time, error) {
			bounded, cancel := context.WithTimeout(ctx, worker.config.RequestTimeout)
			defer cancel()
			response, err := worker.control.ApplicationReleases.ReadApplicationRelease(bounded, &cp.ReadApplicationReleaseRequest{Binding: binding})
			r := response.GetReceipt()
			if err != nil || response.GetTransferExpiresAt() == nil || response.GetTransferExpiresAt().CheckValid() != nil || r.GetState() != "READY" || r.GetReleaseRef() != snapshot.ApplicationReleaseRef || r.GetManifestDigest() != snapshot.Application.ManifestDigest ||
				r.GetAdmissionSha256() != snapshot.Application.AdmissionSHA256 || r.GetInputSha256() != snapshot.Application.InputSHA256 || r.GetPlatform() != sshcompose.ApplicationPlatform ||
				r.GetPromotedReference() != applicationRegistry+"/"+applicationRegistryRepository+"@"+snapshot.Application.ManifestDigest {
				return time.Time{}, sshcompose.ErrorInvalid
			}
			return response.GetTransferExpiresAt().AsTime(), nil
		}
		end, err := verify()
		if err != nil || !end.After(time.Now()) {
			return nil, sshcompose.ErrorInvalid
		}
		kind := "blobs"
		if manifest {
			kind = "manifests"
		}
		transfer, cancel := context.WithCancel(ctx)
		timer := time.AfterFunc(time.Until(end), cancel)
		reader, err := openApplicationRegistry(transfer, applicationRegistryRepository+"/"+kind+"/"+digest)
		if err != nil {
			timer.Stop()
			cancel()
			return nil, err
		}
		return &applicationObject{body: reader, deadline: end, ctx: transfer, cancel: cancel, timer: timer, verify: verify}, nil
	}
}

// applicationObject stops a blocked read at the last confirmed expiry and never resumes a cancelled stream.
// applicationObject прерывает зависшее чтение в подтверждённый срок и не возобновляет отменённый поток.
type applicationObject struct {
	body     io.ReadCloser
	ctx      context.Context
	deadline time.Time
	cancel   context.CancelFunc
	timer    *time.Timer
	verify   func() (time.Time, error)
}

// Read checks authorization again before handing a new fragment to SSH.
// Read проверяет полномочия ещё раз перед выдачей нового фрагмента в SSH.
func (o *applicationObject) Read(b []byte) (int, error) {
	if o.ctx.Err() != nil || !o.deadline.After(time.Now()) {
		return 0, sshcompose.ErrorInvalid
	}
	if time.Until(o.deadline) < 4*time.Second {
		end, err := o.verify()
		if err != nil || !end.After(time.Now()) || !o.timer.Reset(time.Until(end)) {
			o.cancel()
			return 0, sshcompose.ErrorInvalid
		}
		o.deadline = end
	}
	n, err := o.body.Read(b)
	if o.ctx.Err() != nil || !o.deadline.After(time.Now()) {
		return 0, sshcompose.ErrorInvalid
	}
	return n, err
}

// Close releases both the registry connection and the expiry watcher for this exact object.
// Close освобождает соединение реестра и таймер выдачи именно этого объекта.
func (o *applicationObject) Close() error {
	o.timer.Stop()
	o.cancel()
	return o.body.Close()
}
