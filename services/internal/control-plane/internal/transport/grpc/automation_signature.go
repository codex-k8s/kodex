package grpc

import (
	"bytes"
	"context"

	pb "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// readAutomationSignature copies the received bytes without treating transport input as proof.
// readAutomationSignature копирует байты, не считая принятые данные доказательством.
func readAutomationSignature(v *pb.AutomationSignature) value.AutomationSignature {
	return value.AutomationSignature{DeliveryID: v.GetDeliveryId(), Origin: v.GetOrigin(), TimestampSeconds: v.GetTimestampSeconds(), Signature: bytes.Clone(v.GetSignature())}
}

// ReceiveAutomationEvent preserves exact input bytes until the owner's verification and commit.
// ReceiveAutomationEvent сохраняет точные байты ввода до проверки и фиксации владельцем.
func (server *Server) ReceiveAutomationEvent(ctx context.Context, in *pb.ReceiveAutomationEventRequest) (*pb.ReceiveAutomationEventResponse, error) {
	p, err := principal(ctx, pb.InteractionWorkService_ReceiveAutomationEvent_FullMethodName)
	if err != nil {
		return nil, err
	}
	receipt, err := server.service.ReceiveAutomationEvent(ctx, p, in.GetEndpointRef(), readAutomationSignature(in.GetSignature()), in.GetBodyJson())
	if err != nil {
		return nil, transportError(err)
	}
	return &pb.ReceiveAutomationEventResponse{EventRef: receipt.Ref, Duplicate: receipt.Duplicate}, nil
}
