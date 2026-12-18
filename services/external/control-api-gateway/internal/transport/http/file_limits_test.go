package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/services/external/control-api-gateway/internal/transport/http/generated"
)

// TestArtifactScanningFileLimits checks complete HTTP inputs, the exact versioned RPC, and limits in both result and administration views.
// TestArtifactScanningFileLimits проверяет обязательные поля HTTP, версию команды RPC и лимиты в ответе и представлении администратора.
func TestArtifactScanningFileLimits(t *testing.T) {
	t.Parallel()
	settings := &cp.FileLimits{FileSizeLimitMib: 123, DeliverySizeLimitMib: 4, Version: 2}
	for _, tc := range []struct {
		fields         string
		file, delivery int32
		valid          bool
	}{
		{"", 0, 0, false},
		{`,"fileSizeLimitMib":1`, 1, 0, false},
		{`,"deliverySizeLimitMib":1`, 0, 1, false},
		{`,"fileSizeLimitMib":512,"deliverySizeLimitMib":8`, 512, 8, true},
		{`,"fileSizeLimitMib":513`, 0, 0, false},
		{`,"deliverySizeLimitMib":9`, 0, 0, false},
		{`,"fileSizeLimitMib":0`, 0, 0, false},
		{`,"deliverySizeLimitMib":null`, 0, 0, false},
		{`,"fileSizeLimitMib":1,"fileSizeLimitMib":2`, 0, 0, false},
		{`,"FileSizeLimitMib":1`, 0, 0, false},
	} {
		recorder := &catalogRPCRecorder{response: &cp.SetArtifactScanningResponse{FileLimits: settings}}
		server := &Server{control: &controlplaneclient.Client{Command: cp.NewPlatformCommandServiceClient(recorder)}}
		req := httptest.NewRequest(http.MethodPut, "/api/v1/administration/file-limits", strings.NewReader(`{`+strings.TrimPrefix(tc.fields, ",")+"}"))
		writer := httptest.NewRecorder()
		server.SetFileLimits(writer, req, generated.SetFileLimitsParams{IfMatch: `"1"`, IdempotencyKey: "request-key"})
		if !tc.valid {
			if writer.Code != http.StatusBadRequest || recorder.request != nil {
				t.Fatalf("invalid proposal reached owner: %s", tc.fields)
			}
			continue
		}
		command, ok := recorder.request.(*cp.SetArtifactScanningRequest)
		if !ok || command.GetMutation().GetExpectedVersion() != 1 || command.GetFileLimits().GetFileSizeLimitMib() != tc.file || command.GetFileLimits().GetDeliverySizeLimitMib() != tc.delivery {
			t.Fatalf("incorrect RPC proposal for %s", tc.fields)
		}
		var response generated.FileLimits
		if writer.Code != http.StatusOK || json.Unmarshal(writer.Body.Bytes(), &response) != nil || response.FileSizeLimitMib != 123 || response.DeliverySizeLimitMib != 4 {
			t.Fatalf("incorrect settings response for %s", tc.fields)
		}
	}
	writer := httptest.NewRecorder()
	writeReadRPCResult(writer, &cp.GetAdministrationResponse{State: &cp.AdministrationState{FileLimits: settings}}, nil, "state", "")
	var state generated.AdministrationState
	if writer.Code != http.StatusOK || json.Unmarshal(writer.Body.Bytes(), &state) != nil || state.FileLimits == nil || state.FileLimits.FileSizeLimitMib != 123 || state.FileLimits.DeliverySizeLimitMib != 4 {
		t.Fatal("administration view lost file limits")
	}
}
