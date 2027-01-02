package callback

import (
	"context"
	"io"
	"net/http"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
	"github.com/codex-k8s/kodex/libs/go/repositorybundle/gittransfer"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
)

// GitTransfer binds a private file callback to one frozen execution. The model socket never receives these bytes.
// GitTransfer привязывает закрытый файловый вызов к одному исполнению. Байты не попадают в сокет модели.
func (client *Client) GitTransfer(input model.Input) gittransfer.Call {
	return func(ctx context.Context, payload gittransfer.Request) (gittransfer.Response, error) {
		var result gittransfer.Response
		if client.files == nil {
			return result, gittransfer.ErrTransfer
		}
		response, err := client.boundCallbackRequest(ctx, input, gittransfer.CallbackMethod, payload)
		if err != nil {
			return result, gittransfer.ErrTransfer
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK || response.Header.Get("Content-Type") != "application/json" {
			return result, gittransfer.ErrTransfer
		}
		raw, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
		defer clear(raw)
		if err != nil || len(raw) > 1<<20 || internalrpcauth.DecodeStrictJSON(raw, &result) != nil {
			return gittransfer.Response{}, gittransfer.ErrTransfer
		}
		return result, nil
	}
}
