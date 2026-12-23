package maintenancechannel

import (
	"context"
	"errors"
	"strings"
	"testing"

	apps "k8s.io/api/apps/v1"
	autoscaling "k8s.io/api/autoscaling/v1"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	appclient "k8s.io/client-go/kubernetes/typed/apps/v1"
	coreclient "k8s.io/client-go/kubernetes/typed/core/v1"
)

// workload models a single deployment and may lose the response after a successful write.
// workload моделирует один Deployment и потерю ответа после успешной записи.
type workload struct {
	appclient.DeploymentInterface
	d, main *apps.Deployment
	writes  int
}

// Get returns an isolated snapshot for the next conditional scale operation.
// Get возвращает независимый снимок для условного изменения числа реплик.
func (w *workload) Get(_ context.Context, key string, _ metav1.GetOptions) (*apps.Deployment, error) {
	if key == gateway {
		return w.main.DeepCopy(), nil
	}
	return w.d.DeepCopy(), nil
}

// UpdateScale enforces both pins and simulates a lost response.
// UpdateScale проверяет обе привязки и имитирует потерю ответа.
func (w *workload) UpdateScale(_ context.Context, key string, s *autoscaling.Scale, _ metav1.UpdateOptions) (*autoscaling.Scale, error) {
	if key != name || s.UID != w.d.UID || s.ResourceVersion != w.d.ResourceVersion {
		return nil, errors.New("mismatch")
	}
	*w.d.Spec.Replicas = s.Spec.Replicas
	w.writes++
	w.d.ResourceVersion += "1"
	return nil, context.DeadlineExceeded
}

// window records each conditional write to the independent check file.
// window фиксирует каждую условную запись отдельного проверочного файла.
type window struct {
	coreclient.ConfigMapInterface
	m      *core.ConfigMap
	writes int
}

// Get returns a snapshot that cannot mutate the authoritative fixture by alias.
// Get возвращает копию, исключающую изменение исходных данных через ссылку.
func (w *window) Get(context.Context, string, metav1.GetOptions) (*core.ConfigMap, error) {
	return w.m.DeepCopy(), nil
}

// Update drops the acknowledgment after persisting the new version.
// Update теряет подтверждение после сохранения новой версии.
func (w *window) Update(_ context.Context, m *core.ConfigMap, _ metav1.UpdateOptions) (*core.ConfigMap, error) {
	if m.Name != projection || m.UID != w.m.UID || m.ResourceVersion != w.m.ResourceVersion {
		return nil, errors.New("mismatch")
	}
	w.m = m.DeepCopy()
	w.m.ResourceVersion += "2"
	w.writes++
	return nil, context.DeadlineExceeded
}

