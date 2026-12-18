// Package clamavsettings owns the installation's editable ClamAV settings and updater projection.
package clamavsettings

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	corev1 "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
)

// Fixed names separate the mutable owner configuration from Git-managed bootstrap and egress policy.
// Фиксированные имена отделяют редактируемую настройку владельца от Git bootstrap и egress policy.
const (
	Namespace            = "kodex-system"
	ConfigMap            = "clamav-owner-settings"
	Directory            = "/etc/kodex-clamav-owner"
	settingsKey          = "settings.json"
	updaterKey           = "freshclam.conf"
	officialMirror       = "https://database.clamav.net"
	maximumSettingsBytes = 4096

	// MaximumFileMib defaults installations without saved limits to the upload transport capacity.
	// MaximumFileMib задаёт предел транспорта для установок без сохранённого ограничения файла.
	MaximumFileMib = int32(platformrepo.MaximumArtifactBytes >> 20)
	// MaximumDeliveryMib bounds active-session attachments by the delivery protocol capacity.
	// MaximumDeliveryMib ограничивает вложения активной сессии вместимостью протокола доставки.
	MaximumDeliveryMib = int32(runtimecontract.MaximumSessionDeliveryAttachmentBytes >> 20)
)

// URL labels and path segments admit only unambiguous HTTPS hostnames and simple mirror paths.
// Правила URL допускают однозначное DNS-имя и простые сегменты пути HTTPS зеркала.
var (
	dnsLabel   = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	mirrorPath = regexp.MustCompile(`^(?:/[A-Za-z0-9._~-]+)*$`)
)

// record pins one desired settings version and an immediately replayable owner mutation.
// record закрепляет ревизию ожидаемых настроек и квитанцию последнего изменения владельца.
type record struct {
	entity.ArtifactScanningSpec
	Version      int64  `json:"version"`
	LastKey      string `json:"lastKey,omitempty"`
	PriorVersion int64  `json:"priorVersion,omitempty"`
}

// Store reads effective settings via a Kubernetes volume and updates only one named ConfigMap.
// Store читает настройки с Kubernetes volume и изменяет единственный именованный ConfigMap.
type Store struct {
	client    corev1.ConfigMapInterface
	directory string
	bootstrap record
	mirrors   []string
}

// InCluster configures the optional UI-owned profile. The first allowlisted URL seeds a fresh install.
// InCluster настраивает опциональный UI-профиль. Первый URL в allowlist задаёт начальное зеркало.
func InCluster(mirrors, mode string, timeout, requestTimeout time.Duration) (*Store, error) {
	config, err := rest.InClusterConfig()
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	config.Timeout = requestTimeout
	client, err := corev1.NewForConfig(config)
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	return newStore(client.ConfigMaps(Namespace), Directory, mirrors, mode, timeout)
}

// newStore validates installation input before enabling management for any user.
// newStore проверяет входы установки до включения управления для пользователей.
func newStore(client corev1.ConfigMapInterface, directory, mirrors, mode string, timeout time.Duration) (*Store, error) {
	allowed := strings.Split(mirrors, ",")
	if len(allowed) > 16 || (!filepath.IsAbs(directory) || filepath.Clean(directory) != directory) {
		return nil, errs.ErrInvalid
	}
	for i, mirror := range allowed {
		if !validMirror(mirror) || slices.Contains(allowed[:i], mirror) {
			return nil, errs.ErrInvalid
		}
	}
	if mode != "required" {
		return nil, errs.ErrInvalid
	}
	bootstrap := entity.ArtifactScanningSpec{
		MirrorURL: allowed[0], ArtifactMode: mode, ScanTimeoutSeconds: int32(timeout / time.Second),
		FileSizeLimitMib: MaximumFileMib, DeliverySizeLimitMib: MaximumDeliveryMib,
	}
	if timeout < time.Second || timeout > time.Minute || !validSpec(bootstrap, allowed) || client == nil {
		return nil, errs.ErrInvalid
	}
	return &Store{client: client, directory: directory, bootstrap: record{ArtifactScanningSpec: bootstrap, Version: 1}, mirrors: allowed}, nil
}

