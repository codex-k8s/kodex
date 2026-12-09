package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
)

// TestWorkMessagePublicProjection verifies that attachment preflight keeps an explicit empty
// recipient list and that a readable message keeps the viewer's false author flag.
// TestWorkMessagePublicProjection проверяет явный пустой список preflight и признак чужого
// авторства в доступном сообщении.
func TestWorkMessagePublicProjection(t *testing.T) {
	writer := httptest.NewRecorder()
	preflight := &controlplanev1.SendWorkMessageResponse{
		Preflight: &controlplanev1.WorkMessageAttachmentPreflight{Reason: "ATTACHMENT_FORMAT_UNSUPPORTED"},
	}
	writeReadRPCResult(writer, preflight, nil, "preflight", "")
	var checked struct {
		Reason     string            `json:"reason"`
		Recipients []json.RawMessage `json:"recipients"`
	}
	if err := json.Unmarshal(writer.Body.Bytes(), &checked); err != nil || writer.Code != http.StatusOK ||
		checked.Reason != "ATTACHMENT_FORMAT_UNSUPPORTED" || checked.Recipients == nil || len(checked.Recipients) != 0 {
		t.Fatalf("attachment preflight lost its public response: HTTP=%d err=%v", writer.Code, err)
	}
	writer = httptest.NewRecorder()
	listed := &controlplanev1.ListWorkMessagesResponse{Messages: []*controlplanev1.WorkMessage{{
		Ref: "msg_fixture0001", RootRunRef: "run_fixture0001", AttachmentSetRef: "aset_fixture0001",
	}}}
	writeReadRPCResult(writer, listed, nil, "", "messages")
	var page struct {
		Items []struct {
			Mine             *bool  `json:"mine"`
			AttachmentSetRef string `json:"attachmentSetRef"`
		} `json:"items"`
	}
	if err := json.Unmarshal(writer.Body.Bytes(), &page); err != nil || writer.Code != http.StatusOK ||
		len(page.Items) != 1 || page.Items[0].Mine == nil || *page.Items[0].Mine || page.Items[0].AttachmentSetRef != "aset_fixture0001" {
		t.Fatalf("work message lost its viewer fields: HTTP=%d err=%v", writer.Code, err)
	}
}
