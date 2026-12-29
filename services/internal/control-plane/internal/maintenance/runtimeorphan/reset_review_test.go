package runtimeorphan

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// TestReviewedResetBeforeDelete exercises a read-only preview and changes each protected
// identity separately to verify that an old review can never start a deletion.
// TestReviewedResetBeforeDelete проверяет предпросмотр без записи и отдельно меняет защищённые
// идентификаторы, чтобы прежнее согласование не могло начать удаление.
func TestReviewedResetBeforeDelete(t *testing.T) {
	var writes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			writes.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		var items []any
		for _, name := range []string{"identity", "kodex-system", "kodex-runtime", "kube-system"} {
			labels := map[string]string{"app.kubernetes.io/part-of": "kodex", "kodex.dev/local-profile": "hot-reload", "kodex.dev/profile": "web-only", "kodex.dev/capability": "identity"}
			item := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": name, "uid": "uid-" + name, "creationTimestamp": "2026-01-01T00:00:00Z", "resourceVersion": "17", "labels": labels}}
			if strings.HasSuffix(r.URL.Path, "/"+name) {
				_ = json.NewEncoder(w).Encode(item)
				return
			}
			items = append(items, item)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"apiVersion": "v1", "kind": "NamespaceList", "items": items})
	}))
	defer server.Close()
	k := Kubernetes{Client: kubernetes.NewForConfigOrDie(&rest.Config{Host: server.URL, QPS: 100, Burst: 100}), Endpoint: server.URL, HTTP: server.Client()}
	var preview bytes.Buffer
	if err := k.ResetReviewed(t.Context(), "", &preview); err != nil {
		t.Fatal(err)
	}
	var pins map[string]string
	if json.Unmarshal(preview.Bytes(), &pins) != nil || pins["kodex-system"] != "uid-kodex-system:17" || pins["identity"] != "uid-identity" {
		t.Fatal("missing reset pins")
	}
	for name, uid := range pins {
		pins[name] = "changed"
		if k.ResetReviewed(t.Context(), Digest(pins), nil) == nil {
			t.Fatal("stale review accepted")
		}
		pins[name] = uid
	}
	if writes.Load() != 0 {
		t.Fatal("unexpected write")
	}
}