// validMirror rejects IPs, credentials, query, fragments, encoded paths and nondefault ports.
// validMirror отклоняет IP, credentials, query, fragments, закодированные пути и сторонний порт.
func validMirror(raw string) bool {
	if len(raw) > 512 {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.Host != parsed.Hostname() ||
		len(parsed.Host) > 253 || net.ParseIP(parsed.Host) != nil || parsed.User != nil || parsed.ForceQuery ||
		parsed.RawQuery != "" || parsed.Fragment != "" || parsed.RawPath != "" || parsed.String() != raw ||
		!mirrorPath.MatchString(parsed.Path) || (parsed.Path != "" && path.Clean(parsed.Path) != parsed.Path) {
		return false
	}
	labels := strings.Split(parsed.Host, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	return raw == "https://"+parsed.Host+parsed.Path
}

// preserveLimits resolves unspecified fields from the installation defaults on legacy reads or from the current revision on updates.
// preserveLimits подставляет для пропущенных полей исходные лимиты при чтении старых записей и действующие лимиты при изменении.
func preserveLimits(spec *entity.ArtifactScanningSpec, previous entity.ArtifactScanningSpec) {
	if spec.FileSizeLimitMib == 0 {
		spec.FileSizeLimitMib = previous.FileSizeLimitMib
	}
	if spec.DeliverySizeLimitMib == 0 {
		spec.DeliverySizeLimitMib = previous.DeliverySizeLimitMib
	}
}

// validSpec validates the resolved file budgets alongside the operator allowlist and scanner timeout.
// validSpec проверяет итоговые пределы файлов, список зеркал оператора и срок проверки.
func validSpec(spec entity.ArtifactScanningSpec, allowed []string) bool {
	return slices.Contains(allowed, spec.MirrorURL) && (spec.ArtifactMode == "required" || spec.ArtifactMode == "disabled") &&
		spec.ScanTimeoutSeconds >= 1 && spec.ScanTimeoutSeconds <= 60 &&
		spec.FileSizeLimitMib >= 1 && spec.FileSizeLimitMib <= MaximumFileMib &&
		spec.DeliverySizeLimitMib >= 1 && spec.DeliverySizeLimitMib <= MaximumDeliveryMib
}

// decode applies identical validation to the desired resource and each local effective read.
// decode применяет одинаковые правила к сохранённому ресурсу и к каждому чтению проекции.
func (store *Store) decode(raw []byte) (record, error) {
	var current record
	var fields map[string]json.RawMessage
	if len(raw) > maximumSettingsBytes || internalrpcauth.DecodeStrictJSON(raw, &current) != nil || json.Unmarshal(raw, &fields) != nil ||
		string(fields["fileSizeLimitMib"]) == "null" || string(fields["deliverySizeLimitMib"]) == "null" {
		return record{}, errs.ErrUnavailable
	}
	preserveLimits(&current.ArtifactScanningSpec, store.bootstrap.ArtifactScanningSpec)
	if !validMirror(current.MirrorURL) || !validSpec(current.ArtifactScanningSpec, []string{current.MirrorURL}) || current.Version < 2 || current.Version != current.PriorVersion+1 ||
		len(current.LastKey) != 64 {
		return record{}, errs.ErrUnavailable
	}
	if _, err := hex.DecodeString(current.LastKey); err != nil {
		return record{}, errs.ErrUnavailable
	}
	return current, nil
}

// effective returns bootstrap only before the first projected publication. Corrupt input fails closed.
// effective использует bootstrap до первой проекции. Повреждённые настройки закрыто отклоняются.
func (store *Store) effective() (record, error) {
	file, err := os.Open(path.Join(store.directory, settingsKey))
	if errors.Is(err, os.ErrNotExist) {
		return store.bootstrap, nil
	}
	if err != nil {
		return record{}, errs.ErrUnavailable
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maximumSettingsBytes+1))
	if err != nil {
		return record{}, errs.ErrUnavailable
	}
	return store.decode(raw)
}

// Effective returns the settings used for this local scan; it makes no Kubernetes API request.
// Effective возвращает настройки локальной проверки без запроса к Kubernetes API.
func (store *Store) Effective() (entity.ArtifactScanningSpec, error) {
	current, err := store.effective()
	return current.ArtifactScanningSpec, err
}

// desired verifies the two atomic projections match and rejects manual partial drift.
// desired проверяет согласованность двух ключей одной проекции и отклоняет частичный дрейф.
func (store *Store) desired(data map[string]string) (record, error) {
	content, settingsPresent := data[settingsKey]
	conf, updaterPresent := data[updaterKey]
	if !settingsPresent && !updaterPresent {
		return store.bootstrap, nil
	}
	current, err := store.decode([]byte(content))
	if err != nil || conf != updaterConfig(current.MirrorURL) {
		return record{}, errs.ErrUnavailable
	}
	return current, nil
}

// view reports authoritative desired state and the version observed by the current replica.
// view возвращает ожидаемое состояние и наблюдаемую версию текущей реплики.
func (store *Store) view(current record) entity.ArtifactScanningSettings {
	effective, err := store.effective()
	if err != nil {
		effective.Version = 0
	}
	return entity.ArtifactScanningSettings{ArtifactScanningSpec: current.ArtifactScanningSpec, Version: current.Version, ObservedVersion: effective.Version, Mirrors: slices.Clone(store.mirrors)}
}

// Get reads the exact desired resource. Existing installations without the profile never call it.
// Get читает точный ресурс. Установки без соответствующего профиля не используют эту операцию.
func (store *Store) Get(ctx context.Context) (entity.ArtifactScanningSettings, error) {
	object, err := store.client.Get(ctx, ConfigMap, metav1.GetOptions{})
	if err != nil {
		return entity.ArtifactScanningSettings{}, errs.ErrUnavailable
	}
	current, err := store.desired(object.Data)
	if err != nil {
		return entity.ArtifactScanningSettings{}, err
	}
	return store.view(current), nil
}

// Update compares the owner version and Kubernetes resource version before one atomic write.
// The latest replay is scoped to the authenticated actor, key, expected version and exact fields.
// Update сверяет версии владельца и Kubernetes до одной атомарной записи. Последний повтор
// ограничен проверенным владельцем, ключом, ожидаемой версией и точными полями.
func (store *Store) Update(ctx context.Context, spec entity.ArtifactScanningSpec, version int64, actor, key string) (entity.ArtifactScanningSettings, error) {
	candidate := spec
	preserveLimits(&candidate, store.bootstrap.ArtifactScanningSpec)
	if !validSpec(candidate, store.mirrors) || version < 1 || version >= 9007199254740991 ||
		actor == "" || key == "" || len(key) > 128 || strings.ContainsAny(key, "\r\n\x00") {
		return entity.ArtifactScanningSettings{}, errs.ErrInvalid
	}
	digest := sha256.Sum256([]byte(actor + "\x00" + key))
	mutationKey := hex.EncodeToString(digest[:])
	object, err := store.client.Get(ctx, ConfigMap, metav1.GetOptions{})
	if err != nil {
		return entity.ArtifactScanningSettings{}, errs.ErrUnavailable
	}
	current, err := store.desired(object.Data)
	if err != nil {
		return entity.ArtifactScanningSettings{}, err
	}
	preserveLimits(&spec, current.ArtifactScanningSpec)
	if current.LastKey == mutationKey {
		if current.ArtifactScanningSpec != spec || current.PriorVersion != version {
			return entity.ArtifactScanningSettings{}, errs.ErrConflict
		}
		return store.view(current), nil
	}
	if current.Version != version {
		return entity.ArtifactScanningSettings{}, errs.ErrVersionMismatch
	}
	next := record{ArtifactScanningSpec: spec, Version: version + 1, PriorVersion: version, LastKey: mutationKey}
	encoded, err := json.Marshal(next)
	if err != nil {
		return entity.ArtifactScanningSettings{}, errs.ErrUnavailable
	}
	update := object.DeepCopy()
	if update.Data == nil {
		update.Data = make(map[string]string, 2)
	}
	update.Data[settingsKey] = string(encoded)
	update.Data[updaterKey] = updaterConfig(spec.MirrorURL)
	saved, err := store.client.Update(ctx, update, metav1.UpdateOptions{})
	if apierrors.IsConflict(err) {
		return entity.ArtifactScanningSettings{}, errs.ErrVersionMismatch
	}
	if err != nil {
		return entity.ArtifactScanningSettings{}, errs.ErrUnavailable
	}
	stored, err := store.desired(saved.Data)
	if err != nil || stored != next {
		return entity.ArtifactScanningSettings{}, errs.ErrUnavailable
	}
	return store.view(stored), nil
}

// updaterConfig renders only owned directives. The default retains CDN DNS and scripted updates;
// mirror mode keeps FreshClam's own TLS, database tests and signature verification.
// updaterConfig генерирует только штатные директивы. CDN сохраняет DNS и incremental updates;
// для зеркала FreshClam сохраняет TLS, загрузочную проверку и проверку подписей.
func updaterConfig(mirror string) string {
	source := "DatabaseMirror database.clamav.net\nDNSDatabaseInfo current.cvd.clamav.net\nScriptedUpdates yes\n"
	if mirror != officialMirror {
		source = fmt.Sprintf("PrivateMirror %s\nScriptedUpdates no\n", mirror)
	}
	return "DatabaseDirectory /var/lib/clamav\n" + source +
		"HTTPProxyServer clamav-egress-gateway.kodex-system.svc.cluster.local\nHTTPProxyPort 8080\n" +
		"ConnectTimeout 10\nReceiveTimeout 120\nTestDatabases yes\nLogVerbose no\n"
}
