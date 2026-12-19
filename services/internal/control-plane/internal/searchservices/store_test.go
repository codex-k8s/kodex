package searchservices

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	apps "k8s.io/api/apps/v1"
	autoscaling "k8s.io/api/autoscaling/v1"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	typed "k8s.io/client-go/kubernetes/typed/apps/v1"
)

// scaleFixture rejects all requests except reads and conditional scale for one known deployment.
// scaleFixture принимает только чтение и условное изменение числа реплик одного объекта.
type scaleFixture struct {
	typed.DeploymentInterface
	deployment *apps.Deployment
	writes     int
	loseACK    bool
}

// Get supplies a copy so test callers cannot inadvertently change authoritative state.
// Get возвращает копию, исключая случайное изменение объекта читателем.
func (f *scaleFixture) Get(_ context.Context, name string, _ metav1.GetOptions) (*apps.Deployment, error) {
	if f.deployment.Name != name {
		return nil, errs.ErrUnavailable
	}
	return f.deployment.DeepCopy(), nil
}

// UpdateScale enforces exact identity and CAS and optionally loses the reply after a committed effect.
// UpdateScale проверяет идентичность и версию и при необходимости теряет ответ после изменения.
func (f *scaleFixture) UpdateScale(_ context.Context, name string, scale *autoscaling.Scale, _ metav1.UpdateOptions) (*autoscaling.Scale, error) {
	d := f.deployment
	if scale.Namespace != namespace || scale.Name != name || d.Name != name || d.UID != scale.UID {
		return nil, errs.ErrForbidden
	}
	if d.ResourceVersion != scale.ResourceVersion {
		return nil, apierrors.NewConflict(schema.GroupResource{Group: "apps", Resource: "deployments"}, name, errors.New("resource version changed"))
	}
	f.writes++
	d.Generation++
	d.ResourceVersion += "1"
	*d.Spec.Replicas = scale.Spec.Replicas
	if f.loseACK {
		return nil, errs.ErrUnavailable
	}
	return scale, nil
}

// deploymentFixture builds a stopped service with the operator profile and digest-pinned images.
// deploymentFixture создаёт остановленную службу с профилем оператора и закреплёнными образами.
func deploymentFixture(name string) *apps.Deployment {
	labels := map[string]string{managedLabel: "search", "app.kubernetes.io/managed-by": "Helm", "app.kubernetes.io/name": name}
	container := core.Container{Name: "edge", Image: "test@sha256:" + strings.Repeat("a", 64), ReadinessProbe: &core.Probe{}, SecurityContext: &core.SecurityContext{AllowPrivilegeEscalation: new(bool)}}
	other := container
	other.Name = name
	return &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, UID: "original", ResourceVersion: "1", Generation: 3, Labels: labels},
		Spec:   apps.DeploymentSpec{Replicas: new(int32), Template: core.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels}, Spec: core.PodSpec{AutomountServiceAccountToken: new(bool), Containers: []core.Container{container, other}}}},
		Status: apps.DeploymentStatus{ObservedGeneration: 3}}
}

