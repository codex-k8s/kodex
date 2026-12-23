// Package maintenancechannel projects an installation pause onto one independent HTTPS service with a fixed route list.
// Пакет maintenancechannel проецирует паузу установки на отдельный HTTPS-сервис с фиксированными маршрутами.
package maintenancechannel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	apps "k8s.io/api/apps/v1"
	autoscaling "k8s.io/api/autoscaling/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	appclient "k8s.io/client-go/kubernetes/typed/apps/v1"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
)

// Fixed identities keep user input out of Kubernetes resource and key selection.
// Фиксированные имена исключают выбор ресурсов Kubernetes и ключей пользователем.
const (
	gateway    = "control-api-gateway"
	namespace  = "kodex-system"
	name       = "control-maintenance"
	projection = "control-maintenance-window"
	label      = "app.kubernetes.io/name"
	marker     = "kodex.dev/maintenance-channel"
	field      = "check"
)

// pinned rejects mutable tags even on an operator-created template.
// pinned отклоняет изменяемые теги даже на созданном оператором шаблоне.
var pinned = regexp.MustCompile(`^[^@]+/kodex/staff-control-center@sha256:[0-9a-f]{64}$`)

// Store holds namespace-bound clients without any deployment template write path.
// Store хранит клиенты пространства имён без изменения шаблона Deployment.
type Store struct {
	deployments appclient.DeploymentInterface
	maps        coreclient.ConfigMapInterface
}

// InCluster configures bounded API calls using the process identity and the cluster's trusted CA.
// InCluster ограничивает время запросов с идентичностью процесса и доверенным центром сертификации кластера.
func InCluster(timeout time.Duration) (*Store, error) {
	config, err := rest.InClusterConfig()
	if err != nil || timeout <= 0 {
		return nil, errs.ErrUnavailable
	}
	config.Timeout = timeout
	workloads, err := appclient.NewForConfig(config)
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	objects, err := coreclient.NewForConfig(config)
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	return &Store{deployments: workloads.Deployments(namespace), maps: objects.ConfigMaps(namespace)}, nil
}

// managed accepts only an opted-in, tokenless, responder with a loopback gateway with the dedicated projection.
// managed допускает только явно подключённый сервис с локальным шлюзом без токена с выделенной проекцией.
func managed(d, main *apps.Deployment) bool {
	if d == nil || d.Name != name || d.Namespace != namespace || d.UID == "" || d.ResourceVersion == "" || d.DeletionTimestamp != nil ||
		d.Labels[marker] != "v1" || d.Spec.Paused || d.Spec.Replicas == nil || *d.Spec.Replicas < 0 || *d.Spec.Replicas > 1 ||
		d.Spec.Template.Labels[label] != name || d.Spec.Template.Labels[marker] != "v1" {
		return false
	}
	pod := d.Spec.Template.Spec
	if pod.ServiceAccountName != name || pod.AutomountServiceAccountToken == nil || *pod.AutomountServiceAccountToken ||
		pod.HostNetwork || pod.HostPID || pod.HostIPC || !matchesGateway(pod, main) {
		return false
	}
	c := pod.Containers[0]
	if !slices.Equal(c.Command, []string{"/usr/sbin/nginx"}) || !slices.Equal(c.Args, []string{"-c", "/etc/kodex/channel.conf", "-g", "daemon off;"}) ||
		len(c.Env) != 0 || len(c.EnvFrom) != 0 || c.Lifecycle != nil || c.Name != name || !pinned.MatchString(c.Image) || c.ReadinessProbe == nil || c.SecurityContext == nil ||
		c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation ||
		c.SecurityContext.ReadOnlyRootFilesystem == nil || !*c.SecurityContext.ReadOnlyRootFilesystem ||
		(c.SecurityContext.Privileged != nil && *c.SecurityContext.Privileged) {
		return false
	}
	if len(c.VolumeMounts) != 5 || len(c.VolumeDevices) != 0 {
		return false
	}
	paths := map[string]string{"window": "/var/run/window", "config": "/etc/kodex", "tls": "/var/run/channel-tls", "channel-tmp": "/tmp", "gateway-ca": "/var/run/gateway-ca"}
	for _, mount := range c.VolumeMounts {
		if path, ok := paths[mount.Name]; !ok || path != mount.MountPath || mount.SubPath != "" || mount.SubPathExpr != "" || (!mount.ReadOnly && mount.Name != "channel-tmp") {
			return false
		}
		delete(paths, mount.Name)
	}
	for _, v := range pod.Volumes[:5] {
		switch v.Name {
		case "window":
			if v.ConfigMap == nil || v.ConfigMap.Name != projection {
				return false
			}
		case "config":
			if v.ConfigMap == nil || v.ConfigMap.Name != "control-maintenance-config-v4" {
				return false
			}
		case "gateway-ca":
			if v.Secret == nil || v.Secret.SecretName != "control-api-gateway-public-tls-material" || len(v.Secret.Items) != 1 || v.Secret.Items[0].Key != "ca.crt" || v.Secret.Items[0].Path != "ca.crt" {
				return false
			}
		case "tls":
			if v.Secret == nil || v.Secret.SecretName != "control-maintenance-backend-tls" {
				return false
			}
		case "channel-tmp":
			if v.EmptyDir == nil {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// Fingerprint binds a public continuity check to both resource incarnations and the authoritative mode.
// Fingerprint связывает публичную проверку непрерывности с экземплярами обоих ресурсов и версией режима.
func (s *Store) Fingerprint(ctx context.Context, version int64) (string, error) {
	d, m, err := s.read(ctx)
	if err != nil {
		return "", err
	}
	proof := fingerprint(d, m, version)
	if *d.Spec.Replicas != 1 || d.Status.ObservedGeneration != d.Generation || d.Status.AvailableReplicas != 1 ||
		d.Status.UpdatedReplicas != 1 || d.Status.ReadyReplicas != 1 || d.Status.Replicas != 1 || m.Data[field] != proof {
		return "", nil
	}
	return proof, nil
}

// fingerprint has no authentication value and cannot authorize a command or disclose a resource identifier.
// fingerprint не служит авторизацией команд и не раскрывает идентификаторы ресурсов.
func fingerprint(d *apps.Deployment, m *core.ConfigMap, version int64) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("kodex/maintenance/v1/%s/%s/%d", d.UID, m.UID, version)))
	return hex.EncodeToString(sum[:])
}

// read rejects unmanaged or repurposed objects before either projection or observation.
// read отклоняет чужие или перепрофилированные ресурсы до изменения или наблюдения.
func (s *Store) read(ctx context.Context) (*apps.Deployment, *core.ConfigMap, error) {
	d, err := s.deployments.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, nil, errs.ErrUnavailable
	}
	main, err := s.deployments.Get(ctx, gateway, metav1.GetOptions{})
	if err != nil || !managed(d, main) {
		return nil, nil, errs.ErrUnavailable
	}
	m, err := s.maps.Get(ctx, projection, metav1.GetOptions{})
	if err != nil || m == nil || m.Namespace != namespace || m.Name != projection || m.UID == "" || m.ResourceVersion == "" ||
		m.DeletionTimestamp != nil || m.Labels[marker] != "v1" || len(m.BinaryData) != 0 || len(m.Data) != 1 {
		return nil, nil, errs.ErrUnavailable
	}
	if _, ok := m.Data[field]; !ok {
		return nil, nil, errs.ErrUnavailable
	}
	return d, m, nil
}

