// Package searchservices operates two preinstalled templates using only GET and the scale subresource.
// Пакет searchservices управляет двумя установленными шаблонами только через GET и изменение числа реплик.
package searchservices

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	apps "k8s.io/api/apps/v1"
	autoscaling "k8s.io/api/autoscaling/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	typed "k8s.io/client-go/kubernetes/typed/apps/v1"
	"k8s.io/client-go/rest"
)

// Fixed service identities exclude tenant-supplied names, namespaces and label selectors.
// Имена служб, пространство и метка управления заданы сервером и недоступны для замены клиентом.
const (
	namespace    = "kodex-integrations"
	managedLabel = "integrations.kodex.io/managed"
	search       = "searxng"
	reader       = "crawl4ai"
)

// pinnedImage requires a content-addressed image in every application and initializer.
// pinnedImage требует закреплённый дайджест для каждого контейнера и инициализатора.
var pinnedImage = regexp.MustCompile(`^[^@]+@sha256:[0-9a-f]{64}$`)

// Store holds a namespaced client with no manifest creation or secret operations.
// Store хранит клиент выделенного пространства без операций создания манифестов и чтения секретов.
type Store struct{ deployments typed.DeploymentInterface }

// InCluster uses the control plane workload identity and a bounded Kubernetes timeout.
// InCluster использует идентичность control-plane и ограничивает время запроса Kubernetes.
func InCluster(timeout time.Duration) (*Store, error) {
	config, err := rest.InClusterConfig()
	if err != nil || timeout <= 0 {
		return nil, errs.ErrUnavailable
	}
	config.Timeout = timeout
	client, err := typed.NewForConfig(config)
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	return &Store{deployments: client.Deployments(namespace)}, nil
}

// managed checks the trusted operator's opt-in and rejects unsafe or unrelated deployment shapes.
// managed проверяет явный допуск оператора и отклоняет посторонние или небезопасные шаблоны.
func managed(d *apps.Deployment, name string) bool {
	if d == nil || d.Namespace != namespace || d.Name != name || d.UID == "" || d.ResourceVersion == "" || d.Generation <= 0 ||
		d.DeletionTimestamp != nil || d.Labels[managedLabel] != "search" || d.Labels["app.kubernetes.io/managed-by"] != "Helm" ||
		d.Spec.Paused || d.Spec.Replicas == nil || *d.Spec.Replicas < 0 || *d.Spec.Replicas > 1 ||
		d.Spec.Template.Labels[managedLabel] != "search" || d.Spec.Template.Labels["app.kubernetes.io/name"] != name {
		return false
	}
	pod := d.Spec.Template.Spec
	if pod.HostNetwork || pod.HostPID || pod.HostIPC || pod.AutomountServiceAccountToken == nil || *pod.AutomountServiceAccountToken ||
		len(pod.Containers) != 2 || pod.Containers[0].Name != "edge" || pod.Containers[0].ReadinessProbe == nil || pod.Containers[1].Name != name ||
		len(pod.InitContainers) > 1 || len(pod.InitContainers) == 1 && (name != search || pod.InitContainers[0].Name != "provider-settings") {
		return false
	}
	for _, set := range [][]core.Container{pod.Containers, pod.InitContainers} {
		for _, c := range set {
			if !pinnedImage.MatchString(c.Image) || c.SecurityContext == nil || c.SecurityContext.AllowPrivilegeEscalation == nil || *c.SecurityContext.AllowPrivilegeEscalation ||
				c.SecurityContext.Privileged != nil && *c.SecurityContext.Privileged {
				return false
			}
		}
	}
	return true
}

// status distinguishes a requested change from observed readiness, including replacements and rollout failure.
// status различает запрос и фактическую готовность с учётом замены объекта и сбоя развёртывания.
func status(d *apps.Deployment, name string) entity.SearchServiceStatus {
	s := entity.SearchServiceStatus{Service: name, State: "UNMANAGED"}
	if !managed(d, name) {
		return s
	}
	digest := sha256.Sum256([]byte(namespace + "/" + name + "/" + string(d.UID)))
	s.Revision = hex.EncodeToString(digest[:])
	s.Version = d.Generation
	observed := d.Status.ObservedGeneration == d.Generation
	if *d.Spec.Replicas == 0 {
		s.State = "STOPPING"
		if observed && d.Status.Replicas == 0 && d.Status.ReadyReplicas == 0 && (d.Status.TerminatingReplicas == nil || *d.Status.TerminatingReplicas == 0) {
			s.State = "STOPPED"
		}
		return s
	}
	s.State = "STARTING"
	if !observed {
		return s
	}
	for _, c := range d.Status.Conditions {
		if c.Type == apps.DeploymentProgressing && c.Status == core.ConditionFalse || c.Type == apps.DeploymentReplicaFailure && c.Status == core.ConditionTrue {
			s.State = "FAILED"
			return s
		}
	}
	if d.Status.Replicas == 1 && d.Status.ReadyReplicas == 1 && d.Status.AvailableReplicas == 1 && d.Status.UpdatedReplicas == 1 {
		s.State = "READY"
	}
	return s
}

