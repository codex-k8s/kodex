package workspacepolicy

import (
	"strings"
	"testing"

	"github.com/google/cel-go/cel"
	"k8s.io/apiserver/pkg/cel/library"
)

// TestRuntimeImagePreparationAdmission rejects broader identities, mutable images and credential injection.
// TestRuntimeImagePreparationAdmission отклоняет расширенную идентичность, изменяемые образы и добавление учётных данных.
func TestRuntimeImagePreparationAdmission(t *testing.T) {
	policy := readRuntimePolicy(t, "runtime-role-pod-exact-secret-projection")
	environment, err := cel.NewEnv(cel.HomogeneousAggregateLiterals(), library.Quantity(),
		cel.Variable("object", cel.DynType), cel.Variable("request", cel.DynType),
		cel.Variable("variables", cel.DynType), cel.Variable("params", cel.DynType))
	if err != nil {
		t.Fatal(err)
	}
	rules := []cel.Program{
		runtimeCompile(t, environment, runtimeValidationExpression(t, policy, "runtime image preparation identity is invalid")),
		runtimeCompile(t, environment, runtimeValidationExpression(t, policy, "runtime image preparation isolation is invalid")),
	}
	valid := imagePreparationAdmissionFixture()
	for _, rule := range rules {
		if !runtimeAccepted(rule, valid) {
			t.Fatal("exact credential-free two-image fixture rejected")
		}
	}
	for _, seconds := range []int{30, 1800, 1801, 2 * 24 * 60 * 60, 7 * 24 * 60 * 60} {
		input := runtimeClone(t, valid)
		input["object"].(map[string]any)["spec"].(map[string]any)["activeDeadlineSeconds"] = seconds
		if !runtimeAccepted(rules[0], input) || !runtimeAccepted(rules[1], input) {
			t.Fatal("allowed preparation budget rejected")
		}
	}
	mutations := map[string]func(map[string]any, map[string]any, map[string]any){
		"excess-budget": func(_, spec, _ map[string]any) { spec["activeDeadlineSeconds"] = 7*24*60*60 + 1 },
		"short-budget":  func(_, spec, _ map[string]any) { spec["activeDeadlineSeconds"] = 29 },
		"wrong-caller": func(input, _, _ map[string]any) {
			input["request"] = map[string]any{"userInfo": map[string]any{"username": "system:serviceaccount:kodex-runtime:agent-runner"}}
		},
		"foreign-registry": func(_, _, container map[string]any) {
			container["image"] = "foreign.invalid/kodex/roles@sha256:" + strings.Repeat("a", 64)
		},
		"configured-token": func(_, spec, _ map[string]any) { spec["automountServiceAccountToken"] = true },
		"reference-to-secret": func(_, _, container map[string]any) {
			container["envFrom"] = []any{map[string]any{"secretRef": map[string]any{"name": "synthetic-secret"}}}
		},
		"workspace-mounted": func(_, spec, _ map[string]any) {
			volume := spec["volumes"].([]any)[0].(map[string]any)
			delete(volume, "emptyDir")
			volume["persistentVolumeClaim"] = map[string]any{"claimName": "synthetic-workspace"}
		},
		"bypass-scheduler": func(_, spec, _ map[string]any) { spec["nodeName"] = "synthetic-node" },
		"unconfined": func(_, _, container map[string]any) {
			container["securityContext"].(map[string]any)["seccompProfile"] = map[string]any{"type": "Unconfined"}
		},
		"process-override": func(_, _, container map[string]any) { container["command"] = []any{"sh"} },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			input := runtimeClone(t, valid)
			spec := input["object"].(map[string]any)["spec"].(map[string]any)
			mutate(input, spec, spec["containers"].([]any)[0].(map[string]any))
			if runtimeAccepted(rules[0], input) && runtimeAccepted(rules[1], input) {
				t.Fatal("accepted out-of-profile preparation")
			}
		})
	}
}

// imagePreparationAdmissionFixture models the normal restricted two-container preparation with independent scratch volumes.
// imagePreparationAdmissionFixture задаёт штатную ограниченную подготовку двумя контейнерами с отдельными временными томами.
func imagePreparationAdmissionFixture() map[string]any {
	relayImage := "registry.invalid/kodex/agent-runner@sha256:" + strings.Repeat("b", 64)
	roleRepo := "registry.invalid/kodex/roles"
	container := func(name, image string) map[string]any {
		return map[string]any{"name": name, "image": image, "imagePullPolicy": "IfNotPresent", "args": []string{"runtime-prepare-workspace"},
			"resources": map[string]any{"requests": map[string]any{"cpu": "25m", "memory": "64Mi"},
				"limits": map[string]any{"cpu": "500m", "memory": "256Mi"}},
			"volumeMounts": []any{map[string]any{"name": name + "-scratch", "mountPath": "/workspace"}},
			"securityContext": map[string]any{"runAsNonRoot": true, "runAsUser": 10001, "runAsGroup": 10001,
				"seccompProfile": map[string]any{"type": "RuntimeDefault"}, "readOnlyRootFilesystem": true,
				"allowPrivilegeEscalation": false, "capabilities": map[string]any{"drop": []string{"ALL"}}}}
	}
	volume := func(name string) map[string]any {
		return map[string]any{"name": name + "-scratch", "emptyDir": map[string]any{"medium": "Memory", "sizeLimit": "8Mi"}}
	}
	return map[string]any{
		"variables": map[string]any{"preparingImages": true},
		"request":   map[string]any{"userInfo": map[string]any{"username": "system:serviceaccount:kodex-system:runtime-controller"}},
		"params":    map[string]any{"data": map[string]any{"nodeReadbackImage": relayImage, "promotedPullRepository": roleRepo}},
		"object": map[string]any{
			"metadata": map[string]any{"name": "runtime-image-preparation-1234567890abcdef-1",
				"labels": map[string]any{"runtime.kodex.dev/managed": "true", "runtime.kodex.dev/mode": "image-preparation",
					"app.kubernetes.io/part-of": "kodex", "app.kubernetes.io/component": "image-preparation"},
				"annotations": map[string]any{"runtime.kodex.dev/image-preparation-until": "1780000123",
					"runtime.kodex.dev/image-preparation-input-digest": strings.Repeat("f", 64)}},
			"spec": map[string]any{"serviceAccountName": "agent-runner", "automountServiceAccountToken": false, "enableServiceLinks": false,
				"restartPolicy": "Never", "activeDeadlineSeconds": 180, "terminationGracePeriodSeconds": 3,
				"securityContext": map[string]any{"runAsNonRoot": true, "fsGroup": 29000, "fsGroupChangePolicy": "OnRootMismatch",
					"seccompProfile": map[string]any{"type": "RuntimeDefault"}},
				"containers": []any{container("prepare-role", roleRepo+"@sha256:"+strings.Repeat("a", 64)), container("prepare-relay", relayImage)},
				"volumes":    []any{volume("prepare-role"), volume("prepare-relay")}},
		},
	}
}
