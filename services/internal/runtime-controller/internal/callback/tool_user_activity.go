package callback

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/repositorybundle"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"golang.org/x/net/html"
)

// attachUserActivity selects caller-visible values only after the operation's own evidence checks.
// Protected catalog pages, audit receipts and raw transport failures retain their separate read paths.
// attachUserActivity выбирает пользовательские поля после проверки квитанции самой операции.
// Закрытые каталоги, аудит и ошибки транспорта не копируются в общую историю.
func attachUserActivity(input runtimecontract.RunnerInput, tool, grantRef string, parameters, arguments map[string]any, result any, toolErr error, receipt string, revision int64) {
	detail := map[string]any{}
	terminal := revision == 2
	success := terminal && toolErr == nil
	data, _ := result.(map[string]any)
	if terminal && toolErr != nil {
		detail["error"] = controlFailureClass(toolErr)
	}
	switch tool {
	case runtimecontract.WorkspacePolicyTool, runtimecontract.ExecutionSnapshotTool:
		if !terminal {
			return
		}
		detail["request"] = "{}"
		if success && data != nil {
			fields := activitySelection(data, "profile", "tools", "commands", "permissions", "command_policy", "maximum_bytes", "maximum_files")
			if tool == runtimecontract.ExecutionSnapshotTool {
				fields = activitySelection(data, "attempt", "runtime_revision_version", "model", "reasoning_effort")
				if process, ok := data["provider_process"].(map[string]any); ok {
					fields["provider_process"] = activitySelection(process, "status", "version", "observation_source")
				}
			}
			detail["response"] = runtimecontract.ActivityJSON(fields)
		}
	case runtimecontract.PublicWebReadTool:
		if page, ok := result.(publicWebText); success && ok {
			switch page.MediaType {
			case "text/html":
				detail["response"] = publicPageText(page.Content)
			case "application/json":
				detail["response"] = runtimecontract.ActivityJSON(json.RawMessage(page.Content))
			default:
				detail["response"] = page.Content
			}
		}
		if toolErr != nil {
			detail["error"] = receipt
		}
	case "invoke_integration", runtimecontract.Context7ResolveTool, runtimecontract.Context7QueryTool, repositorybundle.ToolName:
		for _, grant := range input.IntegrationGrants {
			if grant.Ref != grantRef || grant.ConnectionRef != parameters["connection_ref"] || grant.CapabilityKey != parameters["capability_key"] {
				continue
			}
			if grant.GrantVersion < 1 || grant.ConnectionVersion < 1 {
				return
			}
			detail["grantVersion"] = strconv.FormatInt(grant.GrantVersion, 10)
			detail["connectionVersion"] = strconv.FormatInt(grant.ConnectionVersion, 10)
			operation := map[string]any{"connection": grant.ConnectionName, "operation": grant.Operation, "name": grant.CapabilityName}
			switch tool {
			case "invoke_integration":
				if workspaceGitGrant(grant) {
					fields, _ := arguments["input"].(map[string]any)
					operation["parameters"] = activitySelection(fields, "repository_id", "repository_full_name", "project_id", "project_path", "branch", "head_sha", "base_branch", "base_sha", "expected_old_sha", "title", "body")
				} else {
					operation["parameters"] = arguments["input"]
				}
			case repositorybundle.ToolName:
				operation["parameters"] = activitySelection(arguments, "project_path", "branch", "target_branch", "title")
			default:
				operation["parameters"] = arguments
			}
			if parameters["searchActivity"] != nil {
				operation["method"] = "GET"
			}
			detail["request"] = runtimecontract.ActivityJSON(operation)
			if value, ok := result.(integrationToolResult); ok && success && receipt != toolProjectionUnavailable {
				if value.OK && value.state == "SUCCEEDED" {
					if workspaceGitGrant(grant) {
						var fields map[string]any
						if json.Unmarshal([]byte(value.Result), &fields) == nil {
							detail["response"] = runtimecontract.ActivityJSON(activitySelection(fields, "branch", "head_sha", "number", "url"))
						}
					} else {
						detail["response"] = integrationActivityOutput(value.Result, parameters["searchActivity"] != nil)
					}
				} else if value.ErrorCode != "" {
					detail["error"] = value.ErrorCode
				} else {
					detail["response"] = value.state
				}
			}
			if tool == repositorybundle.ToolName && success && receipt != toolProjectionUnavailable {
				detail["response"] = receipt
			}
			break
		}
		if detail["grantVersion"] == nil {
			return
		}
	case runtimecontract.FileToolRead, runtimecontract.FileToolManifest, runtimecontract.FileToolMetadata, runtimecontract.FileToolSearch, runtimecontract.FileToolPreview:
		detail["request"] = runtimecontract.ActivityJSON(activitySelection(arguments, "purpose", "page_size", "query", "offset_bytes", "maximum_bytes", "revision"))
		if selected, ok := result.(fileReadToolResult); ok {
			data = selected.wire
		}
		if success {
			if entry, ok := data["file"].(map[string]any); ok {
				detail["response"] = runtimecontract.ActivityJSON(activitySelection(entry, "name", "revision", "size_bytes", "media_type"))
			} else if items, ok := data["items"].([]map[string]any); ok {
				files := make([]map[string]any, 0, len(items))
				for _, entry := range items {
					files = append(files, activitySelection(entry, "name", "revision", "size_bytes", "media_type"))
				}
				detail["response"] = runtimecontract.ActivityJSON(map[string]any{"files": files, "total": data["total"]})
			}
		}
	case "delegate_agent", "launch_workflow":
		detail["request"] = runtimecontract.ActivityJSON(activitySelection(arguments, "target_agent_ref", "workflow_step_key", "task", "title", "input", "workflow_ref", "expected_workflow_version"))
		if success {
			detail["response"] = runtimecontract.ActivityJSON(activitySelection(data, "ok", "child_run_ref", "workflow_run_ref"))
		}
	case "find_platform_resources":
		detail["request"] = runtimecontract.ActivityJSON(activitySelection(arguments, "query"))
		if items, ok := data["results"].([]map[string]any); ok && success {
			counts := map[string]int{}
			rows := make([]map[string]any, 0, len(items))
			for _, item := range items {
				kind, _ := item["kind"].(string)
				counts[kind]++
				if kind != "SECRET" {
					rows = append(rows, activitySelection(item, "kind", "project_ref", "ref", "title", "state"))
				}
			}
			// Fit only complete results so that ownership can be rechecked before display.
			// Оставляем только целые строки для повторной проверки полномочий перед показом.
			delete(counts, "SECRET")
			for {
				response := runtimecontract.ActivityJSON(map[string]any{"results": counts, "truncated": data["truncated"], "items": rows, "omitted": len(items) - len(rows)})
				detail["response"] = response
				runtimecontract.AddUserActivity(parameters, detail, 4096)
				saved, _ := parameters[runtimecontract.UserActivityKey].(map[string]any)
				if saved["response"] == response || len(rows) == 0 {
					return
				}
				rows = rows[:len(rows)-1]
			}
		}
	case "get_integration_catalog":
		if arguments["outcomes_read"] != nil {
			return
		}
		request := activitySelection(arguments, "query", "offset")
		if capability, ok := arguments["capability_key"].(string); ok {
			request["capability"] = capability
		}
		detail["request"] = runtimecontract.ActivityJSON(request)
		if items, ok := data["grants"].([]map[string]any); ok && success {
			response := activitySelection(data, "next_offset")
			response["operations"] = len(items)
			// Keep the order of the page, excluding credentials, connection names and access pins.
			// Сохраняем порядок страницы без реквизитов, имён подключений и ссылок на допуски.
			entries := make([]map[string]any, 0, len(items))
			for _, item := range items {
				entry := activitySelection(item, "operation", "risk")
				entry["capability"] = item["capability_key"]
				entries = append(entries, entry)
			}
			response["items"] = entries
			detail["response"] = runtimecontract.ActivityJSON(response)
		}
	case "read_task_session":
		detail["request"] = runtimecontract.ActivityJSON(activitySelection(arguments, "run_ref"))
		if page, ok := result.(taskSessionToolResult); ok && success {
			detail["response"] = runtimecontract.ActivityJSON(map[string]any{"messages": len(page.Messages), "truncated": page.Truncated, "state": page.State})
		}
	case "propose_configuration_plan":
		if success {
			detail["response"] = runtimecontract.ActivityJSON(activitySelection(data, "ok", "plan_version", "plan_revision"))
		}
	case "propose_assistant_metadata", "propose_run_metadata":
		if success {
			detail["response"] = runtimecontract.ActivityJSON(activitySelection(data, "ok", "title_revision"))
		}
	default:
		// Каталоги конфигурации и процессов уже используют проверенные видовые квитанции.
		return
	}
	runtimecontract.AddUserActivity(parameters, detail, 4096)
}

