package codex

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	native "github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/opencode"
)

// syntheticBrokerDelivery creates bounded, inert identities shared by the tests below.
// syntheticBrokerDelivery задаёт ограниченные синтетические идентификаторы для следующих проверок.
func syntheticBrokerDelivery(session string) runtimecontract.SessionDeliveryIntent {
	return runtimecontract.SessionDeliveryIntent{Ref: "dlv_" + strings.Repeat("r", 24), SessionRef: session,
		NativeID: "msg_" + strings.Repeat("1", 64), Mode: "CANCEL_PENDING", NativeMode: "QUEUE", Revision: 1, ClaimToken: "dlc_" + strings.Repeat("t", 24)}
}

// TestBrokerCommandsBindTheSession proves one closed command crosses the same live socket and a
// mismatched session terminates the connection's execution scope before any command reaches the provider.
// TestBrokerCommandsBindTheSession проверяет допуск команды в текущей сессии и закрытие исполнения при подмене сессии.
func TestBrokerCommandsBindTheSession(t *testing.T) {
	consumer, provider := brokerUDSPair(t)
	input := nativeHandshakeInput()
	ctx, commands, join := bindBrokerCommands(t.Context(), provider, bufio.NewScanner(provider), input)
	defer join()
	encode := json.NewEncoder(consumer)
	valid := syntheticBrokerDelivery(input.SessionRef)
	if err := encode.Encode(brokerCommand{Version: providerBrokerVersion, Delivery: valid}); err != nil {
		t.Fatal(err)
	}
	select {
	case delivered := <-commands:
		if !reflect.DeepEqual(delivered, valid) {
			t.Fatal("command identity changed")
		}
	case <-time.After(time.Second):
		t.Fatal("command was not read")
	}
	foreign := syntheticBrokerDelivery("ses_foreign1")
	if err := encode.Encode(brokerCommand{Version: providerBrokerVersion, Delivery: foreign}); err != nil {
		t.Fatal(err)
	}
	select {
	case unexpected, ok := <-commands:
		if ok || unexpected.Ref != "" {
			t.Fatal("foreign command reached the provider")
		}
	case <-time.After(time.Second):
		t.Fatal("foreign command did not close the input stream")
	}
	<-ctx.Done()
}

// TestBrokerDeliveryReceiptRequiresObservedProcess checks both producer order and status binding.
// TestBrokerDeliveryReceiptRequiresObservedProcess проверяет порядок от исполнителя и привязку статуса.
func TestBrokerDeliveryReceiptRequiresObservedProcess(t *testing.T) {
	input := nativeHandshakeInput()
	intent := syntheticBrokerDelivery(input.SessionRef)
	receipt := runtimecontract.SessionDeliveryReceipt{Ref: intent.Ref, NativeID: intent.NativeID, ClaimToken: intent.ClaimToken, State: "DELIVERED"}
	if !receiptMatchesDelivery(receipt, intent) {
		t.Fatal("native result for the current claim was rejected")
	}
	bad := receipt
	bad.ClaimToken += "-foreign"
	if receiptMatchesDelivery(bad, intent) {
		t.Fatal("foreign claim was accepted")
	}
	bad = receipt
	bad.State = "STOPPED"
	if receiptMatchesDelivery(bad, intent) {
		t.Fatal("stop receipt was accepted for a message")
	}
	for _, observed := range []bool{false, true} {
		var wire bytes.Buffer
		writer := &brokerFrameWriter{writer: &wire, input: &input}
		if observed {
			process := runtimecontract.BindProviderProcessObservation(input, runtimecontract.OpenCodeVersion)
			if err := writer.activity(runtimecontract.RuntimeActivity{ProviderProcess: &process}); err != nil {
				t.Fatal(err)
			}
		}
		if err := writer.deliveryReceipt(receipt); err != nil {
			t.Fatal(err)
		}
		if err := writer.finish(brokerResponse{OK: true, Result: Result{Outcome: "FAILED"}}); err != nil {
			t.Fatal(err)
		}
		count := 0
		_, err := readBoundBrokerStream(&wire, &input, providerWriterUID, func(runtimecontract.RuntimeActivity) error {
			return nil
		}, func(observed runtimecontract.SessionDeliveryReceipt) error {
			if observed != receipt {
				t.Fatal("receipt changed in transit")
			}
			count++
			return nil
		})
		if (err == nil) != observed || (count == 1) != observed {
			t.Fatalf("receipt trust boundary failed: process=%v, count=%d, error=%v", observed, count, err)
		}
	}
}

