package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	generated "github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// TestVFSForwardsOwnerFiltersWithoutLocalFiltering checks exact path, literal query, lifecycle and
// multi-kind VFS filter forwarding and rejects unknown, repeated or traversal filters before RPC.
// TestVFSForwardsOwnerFiltersWithoutLocalFiltering проверяет точную передачу пути, буквального
// запроса, lifecycle и нескольких видов фильтра VFS и отказ неизвестным, повторным либо обходящим
// путь фильтрам до RPC.
func TestVFSForwardsOwnerFiltersWithoutLocalFiltering(t *testing.T) {
	client := &catalogRPCRecorder{response: &cp.ListVFSNodesResponse{Total: 43}}
	w := httptest.NewRecorder()
	catalogTestHandler(client).ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/vfs/nodes?path=/projects&query=literal&lifecycleState=DELETED&kinds=INPUT&kinds=SKILL", nil))
	q, ok := client.request.(*cp.ListVFSNodesRequest)
	if w.Code != 200 || !ok || q.Query != "literal" || q.LifecycleState != "DELETED" || q.Path != "/projects" || len(q.Kinds) != 2 || q.Kinds[1] != cp.VFSNodeKind_VFS_NODE_KIND_SKILL {
		t.Fatalf("filters lost: %d %+v", w.Code, q)
	}
	for _, suffix := range []string{"?kinds=UNKNOWN", "?kinds=INPUT&kinds=INPUT", "?lifecycleState=UNKNOWN", "?path=/../private"} {
		client := &catalogRPCRecorder{}
		w := httptest.NewRecorder()
		catalogTestHandler(client).ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/vfs/nodes"+suffix, nil))
		if w.Code != 400 || client.method != "" {
			t.Fatalf("invalid filter reached owner: %s %d", suffix, w.Code)
		}
	}
}

// TestVFSDescriptorRejectsUnknownAndContradictoryAuthority checks owner descriptor versions,
// revision and actions while rejecting unknown registries, repeated actions and contradictory
// selection availability.
// TestVFSDescriptorRejectsUnknownAndContradictoryAuthority проверяет версии, ревизию и действия
// дескриптора владельца с отказом неизвестным реестрам, повторным действиям и противоречивой
// доступности выбора.
func TestVFSDescriptorRejectsUnknownAndContradictoryAuthority(t *testing.T) {
	fixture := func() *cp.VFSNode {
		return &cp.VFSNode{Version: 4, Revision: 2, RevisionRef: "arv_fixture01", LifecycleState: "DELETED", ScanState: "CLEAN", ResourceKind: "ARTIFACT", Selectable: true, SelectionReason: "AVAILABLE", NextActions: []string{"RESTORE", "PURGE"}}
	}
	var output generated.VFSNode
	if !vfsDescriptor(fixture(), &output) || output.Version != 4 || output.Revision != 2 || !output.Selectable || len(output.NextActions) != 2 {
		t.Fatal("owner descriptor lost")
	}
	retained := fixture()
	retained.Selectable, retained.SelectionReason, retained.NextActions = false, "ARTIFACT_HAS_RETAINED_REVISIONS", []string{"RESTORE"}
	if !vfsDescriptor(retained, &output) || string(output.SelectionReason) != retained.SelectionReason || output.Selectable || len(output.NextActions) != 1 || string(output.NextActions[0]) != "RESTORE" {
		t.Fatal("owner retention blocker or safe actions lost")
	}
	for name, mutate := range map[string]func(*cp.VFSNode){
		"unknown lifecycle":       func(v *cp.VFSNode) { v.LifecycleState = "UNKNOWN" },
		"unknown scan":            func(v *cp.VFSNode) { v.ScanState = "UNKNOWN" },
		"unknown kind":            func(v *cp.VFSNode) { v.ResourceKind = "UNKNOWN" },
		"unknown reason":          func(v *cp.VFSNode) { v.SelectionReason = "UNKNOWN" },
		"unknown action":          func(v *cp.VFSNode) { v.NextActions = []string{"EXECUTE"} },
		"duplicate action":        func(v *cp.VFSNode) { v.NextActions = []string{"PURGE", "PURGE"} },
		"contradictory selection": func(v *cp.VFSNode) { v.Selectable = false },
		"unsafe version":          func(v *cp.VFSNode) { v.Version = maximumSafeJSONInteger + 1 },
	} {
		t.Run(name, func(t *testing.T) {
			v := fixture()
			mutate(v)
			if vfsDescriptor(v, &output) {
				t.Fatal("invalid descriptor accepted")
			}
		})
	}
}