// activitySelection copies only named values without mutating tool arguments or original results.
// activitySelection копирует только указанные поля без изменения исходных аргументов и результата.
func activitySelection(values map[string]any, keys ...string) map[string]any {
	result := map[string]any{}
	for _, key := range keys {
		if value, ok := values[key]; ok {
			result[key] = value
		}
	}
	return result
}

// integrationActivityOutput unwraps the admitted JSON body and preserves real search titles and excerpts.
// integrationActivityOutput извлекает допущенное тело ответа и сохраняет реальные названия и выдержки поиска.
func integrationActivityOutput(summary string, search bool) string {
	var decoded any
	if json.Unmarshal([]byte(summary), &decoded) != nil {
		return summary
	}
	fields, _ := decoded.(map[string]any)
	if body, ok := fields["body_json"].(string); ok {
		if json.Unmarshal([]byte(body), &decoded) != nil {
			return body
		}
		fields, _ = decoded.(map[string]any)
	}
	if search {
		if text, ok := fields["markdown"].(string); ok {
			return text
		}
		if results, ok := fields["results"].([]any); ok {
			rows := make([]map[string]any, 0, len(results))
			for _, raw := range results {
				if row, ok := raw.(map[string]any); ok {
					rows = append(rows, activitySelection(row, "title", "content", "url", "img_src", "engine"))
				}
			}
			return runtimecontract.ActivityJSON(rows)
		}
	}
	if text, ok := decoded.(string); ok {
		return text
	}
	return runtimecontract.ActivityJSON(decoded)
}

