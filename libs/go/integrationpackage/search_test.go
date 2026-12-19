package integrationpackage

import "testing"

// TestSearchServiceRoutes rejects method, origin, credential and approval changes at the direct trust boundary.
// TestSearchServiceRoutes отклоняет изменения метода, адреса, реквизита и согласования на прямом маршруте.
func TestSearchServiceRoutes(t *testing.T) {
	for _, row := range []struct{ origin, method, path, operation, risk, approval string }{
		{SearXNGOrigin, "GET", "/config", "searxngConfig", "READ", "NONE"},
		{SearXNGOrigin, "GET", "/search", "searxngSearch", "READ", "NONE"},
		{Crawl4AIOrigin, "GET", "/health", "crawlHealth", "READ", "NONE"},
		{Crawl4AIOrigin, "GET", "/md", "crawlRead", "READ", "NONE"},
		{Crawl4AIOrigin, "POST", "/md", "crawlMarkdown", "WRITE", "HUMAN_EACH_EFFECT"},
	} {
		b := OpenAPIHTTP{ServerOrigin: row.origin, Method: row.method, Path: row.path, OperationID: row.operation, AuthScheme: "BEARER"}
		c := Capability{OpenAPI: &b, Risk: row.risk, ApprovalPolicy: row.approval}
		if !ManagedSearchOperation(c) {
			t.Fatal(row.operation)
		}
		for _, change := range []func(*OpenAPIHTTP){
			func(x *OpenAPIHTTP) { x.Method = "PUT" },
			func(x *OpenAPIHTTP) { x.ServerOrigin += ".other.invalid" },
			func(x *OpenAPIHTTP) { x.Path = "/admin" },
			func(x *OpenAPIHTTP) { x.AuthScheme = "NONE" },
			func(x *OpenAPIHTTP) { x.IdempotencyHeader = "Other" },
		} {
			copyBinding := b
			change(&copyBinding)
			c.OpenAPI = &copyBinding
			if ManagedSearchOperation(c) {
				t.Fatal("unapproved route", row.operation)
			}
		}
		c.OpenAPI = &b
		c.Risk = "READ"
		c.ApprovalPolicy = "NONE"
		if b.Method == "POST" && ManagedSearchOperation(c) {
			t.Fatal("POST lost approval")
		}
	}
}
