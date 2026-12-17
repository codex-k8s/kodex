package integrationpackage

// Fixed internal origins isolate the operator-provided search CA from all other providers.
// Точные внутренние адреса изолируют предоставленный оператором CA поиска от остальных провайдеров.
const (
	SearXNGOrigin  = "https://searxng.kodex-integrations.svc"
	Crawl4AIOrigin = "https://crawl4ai.kodex-integrations.svc"
)

// ManagedSearchOrigin recognizes only canonical HTTPS base URLs, without aliases, paths or explicit ports.
// ManagedSearchOrigin принимает только канонические базовые адреса HTTPS без псевдонимов, путей и портов.
func ManagedSearchOrigin(origin string) bool {
	return origin == SearXNGOrigin || origin == Crawl4AIOrigin
}

// ManagedSearchOperation checks the closed internal route table independently of an imported package.
// ManagedSearchOperation проверяет закрытый список внутренних маршрутов независимо от импортированного пакета.
func ManagedSearchOperation(c Capability) bool {
	b := c.OpenAPI
	if b == nil || b.AuthScheme != "BEARER" || b.AuthHeader != "" || b.IdempotencyHeader != "" {
		return false
	}
	if b.ServerOrigin == Crawl4AIOrigin && b.Method == "POST" && b.Path == "/md" {
		return b.OperationID == "crawlMarkdown" && c.Risk == "WRITE" && c.ApprovalPolicy == "HUMAN_EACH_EFFECT"
	}
	if b.Method != "GET" || c.Risk != "READ" || c.ApprovalPolicy != "NONE" {
		return false
	}
	switch b.ServerOrigin {
	case SearXNGOrigin:
		return b.Path == "/config" && b.OperationID == "searxngConfig" || b.Path == "/search" && b.OperationID == "searxngSearch"
	case Crawl4AIOrigin:
		return b.Path == "/health" && b.OperationID == "crawlHealth" || b.Path == "/md" && b.OperationID == "crawlRead"
	}
	return false
}
