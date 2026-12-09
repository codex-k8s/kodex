package callback

import (
	"context"
	"encoding/json"
	"net/http"

	controlplanev1 "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// sessionDelivery authenticates the exact runner ticket before forwarding bounded intent claims
// and native observations to the durable owner.
// sessionDelivery проверяет точный ticket перед передачей claim и наблюдения владельцу.
func (server *Server) sessionDelivery(writer http.ResponseWriter, request *http.Request, leaseRef, action string) {
	input, ok := server.authorize(request, leaseRef)
	if !ok || !runtimecontract.HasSessionDeliveryCallbacks(input) {
		http.NotFound(writer, request)
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), server.config.RequestTimeout)
	defer cancel()
	if action == "delivery-receipt" {
		var receipt runtimecontract.SessionDeliveryReceipt
		if decode(request, &receipt, 4096) != nil {
			http.Error(writer, "invalid session delivery receipt", http.StatusBadRequest)
			return
		}
		_, err := server.control.Runtime.RecordSessionDelivery(ctx, &controlplanev1.RecordSessionDeliveryRequest{
			LeaseRef: input.LeaseRef, Fence: input.LeaseFence, Generation: input.LeaseGeneration,
			DeliveryRef: receipt.Ref, ClaimToken: receipt.ClaimToken, NativeId: receipt.NativeID,
			State: receipt.State, Reason: receipt.Reason,
		})
		if err != nil {
			writeControlError(writer, err)
			return
		}
		writer.WriteHeader(http.StatusNoContent)
		return
	}
	result, err := server.control.Runtime.ClaimSessionDelivery(ctx, &controlplanev1.ClaimSessionDeliveryRequest{
		LeaseRef: input.LeaseRef, Fence: input.LeaseFence, Generation: input.LeaseGeneration,
	})
	if err != nil {
		writeControlError(writer, err)
		return
	}
	if result == nil {
		http.Error(writer, "invalid session delivery response", http.StatusBadGateway)
		return
	}
	intent := result.GetIntent()
	if intent == nil {
		writer.WriteHeader(http.StatusNoContent)
		return
	}
	if intent.SessionRef != input.SessionRef {
		http.Error(writer, "session delivery owner mismatch", http.StatusBadGateway)
		return
	}
	resultIntent := runtimecontract.SessionDeliveryIntent{
		Ref: intent.Ref, SessionRef: intent.SessionRef, NativeID: intent.NativeId, Mode: intent.Mode, NativeMode: intent.NativeMode,
		Text: intent.Text, Revision: intent.Revision, ClaimToken: intent.ClaimToken, ReadbackOnly: intent.ReadbackOnly,
	}
	for _, file := range intent.GetAttachments() {
		resultIntent.Attachments = append(resultIntent.Attachments, runtimecontract.SessionDeliveryAttachment{
			Ref: file.GetRef(), Name: file.GetName(), MediaType: file.GetMediaType(), SHA256: file.GetSha256(),
			SizeBytes: file.GetSizeBytes(), Content: file.GetContent(),
		})
	}
	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(resultIntent)
}