// Reconcile makes at most one conditional write per observation. Lost replies are resolved on the next read.
// Reconcile выполняет максимум одну условную запись на наблюдение. Потеря ответа разрешается следующим чтением.
func (s *Store) Reconcile(ctx context.Context, enabled bool, version int64) error {
	if version < 1 {
		return errs.ErrInvalid
	}
	d, m, err := s.read(ctx)
	if err != nil {
		return err
	}
	var replicas int32
	stamp := ""
	if enabled {
		replicas = 1
		stamp = fingerprint(d, m, version)
	}
	if *d.Spec.Replicas != replicas && (!enabled || m.Data[field] == stamp) {
		scale := &autoscaling.Scale{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, UID: d.UID, ResourceVersion: d.ResourceVersion}, Spec: autoscaling.ScaleSpec{Replicas: replicas}}
		_, err = s.deployments.UpdateScale(ctx, name, scale, metav1.UpdateOptions{})
	} else if m.Data[field] != stamp {
		changed := m.DeepCopy()
		changed.Data[field] = stamp
		_, err = s.maps.Update(ctx, changed, metav1.UpdateOptions{})
	}
	if err != nil {
		return errs.ErrUnavailable
	}
	return nil
}

// matchesGateway allows only the installed gateway and its issuer with the public port moved to loopback.
// matchesGateway допускает только установленный шлюз и его издателя с переносом публичного порта на локальный адрес.
func matchesGateway(pod core.PodSpec, main *apps.Deployment) bool {
	if main == nil || main.Name != gateway || main.Namespace != namespace || main.DeletionTimestamp != nil || len(pod.Containers) != 3 || len(pod.Volumes) < 5 {
		return false
	}
	want := main.Spec.Template.Spec.DeepCopy()
	if want.ServiceAccountName != gateway || len(want.Containers) != 2 || want.Containers[0].Name != gateway ||
		want.Containers[1].Name != "internal-rpc-authority-issuer" || len(want.InitContainers) != 1 || want.InitContainers[0].Name != "internal-rpc-authority-socket-init" {
		return false
	}
	want.ServiceAccountName = name
	if want.DeprecatedServiceAccount != "" {
		want.DeprecatedServiceAccount = name
	}
	api := &want.Containers[0]
	listener, port := false, false
	for i, e := range api.Env {
		if e.Name == "CONTROL_API_GATEWAY_HTTP_LISTEN" {
			if listener || e.Value != ":8443" || e.ValueFrom != nil {
				return false
			}
			listener = true
			api.Env[i].Value = "127.0.0.1:9443"
		}
	}
	for i, p := range api.Ports {
		if p.Name == "https" {
			if port || p.ContainerPort != 8443 || p.HostPort != 0 {
				return false
			}
			port = true
			api.Ports[i].ContainerPort = 9443
			api.Ports[i].Name = "local-api"
		}
	}
	pod.Containers = pod.Containers[1:]
	pod.Volumes = pod.Volumes[5:]
	return listener && port && reflect.DeepEqual(*want, pod)
}