// TestProjection verifies ordering, crash recovery, readiness, stale versions and scope checks.
// TestProjection проверяет порядок, восстановление, готовность, устаревшие версии и границы прав.
func TestProjection(t *testing.T) {
	ctx := t.Context()
	no, yes, zero := false, true, int32(0)
	d := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, UID: "a", ResourceVersion: "1", Generation: 3, Labels: map[string]string{marker: "v1", label: name}}}
	d.Spec.Replicas = &zero
	d.Spec.Template.Labels = d.Labels
	c := core.Container{Name: name, Image: "registry/kodex/staff-control-center@sha256:" + strings.Repeat("a", 64), Command: []string{"/usr/sbin/nginx"}, Args: []string{"-c", "/etc/kodex/channel.conf", "-g", "daemon off;"}, ReadinessProbe: &core.Probe{}, SecurityContext: &core.SecurityContext{ReadOnlyRootFilesystem: &yes, AllowPrivilegeEscalation: &no}}
	pod := &d.Spec.Template.Spec
	pod.ServiceAccountName = name
	pod.AutomountServiceAccountToken = &no
	for k, path := range map[string]string{"window": "/var/run/window", "config": "/etc/kodex", "tls": "/var/run/channel-tls", "channel-tmp": "/tmp", "gateway-ca": "/var/run/gateway-ca"} {
		c.VolumeMounts = append(c.VolumeMounts, core.VolumeMount{Name: k, MountPath: path, ReadOnly: k != "channel-tmp"})
		v := core.Volume{Name: k}
		switch k {
		case "window", "config":
			v.ConfigMap = &core.ConfigMapVolumeSource{LocalObjectReference: core.LocalObjectReference{Name: name + "-" + k}}
			if k == "config" {
				v.ConfigMap.Name += "-v4"
			}
		case "gateway-ca":
			v.Secret = &core.SecretVolumeSource{SecretName: "control-api-gateway-public-tls-material", Items: []core.KeyToPath{{Key: "ca.crt", Path: "ca.crt"}}}
		case "tls":
			v.Secret = &core.SecretVolumeSource{SecretName: name + "-backend-tls"}
		case "channel-tmp":
			v.EmptyDir = &core.EmptyDirVolumeSource{}
		}
		pod.Volumes = append(pod.Volumes, v)
	}
	pod.InitContainers = []core.Container{{Name: "internal-rpc-authority-socket-init"}}
	pod.Containers = []core.Container{c, {Name: gateway, Env: []core.EnvVar{{Name: "CONTROL_API_GATEWAY_HTTP_LISTEN", Value: "127.0.0.1:9443"}}, Ports: []core.ContainerPort{{Name: "local-api", ContainerPort: 9443}}}, {Name: "internal-rpc-authority-issuer"}}
	pod.Volumes = append(pod.Volumes, core.Volume{Name: "public-tls"})
	main := d.DeepCopy()
	main.Name = gateway
	spec := &main.Spec.Template.Spec
	spec.ServiceAccountName = gateway
	spec.Containers = spec.Containers[1:]
	spec.Volumes = spec.Volumes[5:]
	spec.Containers[0].Env[0].Value = ":8443"
	spec.Containers[0].Ports[0] = core.ContainerPort{Name: "https", ContainerPort: 8443}
	exposed := d.DeepCopy()
	exposed.Spec.Template.Spec.Containers[1].Env[0].Value = ":9443"
	if managed(exposed, main) {
		t.Fatal("public listener accepted")
	}
	exposed = d.DeepCopy()
	exposed.Spec.Template.Spec.Containers[2].Image = "unexpected"
	if managed(exposed, main) {
		t.Fatal("issuer replacement accepted")
	}
	previous := d.DeepCopy()
	for _, v := range previous.Spec.Template.Spec.Volumes {
		if v.Name == "config" {
			v.ConfigMap.Name = "control-maintenance-config-v2"
		}
	}
	if managed(previous, main) {
		t.Fatal("obsolete maintenance configuration was accepted")
	}
	unsafe := d.DeepCopy()
	for _, v := range unsafe.Spec.Template.Spec.Volumes {
		if v.Name == "gateway-ca" {
			v.Secret.Items = nil
		}
	}
	if managed(unsafe, main) {
		t.Fatal("gateway key projection was accepted")
	}
	w := &workload{d: d, main: main}
	m := &window{m: &core.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: projection, Namespace: namespace, UID: "b", ResourceVersion: "2", Labels: d.Labels}, Data: map[string]string{field: ""}}}
	store := &Store{deployments: w, maps: m}
	if store.Reconcile(ctx, true, 5) == nil || w.writes != 0 || m.writes != 1 || len(m.m.Data[field]) != 64 {
		t.Fatal("must project before launching")
	}
	if store.Reconcile(ctx, true, 5) == nil || w.writes != 1 || zero != 1 || store.Reconcile(ctx, true, 5) != nil {
		t.Fatal("did not reconcile lost scale response")
	}
	if proof, err := store.Fingerprint(ctx, 5); err != nil || proof != "" {
		t.Fatal("confirmed before ready")
	}
	d.Status = apps.DeploymentStatus{ObservedGeneration: 3, Replicas: 1, ReadyReplicas: 1, AvailableReplicas: 1, UpdatedReplicas: 1}
	if proof, err := store.Fingerprint(ctx, 5); err != nil || proof != m.m.Data[field] {
		t.Fatal("missing proof")
	}
	if proof, err := store.Fingerprint(ctx, 6); err != nil || proof != "" {
		t.Fatal("reused old proof")
	}
	pod.AutomountServiceAccountToken = &yes
	if store.Reconcile(ctx, false, 6) == nil || w.writes != 1 {
		t.Fatal("scaled different template")
	}
	pod.AutomountServiceAccountToken = &no
	if store.Reconcile(ctx, false, 6) == nil || zero != 0 || m.writes != 1 || store.Reconcile(ctx, false, 6) == nil || store.Reconcile(ctx, false, 6) != nil || m.writes != 2 || m.m.Data[field] != "" || w.writes != 2 {
		t.Fatal("shutdown wrote out of order or repeated a write")
	}
}