// TestBrokerAttachmentsRequireCapabilityAndExactText checks that only verified metadata crosses the broker.
// TestBrokerAttachmentsRequireCapabilityAndExactText проверяет передачу только допущенных метаданных брокеру.
func TestBrokerAttachmentsRequireCapabilityAndExactText(t *testing.T) {
	input := nativeHandshakeInput()
	intent := syntheticBrokerDelivery(input.SessionRef)
	intent.Mode, intent.NativeMode, intent.Text = "STEER", "STEER", ""
	content := []byte("# Synthetic owner attachment")
	digest := sha256.Sum256(content)
	intent.Attachments = []runtimecontract.SessionDeliveryAttachment{{Ref: "art_" + strings.Repeat("r", 24), Revision: 3, Name: "fixture.md",
		MediaType: "text/markdown", SizeBytes: int64(len(content)), SHA256: hex.EncodeToString(digest[:])}}
	if validBrokerDelivery(input, intent) {
		t.Fatal("attachment claim without the exact runtime capability was accepted")
	}
	input.Capabilities = append(input.Capabilities, runtimecontract.ArtifactCapability)
	raw, err := json.Marshal(intent)
	var legacy runtimecontract.SessionDeliveryIntent
	if err != nil || strictDecode([]byte(strings.Replace(string(raw), `"attachments":[{`, `"attachments":[{"content":"eA==",`, 1)), &legacy) == nil {
		t.Fatal("raw attachment crossed the provider boundary")
	}
	if !validBrokerDelivery(input, intent) {
		t.Fatal("authorized attachment metadata rejected with capability")
	}
	turn, err := nativeWorkMessageInput(intent)
	if err != nil || len(turn.Files) != 0 || !turn.WorkDelivery || !turn.WorkManifest || !strings.Contains(turn.Text, "work/delivery-"+intent.NativeID+"/fixture.md") || !strings.Contains(turn.Text, intent.Attachments[0].SHA256) || strings.Contains(turn.Text, string(content)) {
		t.Fatal("model input did not preserve the path-only delivery")
	}
}

// TestBrokerPumpAttachmentRequiresOwnerWake verifies that the dedicated attachment route can
// carry metadata without inline file parts, and cannot wake the queue after revocation.
// TestBrokerPumpAttachmentRequiresOwnerWake проверяет передачу метаданных без содержимого файлов и отказ в возобновлении очереди после отзыва права.
func TestBrokerPumpAttachmentRequiresOwnerWake(t *testing.T) {
	input := nativeHandshakeInput()
	intent := syntheticBrokerDelivery(input.SessionRef)
	intent.Mode, intent.NativeMode = "STEER", "STEER"
	content := []byte("# Coordinator attachment\n")
	digest := sha256.Sum256(content)
	intent.Attachments = []runtimecontract.SessionDeliveryAttachment{{Ref: "art_" + strings.Repeat("r", 24), Revision: 3, Name: "fixture.md", MediaType: "text/markdown",
		SizeBytes: int64(len(content)), SHA256: hex.EncodeToString(digest[:])}}
	if validBrokerDelivery(input, intent) {
		t.Fatal("an ordinary input without file capability accepted attachment bytes")
	}
	input.WorkMessagePump = true
	if !validBrokerDelivery(input, intent) || len(input.Capabilities) != 0 {
		t.Fatal("a dedicated pump needs runtime file tools to accept an owner frame")
	}
	otherSession := intent
	otherSession.SessionRef = "ses_other"
	if validBrokerDelivery(input, otherSession) {
		t.Fatal("a pump accepted an owner frame for another session")
	}
	var revoked atomic.Bool
	authority := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var access runtimecontract.SessionDeliveryAccessRequest
		if request.Method != http.MethodPost || request.Header.Get("Authorization") != "Bearer synthetic-test" ||
			json.NewDecoder(request.Body).Decode(&access) != nil || access.Purpose != "RESUME" ||
			!reflect.DeepEqual(access.NativeIDs, []string{intent.NativeID}) {
			t.Error("pump wake omitted the exact attachment delivery identity")
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		if revoked.Load() {
			writer.WriteHeader(http.StatusForbidden)
			return
		}
		writer.WriteHeader(http.StatusNoContent)
	}))
	defer authority.Close()
	if err := authorizeWorkMessageWake(t.Context(), authority.URL, "synthetic-test", []string{intent.NativeID}); err != nil {
		t.Fatal("valid owner grant did not authorize wake", err)
	}
	turn, err := nativeWorkMessageInput(intent)
	if err != nil || turn.ID != intent.NativeID || !turn.WorkDelivery || len(turn.Files) != 0 || !strings.Contains(turn.Text, "fixture.md") || strings.Contains(turn.Text, string(content)) {
		t.Fatal("owner-verified path did not reach the model", err)
	}
	prefix := intent.Text + "\n\n"
	if !strings.HasPrefix(turn.Text, prefix) || !json.Valid([]byte(strings.TrimPrefix(turn.Text, prefix))) {
		t.Fatal("work delivery added instructions outside the attachment manifest")
	}
	revoked.Store(true)
	if err := authorizeWorkMessageWake(t.Context(), authority.URL, "synthetic-test", []string{intent.NativeID}); err == nil {
		t.Fatal("the same pump was able to reuse a revoked owner grant")
	}
}