// List keeps Kubernetes failures local to the service that could not be inspected.
// List ограничивает ошибку чтения Kubernetes той службой, состояние которой неизвестно.
func (s *Store) List(ctx context.Context) []entity.SearchServiceStatus {
	items := make([]entity.SearchServiceStatus, 0, 2)
	for _, name := range []string{search, reader} {
		item := entity.SearchServiceStatus{Service: name, State: "UNAVAILABLE"}
		if s != nil {
			d, err := s.deployments.Get(ctx, name, metav1.GetOptions{})
			if err == nil {
				item = status(d, name)
			}
		}
		items = append(items, item)
	}
	return items
}

// Set performs at most one scale update after durable admission and verifies its observed generation.
// A repeated admission can only read the exact resulting generation, never send a second update.
// Set после устойчивого допуска выполняет максимум одну запись и проверяет поколение объекта.
// Повтор допуска позволяет лишь прочитать точное итоговое поколение без повторной записи.
func (s *Store) Set(ctx context.Context, change entity.SearchServiceChange, version int64, admit func(bool) (bool, error)) (entity.SearchServiceStatus, error) {
	var zero entity.SearchServiceStatus
	if change.Service != search && change.Service != reader || version < 1 {
		return zero, errs.ErrInvalid
	}
	if s == nil {
		return zero, errs.ErrUnavailable
	}
	d, err := s.deployments.Get(ctx, change.Service, metav1.GetOptions{})
	if err != nil {
		return zero, errs.ErrUnavailable
	}
	item := status(d, change.Service)
	if item.Version == 0 || item.Revision != change.Revision {
		return zero, errs.ErrVersionMismatch
	}
	var target int32
	if change.Enabled {
		target = 1
	}
	eligible := item.Version == version && *d.Spec.Replicas != target && (!change.Enabled || item.State == "STOPPED")
	repeated, err := admit(eligible)
	if err != nil {
		return zero, err
	}
	if repeated && item.Version == version+1 && *d.Spec.Replicas == target {
		return item, nil
	}
	if repeated || !eligible {
		return zero, errs.ErrVersionMismatch
	}
	scale := &autoscaling.Scale{ObjectMeta: metav1.ObjectMeta{Name: d.Name, Namespace: d.Namespace, UID: d.UID, ResourceVersion: d.ResourceVersion}, Spec: autoscaling.ScaleSpec{Replicas: target}}
	updated, err := s.deployments.UpdateScale(ctx, d.Name, scale, metav1.UpdateOptions{})
	if apierrors.IsConflict(err) {
		return zero, errs.ErrVersionMismatch
	}
	if err != nil || updated == nil || updated.UID != d.UID || updated.Spec.Replicas != target {
		return zero, errs.ErrUnavailable
	}
	return s.readResult(ctx, change, version)
}

// readResult rejects a missing, replaced or subsequently modified deployment on replay or readback.
// readResult при повторе или сверке отклоняет пропавший, заменённый или позже изменённый Deployment.
func (s *Store) readResult(ctx context.Context, change entity.SearchServiceChange, version int64) (entity.SearchServiceStatus, error) {
	var zero entity.SearchServiceStatus
	if s == nil || (change.Service != search && change.Service != reader) {
		return zero, errs.ErrUnavailable
	}
	d, err := s.deployments.Get(ctx, change.Service, metav1.GetOptions{})
	if err != nil {
		return zero, errs.ErrUnavailable
	}
	item := status(d, change.Service)
	if item.Version != version+1 || item.Revision != change.Revision || (*d.Spec.Replicas == 1) != change.Enabled {
		return zero, errs.ErrVersionMismatch
	}
	return item, nil
}