// publicPageText extracts text and public absolute links from the bounded page.
// Scripts, hidden fields, form values and link credentials must not reach the history.
// publicPageText извлекает текст и публичные абсолютные ссылки из ограниченной страницы.
// Скрипты, скрытые поля, значения форм и реквизиты ссылок не попадают в историю.
func publicPageText(source string) string {
	doc, err := html.Parse(strings.NewReader(source))
	if err != nil {
		return ""
	}
	var lines []string
	var visit func(*html.Node)
	visit = func(node *html.Node) {
		var address string
		switch node.Type {
		case html.ElementNode:
			switch node.Data {
			case "script", "style", "noscript", "template", "textarea", "form", "iframe", "svg", "object":
				return
			}
			for _, attr := range node.Attr {
				if attr.Key == "hidden" || attr.Key == "aria-hidden" && attr.Val == "true" {
					return
				}
				if node.Data == "a" && attr.Key == "href" {
					address, _ = runtimecontract.PublicWebActivity(attr.Val)["url"].(string)
				}
			}
		case html.TextNode:
			if text := strings.Join(strings.Fields(node.Data), " "); text != "" {
				lines = append(lines, text)
			}
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			visit(child)
		}
		if address != "" {
			lines = append(lines, address)
		}
	}
	visit(doc)
	return strings.Join(lines, "\n")
}
