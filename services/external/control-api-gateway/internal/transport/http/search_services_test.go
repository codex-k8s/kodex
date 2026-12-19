package httptransport

import (
	"encoding/json"
	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSearchServiceHTTP rejects incomplete commands and verifies numeric generations and opaque revisions.
// TestSearchServiceHTTP отклоняет неполные команды и проверяет числовое поколение и строковый отпечаток объекта.
func TestSearchServiceHTTP(t *testing.T) {
	server := &Server{}
	digest := strings.Repeat("a", 64)
	valid := `{"enabled":true,"service":"searxng","revision":"` + digest + `"}`
	for _, row := range []struct{ body, key, version string }{
		{valid, "", `"1"`}, {valid, "search-op", ""}, {strings.ReplaceAll(valid, "searxng", "foreign"), "search-op", `"1"`},
		{strings.ReplaceAll(valid, "true", "null"), "search-op", `"1"`}, {strings.ReplaceAll(valid, "true", `true,"namespace":"test"`), "search-op", `"1"`},
	} {
		w := httptest.NewRecorder()
		server.SetSearchService(w, httptest.NewRequest(http.MethodPut, "/api/v1/administration/search-services", strings.NewReader(row.body)), generated.SetSearchServiceParams{IfMatch: row.version, IdempotencyKey: row.key})
		if w.Code != http.StatusBadRequest {
			t.Fatal(w.Code)
		}
	}
	w := httptest.NewRecorder()
	writeReadRPCResult(w, &cp.ListSearchServicesResponse{Items: []*cp.SearchServiceStatus{
		{Service: "searxng", State: "STOPPED", Revision: digest, Version: 3}, {Service: "crawl4ai", State: "UNAVAILABLE"},
	}}, nil, "", "")
	var view struct {
		Items []generated.SearchServiceStatus `json:"items"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &view) != nil || len(view.Items) != 2 || view.Items[0].Version == nil || *view.Items[0].Version != 3 || view.Items[0].Revision == nil || *view.Items[0].Revision != digest || view.Items[1].Version != nil {
		t.Fatal("invalid search projection", w.Body.String())
	}
}