// TestBrokerReadbackDoesNotInterruptOrCancelAbsent records uncertainty rather than resending
// an unseen predecessor input or interrupting an unrelated active execution.
// TestBrokerReadbackDoesNotInterruptOrCancelAbsent фиксирует неопределённость прежней доставки
// без повторной отправки и прерывания текущего исполнения.
func TestBrokerReadbackDoesNotInterruptOrCancelAbsent(t *testing.T) {
	observed := make(chan string, 8)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		observed <- request.Method + " " + request.URL.Path
		if request.Method == http.MethodGet && request.URL.Path == "/api/session/ses_fixture/inbox" {
			writer.Header().Set("Content-Type", "application/json")
			_, _ = writer.Write([]byte(`{"data":[]}`))
			return
		}
		http.NotFound(writer, request)
	}))
	defer server.Close()
	client, err := native.NewClient(server.URL, "opencode", "synthetic-private-password")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	intent := syntheticBrokerDelivery("ses_fixture")
	intent.ReadbackOnly = true
	if receipt := runNativeBrokerDelivery(t.Context(), client, "ses_fixture", intent); receipt.State != "FAILED" || receipt.Reason != runtimecontract.SessionDeliveryCancelOutcomeUnknown {
		t.Fatal("absence under uncertain custody was reported as a successful cancellation")
	}
	intent.Mode, intent.NativeMode, intent.Text = "STOP", "STEER", ""
	if receipt := runNativeBrokerDelivery(t.Context(), client, "ses_fixture", intent); receipt.State != "" {
		t.Fatal("unknown predecessor stop asserted a receipt")
	}
	close(observed)
	var requests []string
	for request := range observed {
		requests = append(requests, request)
	}
	want := []string{"GET /api/session/ses_fixture/inbox", "GET /api/session/ses_fixture/message/" + intent.NativeID}
	if !reflect.DeepEqual(requests, want) {
		t.Fatal("readback executed a mutation or checked the wrong session", requests)
	}
}

// TestBrokerCancellationRejectsPayload checks that cancellation metadata cannot carry old content.
// TestBrokerCancellationRejectsPayload проверяет, что команда отмены не несёт текст или вложения.
func TestBrokerCancellationRejectsPayload(t *testing.T) {
	input := nativeHandshakeInput()
	intent := syntheticBrokerDelivery(input.SessionRef)
	if !validBrokerDelivery(input, intent) {
		t.Fatal("valid owner cancellation metadata was rejected")
	}
	withText := intent
	withText.Text = "revoked synthetic text"
	if validBrokerDelivery(input, withText) {
		t.Fatal("cancel frame can carry revoked text")
	}
	input.Capabilities = append(input.Capabilities, runtimecontract.ArtifactCapability)
	content := []byte("revoked test")
	hash := sha256.Sum256(content)
	intent.Attachments = []runtimecontract.SessionDeliveryAttachment{{
		Ref: "art_" + strings.Repeat("r", 24), Revision: 3, Name: "fixture.txt", MediaType: "text/plain", SHA256: hex.EncodeToString(hash[:]),
		SizeBytes: int64(len(content)),
	}}
	if validBrokerDelivery(input, intent) {
		t.Fatal("cancel frame can carry revoked attachments")
	}
}

// TestBrokerCancellationReadsNativeAfterDelete holds cancellation open while the provider
// either moves the input to history or continues to report it as pending.
// TestBrokerCancellationReadsNativeAfterDelete воспроизводит переход в историю и сохраняющуюся
// очередь после ответа DELETE, чтобы квитанция опиралась на фактическое состояние.
func TestBrokerCancellationReadsNativeAfterDelete(t *testing.T) {
	tests := []struct {
		name      string
		delivered bool
		want      string
	}{
		{name: "delivered during cancellation", delivered: true, want: "DELIVERED"},
		{name: "delete acknowledgement with retained pending item"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			intent := syntheticBrokerDelivery("ses_fixture")
			path := "/api/session/" + intent.SessionRef
			commitment := strings.Repeat("a", 64)
			var deletionObserved atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				switch {
				case request.Method == http.MethodGet && request.URL.Path == path+"/inbox":
					if deletionObserved.Load() && test.delivered {
						_, _ = fmt.Fprint(writer, `{"data":[]}`)
						return
					}
					_, _ = fmt.Fprintf(writer, `{"data":[{"id":%q,"sessionID":%q,"type":"user","payload":{"metadata":{"kodexIntent":%q}}}]}`,
						intent.NativeID, intent.SessionRef, commitment)
				case request.Method == http.MethodDelete && request.URL.Path == path+"/inbox/"+intent.NativeID:
					deletionObserved.Store(true)
					writer.WriteHeader(http.StatusNoContent)
				case request.Method == http.MethodGet && request.URL.Path == path+"/message/"+intent.NativeID && test.delivered:
					_, _ = fmt.Fprintf(writer, `{"data":{"id":%q,"type":"user","metadata":{"kodexIntent":%q}}}`, intent.NativeID, commitment)
				default:
					t.Errorf("unexpected native cancellation operation: %s %s", request.Method, request.URL.Path)
					http.NotFound(writer, request)
				}
			}))
			defer server.Close()
			client, err := native.NewClient(server.URL, "opencode", "synthetic-private-password")
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			receipt := runNativeBrokerDelivery(t.Context(), client, intent.SessionRef, intent)
			if !deletionObserved.Load() || receipt.State != test.want {
				t.Fatalf("cancellation readback state=%q, want %q", receipt.State, test.want)
			}
		})
	}
}
