package integration

import (
	"encoding/json"
	"net/http"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
)

// isCrawlRead restricts the larger response budget and failure mapping to the exact managed GET binding.
// isCrawlRead ограничивает увеличенный бюджет ответа и разбор ошибок точной управляемой привязкой GET.
func isCrawlRead(capability integrationpackage.Capability) bool {
	return capability.Operation == integrationpackage.CrawlReadOperation &&
		integrationpackage.ManagedSearchOperation(capability) &&
		capability.OpenAPI.ServerOrigin == integrationpackage.Crawl4AIOrigin && capability.OpenAPI.OperationID == "crawlRead"
}

// openAPIResponseLimit reserves room for fifty 320-byte URLs and JSON framing without raising the generic adapter limit.
// openAPIResponseLimit оставляет место для пятидесяти адресов по 320 байт и обрамления JSON, сохраняя общий предел адаптера.
func openAPIResponseLimit(capability integrationpackage.Capability) int {
	if isCrawlRead(capability) {
		return 20 << 10
	}
	return maximumHTTPSJSONBodyBytes
}

// crawlReadFailure only accepts an exact single-code reader envelope. Extra and duplicate fields, upstream text and unknown codes stay private.
// crawlReadFailure принимает только точный ответ обработчика с одним кодом. Лишние и повторные поля, тексты источника и неизвестные коды остаются закрытыми.
func crawlReadFailure(call providerCall, body []byte) error {
	var failure struct {
		Code string `json:"error"`
	}
	if call.BaseURL != integrationpackage.Crawl4AIOrigin || call.Method != http.MethodGet || call.Path != "/md" ||
		!isCrawlRead(call.Capability) || len(body) > 64 || json.Unmarshal(body, &failure) != nil ||
		!integrationpackage.CrawlReadFailure(call.Capability.Operation, failure.Code) ||
		string(body) != `{"error":"`+failure.Code+`"}` {
		return statusError(http.StatusUnprocessableEntity)
	}
	return &SafeError{Code: failure.Code, ProviderHTTPStatus: http.StatusUnprocessableEntity}
}