// TestVFSNotScannedFilesRemainVisible exercises list/search HTTP serialization with the
// explicit disabled-antivirus state, preserving owner selection, actions and scan truth.
// TestVFSNotScannedFilesRemainVisible проверяет list/search HTTP для явного режима без AV,
// сохраняя owner selection, действия и честное состояние отсутствующей проверки.
func TestVFSNotScannedFilesRemainVisible(t *testing.T) {
	node := &cp.VFSNode{Ref: "art_fixture01", Path: "/projects/prj_fixture01/results/result.md", ParentPath: "/projects/prj_fixture01/results", Name: "result.md", Kind: cp.VFSNodeKind_VFS_NODE_KIND_RESULT, Version: 2, Revision: 1, RevisionRef: "arv_fixture01", LifecycleState: "ACTIVE", ScanState: "NOT_SCANNED", ResourceKind: "ARTIFACT", Selectable: true, SelectionReason: "AVAILABLE", NextActions: []string{"DOWNLOAD", "DELETE"}, ProjectRef: "prj_fixture01", EntityRef: "art_fixture01", SizeBytes: 12, Digest: "sha256:" + strings.Repeat("a", 64)}
	for _, search := range []bool{false, true} {
		client := &catalogRPCRecorder{response: &cp.ListVFSNodesResponse{Nodes: []*cp.VFSNode{node}, Total: 1}}
		path := "/api/v1/vfs/nodes?path=/projects/prj_fixture01/results"
		if search {
			client.response = &cp.SearchVFSResponse{Nodes: []*cp.VFSNode{node}, Total: 1}
			path = "/api/v1/vfs/search?query=result"
		}
		recorder := httptest.NewRecorder()
		catalogTestHandler(client).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		var page struct {
			Items []struct {
				ScanState   string   `json:"scanState"`
				Selectable  bool     `json:"selectable"`
				NextActions []string `json:"nextActions"`
			} `json:"items"`
		}
		if json.Unmarshal(recorder.Body.Bytes(), &page) != nil || len(page.Items) != 1 || page.Items[0].ScanState != "NOT_SCANNED" || !page.Items[0].Selectable || len(page.Items[0].NextActions) != 2 {
			t.Fatal("scan truth or owner actions changed")
		}
	}
}

// TestResultFolderLiteralPath checks the gateway preserves URL characters and enum-like names.
// TestResultFolderLiteralPath проверяет сохранение символов URL и имён, похожих на значения перечисления.
func TestResultFolderLiteralPath(t *testing.T) {
	client := &catalogRPCRecorder{response: &cp.ListVFSNodesResponse{}}
	w := httptest.NewRecorder()
	path := "/projects/prj_12345678/runs/run_12345678/workspace/results/dir:RUN_STATE_Сборка..2 +#%&"
	catalogTestHandler(client).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/vfs/nodes?path="+url.QueryEscape(path), nil))
	q, ok := client.request.(*cp.ListVFSNodesRequest)
	if w.Code != http.StatusOK || !ok || q.Path != path {
		t.Fatalf("literal path lost: %d %+v", w.Code, q)
	}
	value := map[string]any{"folderPath": "RUN_STATE_Сборка..2 +#%&", "fileName": "ARTIFACT_SOURCE_Отчёт.pdf"}
	normalize(value)
	if value["folderPath"] != "RUN_STATE_Сборка..2 +#%&" || value["fileName"] != "ARTIFACT_SOURCE_Отчёт.pdf" {
		t.Fatal("literal name was normalized as an enum")
	}
}
