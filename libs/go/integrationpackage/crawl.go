package integrationpackage

// CrawlReadOperation identifies the imported GET operation derived from crawlRead, excluding the separately gated POST.
// CrawlReadOperation задаёт идентификатор GET из crawlRead и исключает отдельный POST с подтверждением.
const CrawlReadOperation = "openapi.op.52f7ff1b17fb2b34"

// CrawlReadFailure accepts only reader categories that can be stored in a failed invocation without exposing source data.
// CrawlReadFailure допускает для неуспешного вызова только категории обработчика, не раскрывающие данные источника.
func CrawlReadFailure(operation, code string) bool {
	if operation != CrawlReadOperation {
		return false
	}
	switch code {
	case "CRAWL_TIMEOUT", "CRAWL_DNS", "CRAWL_HTTP_STATUS", "CRAWL_REDIRECT", "CRAWL_POLICY",
		"CRAWL_MIME", "CRAWL_LIMIT", "CRAWL_EMPTY", "CRAWL_ENCODING", "CRAWL_TRANSPORT", "CRAWL_CONVERSION":
		return true
	}
	return false
}
