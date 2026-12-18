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

// TestArtifactScanningFileLimits checks optional HTTP inputs, the exact versioned RPC, and limits in both result and administration views.
// TestArtifactScanningFileLimits проверяет необязательные поля HTTP, версию команды RPC и лимиты в ответе и представлении администратора.
func TestArtifactScanningFileLimits(t *testing.T) {
	t.Parallel()
	settings := &cp.ArtifactScanningSettings{FileSizeLimitMib: 123, DeliverySizeLimitMib: 4, Version: 2}
	for _, tc := range []struct {
		fields         string
		file, delivery int32
		valid          bool
	}{
		{"", 0, 0, true},
		{`,"fileSizeLimitMib":1`, 1, 0, true},
		{`,"deliverySizeLimitMib":1`, 0, 1, true},
		{`,"fileSizeLimitMib":512,"deliverySizeLimitMib":8`, 512, 8, true},
		{`,"fileSizeLimitMib":513`, 0, 0, false},
		{`,"deliverySizeLimitMib":9`, 0, 0, false},
		{`,"fileSizeLimitMib":0`, 0, 0, false},
		{`,"deliverySizeLimitMib":null`, 0, 0, false},
		{`,"fileSizeLimitMib":1,"fileSizeLimitMib":2`, 0, 0, false},
		{`,"FileSizeLimitMib":1`, 0, 0, false},
	} {
		recorder := &catalogRPCRecorder{response: &cp.SetArtifactScanningResponse{Settings: settings}}
		server := &Server{control: &controlplaneclient.Client{Command: cp.NewPlatformCommandServiceClient(recorder)}}
		req := httptest.NewRequest(http.MethodPut, "/api/v1/administration/artifact-scanning", strings.NewReader(`{"mirrorUrl":"https://database.clamav.net","artifactMode":"required","scanTimeoutSeconds":60`+tc.fields+"}"))
		writer := httptest.NewRecorder()
		server.SetArtifactScanning(writer, req, generated.SetArtifactScanningParams{IfMatch: `"1"`, IdempotencyKey: "request-key"})
		if !tc.valid {
			if writer.Code != http.StatusBadRequest || recorder.request != nil {
				t.Fatalf("invalid proposal reached owner: %s", tc.fields)
			}
			continue
		}
		command, ok := recorder.request.(*cp.SetArtifactScanningRequest)
		if !ok || command.GetMutation().GetExpectedVersion() != 1 || command.FileSizeLimitMib != tc.file || command.DeliverySizeLimitMib != tc.delivery {
			t.Fatalf("incorrect RPC proposal for %s", tc.fields)
		}
		var response generated.ArtifactScanningSettings
		if writer.Code != http.StatusOK || json.Unmarshal(writer.Body.Bytes(), &response) != nil || response.FileSizeLimitMib == nil || *response.FileSizeLimitMib != 123 || response.DeliverySizeLimitMib == nil || *response.DeliverySizeLimitMib != 4 {
			t.Fatalf("incorrect settings response for %s", tc.fields)
		}
	}
	writer := httptest.NewRecorder()
	writeReadRPCResult(writer, &cp.GetAdministrationResponse{State: &cp.AdministrationState{ArtifactScanning: settings}}, nil, "state", "")
	var state generated.AdministrationState
	if writer.Code != http.StatusOK || json.Unmarshal(writer.Body.Bytes(), &state) != nil || state.ArtifactScanning == nil || state.ArtifactScanning.FileSizeLimitMib == nil || *state.ArtifactScanning.FileSizeLimitMib != 123 || state.ArtifactScanning.DeliverySizeLimitMib == nil || *state.ArtifactScanning.DeliverySizeLimitMib != 4 {
		t.Fatal("administration view lost file limits")
	}
}
