package callback

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/codex-k8s/kodex/libs/go/repositorybundle/gittransfer"
	"io"
	"net/http"
	"net/url"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
)

// ClaimSessionDelivery requests one owner-claimed input using this execution's ticket and bindings.
// ClaimSessionDelivery запрашивает одно намерение владельца с ticket и привязками текущего исполнения.
func (client *Client) ClaimSessionDelivery(ctx context.Context, input model.Input) (runtimecontract.SessionDeliveryIntent, bool, error) {
	response, err := client.boundCallbackRequest(ctx, input, "delivery-claim", nil)
	if err != nil {
		return runtimecontract.SessionDeliveryIntent{}, false, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNoContent {
		return runtimecontract.SessionDeliveryIntent{}, false, nil
	}
	var intent runtimecontract.SessionDeliveryIntent
	raw, err := io.ReadAll(io.LimitReader(response.Body, runtimecontract.MaximumSessionDeliveryWireBytes+1))
	defer clear(raw)
	if err != nil || len(raw) > runtimecontract.MaximumSessionDeliveryWireBytes || response.StatusCode != http.StatusOK ||
		internalrpcauth.DecodeStrictJSON(raw, &intent) != nil || intent.SessionRef != input.SessionRef || intent.ClaimToken == "" {
		return runtimecontract.SessionDeliveryIntent{}, false, errors.New("owner session delivery claim was rejected")
	}
	return intent, true, nil
}

// ConfirmSessionDelivery submits a receipt for the exact owner claim without interpreting ambiguous HTTP responses.
// ConfirmSessionDelivery отправляет квитанцию той же записи владельца, сохраняя неопределённость ответа HTTP.
func (client *Client) ConfirmSessionDelivery(ctx context.Context, input model.Input, receipt runtimecontract.SessionDeliveryReceipt) error {
	response, err := client.boundCallbackRequest(ctx, input, "delivery-receipt", receipt)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return errors.New("owner session delivery receipt was rejected")
	}
	return nil
}

// ServeSessionDeliveryAccess resolves a bounded broker request via the exact execution ticket.
// ServeSessionDeliveryAccess проверяет краткий запрос брокера с ticket текущего исполнения.
func (client *Client) ServeSessionDeliveryAccess(writer http.ResponseWriter, request *http.Request, input model.Input) {
	if request.Method != http.MethodPost || request.URL.RawQuery != "" || request.URL.RawPath != "" || request.URL.ForceQuery ||
		request.URL.Path != "/v1/executions/"+input.LeaseRef+"/delivery-access" {
		http.NotFound(writer, request)
		return
	}
	var access runtimecontract.SessionDeliveryAccessRequest
	raw, err := io.ReadAll(io.LimitReader(request.Body, 8<<10+1))
	if err != nil || len(raw) > 8<<10 || internalrpcauth.DecodeStrictJSON(raw, &access) != nil || !access.Valid() {
		http.Error(writer, "invalid model file authorization request", http.StatusBadRequest)
		return
	}
	allowed, err := client.AuthorizeSessionDelivery(request.Context(), input, access)
	switch {
	case err != nil:
		http.Error(writer, "model file authorization is unavailable", http.StatusServiceUnavailable)
	case allowed:
		writer.WriteHeader(http.StatusNoContent)
	default:
		writer.WriteHeader(http.StatusForbidden)
	}
}

// AuthorizeSessionDelivery distinguishes an explicit denial from uncertain transport for
// both workspace preparation and the independent checks before each model request.
// AuthorizeSessionDelivery отличает явный отказ от сбоя связи при подготовке файлов
// и при независимых проверках перед каждым запросом к модели.
func (client *Client) AuthorizeSessionDelivery(ctx context.Context, input model.Input, access runtimecontract.SessionDeliveryAccessRequest) (bool, error) {
	if !access.Valid() {
		return false, errors.New("invalid session delivery access")
	}
	response, err := client.boundCallbackRequest(ctx, input, "delivery-access", access)
	if err != nil {
		return false, err
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusNoContent:
		return true, nil
	case http.StatusForbidden:
		return false, nil
	default:
		return false, errors.New("owner session delivery authorization is unavailable")
	}
}

// OpenDeliveryArtifact opens one claim-bound stream through the private file HTTP client.
// The caller must close it and verify the actual count and digest before making a file visible.
// OpenDeliveryArtifact открывает поток точного назначения через закрытый файловый HTTP-клиент.
// Вызывающий закрывает поток и сверяет длину и дайджест байтов до публикации файла.
func (client *Client) OpenDeliveryArtifact(ctx context.Context, input model.Input, binding runtimecontract.SessionDeliveryArtifactBinding) (io.ReadCloser, error) {
	if !binding.Valid() {
		return nil, errors.New("invalid session delivery artifact binding")
	}
	response, err := client.boundCallbackRequest(ctx, input, "delivery-artifact", binding)
	if err != nil {
		return nil, err
	}
	file := binding.Attachment
	if response.StatusCode != http.StatusOK || response.ContentLength != file.SizeBytes ||
		response.Header.Get("Content-Type") != file.MediaType || response.Header.Get("X-Kodex-Artifact-Digest") != "sha256:"+file.SHA256 ||
		len(response.Header.Values("Content-Type")) != 1 || len(response.Header.Values("X-Kodex-Artifact-Digest")) != 1 ||
		response.Header.Get("Content-Encoding") != "" || response.Uncompressed {
		_ = response.Body.Close()
		return nil, errors.New("session delivery artifact response rejected")
	}
	return response.Body, nil
}

// boundCallbackRequest posts to the exact callback path and does not inherit caller headers.
// boundCallbackRequest отправляет запрос на точный callback path без пользовательских заголовков.
func (client *Client) boundCallbackRequest(ctx context.Context, input model.Input, method string, payload any) (*http.Response, error) {
	var raw []byte
	if payload != nil {
		var err error
		raw, err = json.Marshal(payload)
		limit := 8 << 10
		if _, ok := payload.(gittransfer.Request); ok && method == gittransfer.CallbackMethod {
			limit = 1 << 20
		}
		if err != nil || len(raw) > limit {
			return nil, errors.New("invalid callback body")
		}
		defer clear(raw)
	}
	endpoint := *client.base
	endpoint.Path = "/v1/executions/" + url.PathEscape(input.LeaseRef) + "/" + method
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(raw))
	if err != nil {
		return nil, errors.New("invalid bound callback request")
	}
	request.Header.Set("Authorization", "Bearer "+client.token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	bindExecutionHeaders(request, input, method)
	transport := client.http
	switch binding := payload.(type) {
	case gittransfer.Request:
		transport = client.files
	case webFileRequest:
		transport = client.files
		request.Header.Set("Accept", "application/octet-stream")
		request.Header.Set("Accept-Encoding", "identity")
	case runtimecontract.SessionDeliveryArtifactBinding:
		transport = client.files
		request.Header.Set("Accept", binding.Attachment.MediaType)
		request.Header.Set("Accept-Encoding", "identity")
	}
	response, err := transport.Do(request)
	if err != nil {
		return nil, errors.New("bound callback is unavailable")
	}
	return response, nil
}
