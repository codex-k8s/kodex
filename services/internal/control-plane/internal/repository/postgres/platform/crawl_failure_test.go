package platform

import (
	"testing"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
)

// TestReaderFailureScope checks that a reader refusal cannot carry provider output or be used as a connection test or a write failure.
// TestReaderFailureScope проверяет запрет выдачи данных при отказе чтения и переноса причины в проверку подключения либо операцию записи.
func TestReaderFailureScope(t *testing.T) {
	for _, code := range []string{"CRAWL_TIMEOUT", "CRAWL_DNS", "CRAWL_HTTP_STATUS", "CRAWL_REDIRECT", "CRAWL_POLICY", "CRAWL_MIME", "CRAWL_LIMIT", "CRAWL_EMPTY", "CRAWL_ENCODING", "CRAWL_TRANSPORT", "CRAWL_CONVERSION"} {
		if !safeInvocationError(integrationpackage.CrawlReadOperation, code, "") ||
			safeIntegrationErrorCode(code) || safeInvocationError(integrationpackage.CrawlReadOperation, code, "PRIVATE") ||
			safeInvocationError("openapi.op.2297b043a784ec57", code, "") ||
			safeInvocationError(integrationpackage.CrawlReadOperation, code+"_PRIVATE", "") {
			t.Fatalf("incorrect invocation scope for %s", code)
		}
	}
}
