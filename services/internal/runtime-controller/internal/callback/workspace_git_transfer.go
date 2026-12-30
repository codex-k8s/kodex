package callback

import (
	"context"
	"encoding/json"
	"io"
	"net/http"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
	"github.com/codex-k8s/kodex/libs/go/repositorybundle/gittransfer"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// gitTransfer forwards only typed execution-bound bytes with an exact grant and ticket.
// The owner separately checks live authority and either the push target or the successful fetch.
// gitTransfer передаёт типизированные части по точному разрешению и билету исполнения.
// Владелец отдельно проверяет действующий доступ и цель публикации либо квитанцию чтения.
func (server *Server) gitTransfer(writer http.ResponseWriter, request *http.Request, leaseRef string) {
	input, ok := server.authorize(request, leaseRef)
	if !ok || request.URL.Path != "/v1/executions/"+input.LeaseRef+"/"+gittransfer.CallbackMethod {
		http.NotFound(writer, request)
		return
	}
	defer request.Body.Close()
	var r gittransfer.Request
	raw, err := io.ReadAll(io.LimitReader(request.Body, (1<<20)+1))
	defer clear(raw)
	if err != nil || len(raw) > 1<<20 || internalrpcauth.DecodeStrictJSON(raw, &r) != nil || r.Grant == "" {
		writer.WriteHeader(http.StatusBadRequest)
		return
	}
	pin := &cp.WorkspaceGitExecution{LeaseRef: input.LeaseRef, Fence: input.LeaseFence, Generation: input.LeaseGeneration, GrantRef: r.Grant}
	ctx, cancel := context.WithTimeout(request.Context(), server.config.RequestTimeout)
	defer cancel()
	var out gittransfer.Response
	if p := r.Part; p != nil && p.Valid() && r.Offset == 0 && r.Ref == "" && r.Invocation == "" && gittransfer.ValidDigest(r.Target) && runtimecontract.RuntimeWorkspaceGitTransfer(input, r.Grant, "push") {
		ack, err := server.control.Runtime.StageWorkspaceGitPush(ctx, &cp.StageWorkspaceGitPushRequest{Execution: pin, Mutation: &cp.MutationContext{IdempotencyKey: p.Key(pin.LeaseRef, pin.GrantRef, r.Target)}, TargetSha256: r.Target, Part: &cp.WorkspaceGitPart{Offset: p.Offset, TotalBytes: p.Total, BundleSha256: p.Digest, PartSha256: p.Checksum, Content: p.Content}})
		if err != nil {
			writeControlError(writer, err)
			return
		}
		out.Ref, out.Next = ack.GetBundleRef(), ack.GetNextOffset()
		if !gittransfer.ValidRef(out.Ref) || out.Next != p.Offset+int64(len(p.Content)) {
			writer.WriteHeader(http.StatusBadGateway)
			return
		}
	} else if r.Part == nil && r.Target == "" && r.Invocation != "" && gittransfer.ValidRef(r.Ref) && r.Offset >= 0 && r.Offset < gittransfer.MaximumBytes && r.Offset%gittransfer.PartSize == 0 && runtimecontract.RuntimeWorkspaceGitTransfer(input, r.Grant, "fetch") {
		response, err := server.control.Runtime.ReadWorkspaceGitFetch(ctx, &cp.ReadWorkspaceGitFetchRequest{Execution: pin, InvocationRef: r.Invocation, BundleRef: r.Ref, Offset: r.Offset})
		if err != nil {
			writeControlError(writer, err)
			return
		}
		p := response.GetPart()
		out.Part = &gittransfer.Part{Offset: p.GetOffset(), Total: p.GetTotalBytes(), Digest: p.GetBundleSha256(), Checksum: p.GetPartSha256(), Content: p.GetContent()}
		if out.Part.Offset != r.Offset || !out.Part.Valid() {
			writer.WriteHeader(http.StatusBadGateway)
			return
		}
	} else {
		writer.WriteHeader(http.StatusForbidden)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(writer).Encode(out)
}