// TestSearchServiceLifecycle exercises admission, readiness lag, replay, stop and partial availability.
// TestSearchServiceLifecycle проверяет допуск, задержку готовности, повтор, остановку и частичный отказ.
func TestSearchServiceLifecycle(t *testing.T) {
	for _, name := range []string{search, reader} {
		d := deploymentFixture(name)
		f := &scaleFixture{deployment: d}
		s := &Store{deployments: f}
		initial := status(d, name)
		if initial.State != "STOPPED" || len(initial.Revision) != 64 {
			t.Fatal(initial)
		}
		for _, item := range s.List(t.Context()) {
			if item.Service != name && item.State != "UNAVAILABLE" {
				t.Fatal(item)
			}
		}
		c := entity.SearchServiceChange{Service: name, Revision: initial.Revision, Enabled: true}
		admit := func(eligible bool) (bool, error) {
			if !eligible {
				t.Fatal("unexpected stale admission")
			}
			return false, nil
		}
		got, err := s.Set(t.Context(), c, 3, admit)
		if err != nil || got.State != "STARTING" || f.writes != 1 {
			t.Fatal(got, err)
		}
		d.Status = apps.DeploymentStatus{ObservedGeneration: 4, Replicas: 1, ReadyReplicas: 1, UpdatedReplicas: 1, AvailableReplicas: 1}
		got, err = s.Set(t.Context(), c, 3, func(bool) (bool, error) { return true, nil })
		if err != nil || got.State != "READY" || f.writes != 1 {
			t.Fatal(got, err)
		}
		c.Enabled = false
		f.loseACK = true
		if _, err = s.Set(t.Context(), c, 4, admit); !errors.Is(err, errs.ErrUnavailable) {
			t.Fatal(err)
		}
		got, err = s.Set(t.Context(), c, 4, func(bool) (bool, error) { return true, nil })
		if err != nil || got.State != "STOPPING" || f.writes != 2 {
			t.Fatal(got, err)
		}
		d.Status = apps.DeploymentStatus{ObservedGeneration: 5}
		if status(d, name).State != "STOPPED" {
			t.Fatal("stop not observed")
		}
	}
}

// TestSearchServiceGuards verifies denied, replaced and untrusted targets never dispatch.
// TestSearchServiceGuards проверяет отсутствие записи при запрете, замене объекта и чужом шаблоне.
func TestSearchServiceGuards(t *testing.T) {
	for _, mutate := range []func(*apps.Deployment){
		func(d *apps.Deployment) { d.UID = "replaced" },
		func(d *apps.Deployment) { d.Generation++ },
		func(d *apps.Deployment) { delete(d.Labels, managedLabel) },
		func(d *apps.Deployment) { d.Spec.Template.Spec.Containers[0].Image = "test:latest" },
		func(d *apps.Deployment) { d.Spec.Template.Spec.HostNetwork = true },
		func(d *apps.Deployment) { *d.Spec.Replicas = 3 },
		func(*apps.Deployment) {},
	} {
		d := deploymentFixture(search)
		f := &scaleFixture{deployment: d}
		s := &Store{deployments: f}
		c := entity.SearchServiceChange{Service: search, Revision: status(d, search).Revision, Enabled: true}
		mutate(d)
		if _, err := s.Set(t.Context(), c, 3, func(bool) (bool, error) { return false, errs.ErrForbidden }); err == nil || f.writes != 0 {
			t.Fatal("unauthorized scale")
		}
	}
}

// TestSearchServiceConcurrentScale checks a competing change after admission and revoked access on replay.
// TestSearchServiceConcurrentScale проверяет смену версии после допуска и отзыв доступа при повторном обращении.
func TestSearchServiceConcurrentScale(t *testing.T) {
	for _, name := range []string{search, reader} {
		d := deploymentFixture(name)
		f := &scaleFixture{deployment: d}
		s := &Store{deployments: f}
		c := entity.SearchServiceChange{Service: name, Revision: status(d, name).Revision, Enabled: true}
		_, err := s.Set(t.Context(), c, 3, func(eligible bool) (bool, error) {
			if !eligible {
				t.Fatal("missing initial admission")
			}
			d.ResourceVersion = "2"
			return false, nil
		})
		if !errors.Is(err, errs.ErrVersionMismatch) || f.writes != 0 || *d.Spec.Replicas != 0 {
			t.Fatal("unexpected effect after conflict", err)
		}
		f.loseACK = true
		_, err = s.Set(t.Context(), c, 3, func(bool) (bool, error) { return false, nil })
		if !errors.Is(err, errs.ErrUnavailable) || f.writes != 1 {
			t.Fatal("missing lost response", err)
		}
		got, err := s.Set(t.Context(), c, 3, func(bool) (bool, error) { return false, errs.ErrForbidden })
		if !errors.Is(err, errs.ErrForbidden) || got.Service != "" || f.writes != 1 {
			t.Fatal("revoked replay allowed", err)
		}
	}
}
