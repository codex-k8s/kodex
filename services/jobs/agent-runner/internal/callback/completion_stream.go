package callback

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/codex-k8s/kodex/libs/go/observability/errorclass"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/jobs/agent-runner/internal/model"
)

// deliverCompletion bounds large transfers separately from control callbacks. The original delivery
// window covers backoff and retries; a successful turn additionally gets one file transfer budget.
// deliverCompletion ограничивает большие передачи отдельно от управляющих запросов. Прежнее окно
// доставки покрывает повторы и задержки. Успешному ходу добавляется один бюджет передачи файлов.
func (client *Client) deliverCompletion(ctx context.Context, input model.Input, payload runtimecontract.RunnerCompletionRequest) error {
	// Манифест сериализуется заново при каждой попытке. Отделяем все изменяемые
	// метаданные от вызывающего кода до открытия первого файла.
	payload.Artifacts = slices.Clone(payload.Artifacts)
	if payload.NativeSession != nil {
		checkpoint := *payload.NativeSession
		payload.NativeSession = &checkpoint
	}
	if payload.ProviderDiagnostic != nil {
		diagnostic := *payload.ProviderDiagnostic
		payload.ProviderDiagnostic = &diagnostic
	}
	delays := client.retryDelays
	if delays == nil {
		delays = defaultCallbackRetryDelays[:]
	}
	budget := callbackDeliveryTimeout
	if len(payload.Artifacts) > 0 {
		budget = runtimecontract.ShorterTimeout(budget+runtimecontract.CompletionStreamTimeout, input.EnvironmentPolicy.Resources.ResultTransferSeconds)
	} else if !payload.Success {
		ctx = context.WithoutCancel(ctx)
	}
	delivery, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	endpoint := *client.base
	endpoint.Path = "/v1/executions/" + url.PathEscape(input.LeaseRef) + "/complete"
	started := time.Now()
	attempts := 0
	err := client.retryCallback(delivery, delays, runtimecontract.CompletionStreamTimeout, func(attempt context.Context) (bool, error) {
		attempts++
		return client.sendCompletion(attempt, input, endpoint.String(), payload)
	})
	client.logCompletion(ctx, payload, attempts, started, err)
	return err
}

// sendCompletion joins the pipe producer on every exit. An early reply closes the reader so even
// a blocked write terminates. A local source error or incomplete successful upload never confirms commit.
// sendCompletion дожидается отправителя при любом исходе. Ранний ответ закрывает читатель и снимает
// блокировку записи. Ошибка источника или неполная выгрузка с успешным ответом исключает подтверждение.
func (client *Client) sendCompletion(ctx context.Context, input model.Input, endpoint string, payload runtimecontract.RunnerCompletionRequest) (bool, error) {
	attempt, cancel := context.WithTimeout(ctx, runtimecontract.CompletionStreamTimeout)
	defer cancel()
	reader, writer := io.Pipe()
	request, err := http.NewRequestWithContext(attempt, http.MethodPost, endpoint, reader)
	if err != nil {
		reader.Close()
		writer.Close()
		return false, errorclass.Wrap("create runtime callback request", err)
	}
	request.Header.Set("Authorization", "Bearer "+client.token)
	bindExecutionHeaders(request, input, "complete")
	request.Header.Set("Content-Type", runtimecontract.CompletionMediaType)
	sender := client.files
	if sender == nil {
		// Изолированный транспорт без общего клиента файлов сохраняет ту же привязку и запрет переходов.
		sender = &http.Client{Transport: client.http.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	done := make(chan error, 1)
	go func() {
		streamErr := runtimecontract.WriteCompletionStream(writer, payload)
		_ = writer.CloseWithError(streamErr)
		done <- streamErr
	}()
	response, sendErr := sender.Do(request)
	_ = reader.Close()
	streamErr := <-done
	if response != nil {
		defer response.Body.Close()
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 16<<10))
	}
	if streamErr != nil && !errors.Is(streamErr, io.ErrClosedPipe) {
		return false, errorclass.Wrap("encode runtime completion stream", streamErr)
	}
	if sendErr != nil {
		return true, errorclass.Wrap("runtime callback is unavailable", sendErr)
	}
	if response.StatusCode != http.StatusNoContent {
		return retryableCallbackStatus(response.StatusCode), errorclass.HTTPStatus("runtime callback rejected request with status "+strconv.Itoa(response.StatusCode), response.StatusCode)
	}
	if streamErr != nil {
		return false, errorclass.Wrap("incomplete runtime completion stream", streamErr)
	}
	return false, nil
}
