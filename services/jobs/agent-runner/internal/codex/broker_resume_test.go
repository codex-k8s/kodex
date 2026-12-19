package codex

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	native "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/opencode"
)

// TestWorkMessageWakeRequiresWholeInbox shows that a denied member blocks the whole wake.
// TestWorkMessageWakeRequiresWholeInbox проверяет, что отказ хотя бы для одной записи блокирует весь wake.
func TestWorkMessageWakeRequiresWholeInbox(t *testing.T) {
	ids := []string{"msg_" + strings.Repeat("a", 64), "msg_" + strings.Repeat("b", 64)}
	verified := make(chan runtimecontract.SessionDeliveryAccessRequest, 1)
	authority := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var access runtimecontract.SessionDeliveryAccessRequest
		if request.Method != http.MethodPost || request.Header.Get("Authorization") != "Bearer synthetic-test" ||
			json.NewDecoder(request.Body).Decode(&access) != nil {
			t.Error("unexpected private authorization request")
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		verified <- access
		writer.WriteHeader(http.StatusForbidden)
	}))
	defer authority.Close()
	if err := authorizeWorkMessageWake(t.Context(), authority.URL, "synthetic-test", ids); err == nil {
		t.Fatal("wake succeeded after owner denial")
	}
	if check := <-verified; check.Purpose != "RESUME" || !reflect.DeepEqual(check.NativeIDs, ids) {
		t.Fatal("authorization omitted an admitted message")
	}
	if err := authorizeWorkMessageWake(t.Context(), authority.URL, "synthetic-test", []string{ids[0], ids[0]}); err == nil {
		t.Fatal("duplicate pending identity reached the owner")
	}
}

// TestFileReceiptWaitsForModelPolicy separates exact native promotion from live file delivery.
// TestFileReceiptWaitsForModelPolicy отличает перенос в native историю от проверки файлов.
func TestFileReceiptWaitsForModelPolicy(t *testing.T) {
	id := "msg_" + strings.Repeat("a", 64)
	claim := runtimecontract.SessionDeliveryIntent{NativeID: id, Attachments: []runtimecontract.SessionDeliveryAttachment{{Ref: "art_fixture"}}}
	receipt := runtimecontract.SessionDeliveryReceipt{NativeID: id, State: "DELIVERED"}
	access := &modelFileAccess{allowed: make(map[string]bool)}
	if result := access.confirm(receipt, claim); result.State != "ADMITTED" {
		t.Fatal("native history promotion bypassed model authorization")
	}
	access.note(runtimecontract.SessionDeliveryAccessRequest{Purpose: "RESUME", NativeIDs: []string{id}}, http.StatusNoContent)
	if result := access.confirm(receipt, claim); result.State != "ADMITTED" {
		t.Fatal("authorization to resume was accepted as model authorization")
	}
	check := runtimecontract.SessionDeliveryAccessRequest{Purpose: "MODEL", NativeIDs: []string{id}}
	access.note(check, http.StatusForbidden)
	if result := access.confirm(receipt, claim); result.State != "FAILED" || result.Reason != "ATTACHMENT_ACCESS_DENIED" {
		t.Fatal("initial denied file did not receive an exact failure")
	}
}

// TestBrokerAttachmentPendingRecovery records a path-only admission, reuses its native digest
// on a replacement writer and withholds delivery until the actual model check succeeds.
// TestBrokerAttachmentPendingRecovery воспроизводит приём сообщения с путём, сверку хеша
// сменившимся исполнителем и удержание квитанции до фактической проверки модели.
func TestBrokerAttachmentPendingRecovery(t *testing.T) {
	intent := syntheticBrokerDelivery("ses_fixture")
	intent.Mode = "QUEUE"
	intent.Attachments = []runtimecontract.SessionDeliveryAttachment{{Ref: "art_" + strings.Repeat("r", 24), Revision: 3, Name: "price.xls", MediaType: "application/vnd.ms-excel", SizeBytes: 512, SHA256: strings.Repeat("a", 64)}}
	var mu sync.Mutex
	var digest string
	var posted []bool
	delivered := false
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		writer.Header().Set("Content-Type", "application/json")
		item := func() map[string]any {
			return map[string]any{"id": intent.NativeID, "sessionID": intent.SessionRef, "type": "user", "payload": map[string]any{"metadata": map[string]string{"kodexIntent": digest, "kodexWorkDelivery": "1"}}}
		}
		path := "/api/session/" + intent.SessionRef
		switch {
		case request.Method == http.MethodGet && request.URL.Path == path+"/inbox":
			items := []map[string]any{}
			if !delivered && digest != "" {
				items = append(items, item())
			}
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": items})
		case request.Method == http.MethodGet && request.URL.Path == path+"/message/"+intent.NativeID:
			if !delivered {
				http.NotFound(writer, request)
				return
			}
			message := item()
			message["metadata"] = map[string]string{"kodexIntent": digest, "kodexWorkDelivery": "1"}
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": message})
		case request.Method == http.MethodPost && request.URL.Path == path+"/prompt":
			var prompt struct {
				ID, Text string
				Files    []json.RawMessage
				Resume   bool
				Metadata map[string]string
			}
			if json.NewDecoder(request.Body).Decode(&prompt) != nil || prompt.ID != intent.NativeID || !strings.Contains(prompt.Text, "/price.xls") || len(prompt.Files) != 0 || prompt.Metadata["kodexWorkDelivery"] != "1" || prompt.Metadata["kodexIntent"] == "" || digest != "" && digest != prompt.Metadata["kodexIntent"] {
				t.Error("unsafe or changed pending manifest")
				http.Error(writer, "invalid prompt", http.StatusBadRequest)
				return
			}
			digest = prompt.Metadata["kodexIntent"]
			posted = append(posted, prompt.Resume)
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": item()})
		default:
			t.Error("unexpected native command")
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()
	run := func(message runtimecontract.SessionDeliveryIntent) runtimecontract.SessionDeliveryReceipt {
		client, err := native.NewClient(server.URL, "opencode", "synthetic-private-password")
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()
		return runNativeBrokerDelivery(t.Context(), client, intent.SessionRef, message)
	}
	if receipt := run(intent); receipt.State != "ADMITTED" {
		t.Fatal("missing admission", receipt.State)
	}
	intent.ReadbackOnly = true
	if receipt := run(intent); receipt.State != "ADMITTED" {
		t.Fatal("pending readback lost", receipt.State)
	}
	changed := intent
	changed.Attachments = append([]runtimecontract.SessionDeliveryAttachment(nil), intent.Attachments...)
	changed.Attachments[0].SHA256 = strings.Repeat("b", 64)
	if receipt := run(changed); receipt.State != "FAILED" || receipt.Reason != "NATIVE_PAYLOAD_CONFLICT" {
		t.Fatal("replaced content accepted", receipt.State)
	}
	mu.Lock()
	delivered = true
	mu.Unlock()
	access := &modelFileAccess{allowed: make(map[string]bool)}
	if result := access.confirm(run(intent), intent); result.State != "ADMITTED" {
		t.Fatal("promotion bypassed model authorization")
	}
	access.note(runtimecontract.SessionDeliveryAccessRequest{Purpose: "MODEL", NativeIDs: []string{intent.NativeID}}, http.StatusNoContent)
	if result := access.confirm(run(intent), intent); result.State != "DELIVERED" {
		t.Fatal("owner-authorized delivery missing")
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(posted, []bool{false, true}) {
		t.Fatal("duplicate admission on restored writer", posted)
	}
}
