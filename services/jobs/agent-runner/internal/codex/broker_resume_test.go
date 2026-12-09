package codex

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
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
