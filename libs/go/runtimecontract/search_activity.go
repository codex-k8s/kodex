package runtimecontract

import (
	"encoding/json"
	"strconv"
	"strings"
)

const (
	// searchSourceLimit bounds the number of addresses included in a single activity record.
	// searchSourceLimit ограничивает число адресов в одной записи истории.
	searchSourceLimit = 20
	// searchDetailBudget limits the serialized detail including the original search parameters.
	// searchDetailBudget ограничивает размер записи с учётом исходных параметров поиска.
	searchDetailBudget = 3072
	// searchCapability selects only the reviewed SearXNG search endpoint.
	// searchCapability выбирает только проверенный поисковый метод SearXNG.
	searchCapability = "op.4561657f86a58366"
	// readerCapability selects the read-only Crawl4AI method and excludes the separate POST.
	// readerCapability выбирает метод чтения Crawl4AI и исключает отдельный POST.
	readerCapability = "op.52f7ff1b17fb2b34"
)

// SearchActivityGrant accepts only the reviewed Git packages and their UI-normalized copies.
// A renamed or updated package keeps the normal invocation receipt until explicitly reviewed.
// SearchActivityGrant принимает только проверенные Git-пакеты и их копии с источником UI.
// Для изменённого пакета до отдельной проверки сохраняется стандартная квитанция вызова.
func SearchActivityGrant(grant RunnerIntegrationGrant) bool {
	if grant.DefinitionKey != "openapi-mcp" || grant.Risk != "READ" || grant.Operation != "openapi."+grant.CapabilityKey || grant.GrantVersion < 1 || grant.ConnectionVersion < 1 {
		return false
	}
	switch grant.CapabilityKey {
	case searchCapability:
		return grant.DefinitionVersion == "1.0.0" && closedString(grant.DefinitionDigest, "c0618006a05e2044c8d041dfe0e2ad42a0a6642b4ba3fa1afef9044b0313c2d5", "f32b691f0e54742db91b96696f74ddf25612470d794f7ed59368f6973e7159c0")
	case readerCapability:
		if grant.DefinitionVersion == "1.2.0" {
			return closedString(grant.DefinitionDigest, "be4c826242c564ec535f4ee228202e8dae1a3f101514d98e513139394d32c61b", "7408903aa30ed20ef17dceff9d785e5b65a589e4219ce532d175176d84a8c88a")
		}
		return grant.DefinitionVersion == "1.1.0" && closedString(grant.DefinitionDigest, "a97ae93ca78e7c0e1b971b29944e2c2580c5ba93d6dfe5c59beaa3e727132ac6", "ed67ddb5d69378f2997792b572b6042625f1d538e8de657d968b4a6681d6dc29")
	}
	return false
}

// activityURL strips queries and omits suspect hosts, credentials and oversized paths.
// activityURL убирает параметры и отбрасывает подозрительные узлы, реквизиты и длинные пути.
func activityURL(raw string) string {
	target, err := ParseRuntimeWebReadURL(raw)
	if err != nil || !readableActivityText(target.Host) || !readableActivityText(target.Path) {
		return ""
	}
	target.RawQuery = ""
	target.ForceQuery = false
	if text := target.String(); len(text) <= 320 {
		return text
	}
	return ""
}

// searchEngine accepts one published engine identifier without selectors or extra text.
// searchEngine принимает одно имя источника без списков и дополнительного текста.
func searchEngine(name string) bool {
	return closedString(name, "bing", "bing images", "yandex", "yandex images", "duckduckgo", "wikipedia", "braveapi")
}

// searchEngines retains only published engine selectors, without copying free-form strings.
// searchEngines оставляет только опубликованные поисковые системы без произвольного текста.
func searchEngines(value string) bool {
	if len(value) > 100 {
		return false
	}
	for _, name := range strings.Split(value, ",") {
		if !searchEngine(name) {
			return false
		}
	}
	return true
}

// SearchActivity projects public request coordinates and bounded response facts only. A byte count
// is measured on the decoded Markdown, and search sources never include snippets or query strings.
// SearchActivity оставляет открытые параметры и ограниченную сводку ответа. Объём измеряется
// по декодированному Markdown. Источники не содержат фрагментов выдачи и параметров адреса.
func SearchActivity(grant RunnerIntegrationGrant, input map[string]any, summary, code string) map[string]any {
	if !SearchActivityGrant(grant) {
		return nil
	}
	query, ok := input["query"].(map[string]any)
	if !ok {
		return nil
	}
	fields := map[string]any{"grantVersion": strconv.FormatInt(grant.GrantVersion, 10), "connectionVersion": strconv.FormatInt(grant.ConnectionVersion, 10)}
	if grant.CapabilityKey == searchCapability {
		if term, ok := query["q"].(string); ok && validPublicSearch(term) && readableActivityText(term) {
			fields["search"] = term
		}
		if engines, ok := query["engines"].(string); ok && searchEngines(engines) {
			fields["engines"] = engines
		}
		if closedString(query["language"], "ru-RU", "ru", "en", "all") {
			fields["language"] = query["language"]
		}
		if boundedInteger(query["pageno"], 1, 10) {
			fields["page"] = query["pageno"]
		}
		if query["format"] == "json" {
			fields["format"] = "json"
		}
	} else {
		if url, ok := query["url"].(string); ok && activityURL(url) != "" {
			fields["url"] = activityURL(url)
		}
		if query["f"] == "raw" {
			fields["format"] = "raw"
		}
	}
	if searchError(code) {
		fields["error"] = code
	}
	var envelope struct {
		Body string `json:"body_json"`
	}
	if len(summary) > 0 && len(summary) <= 64<<10 && json.Unmarshal([]byte(summary), &envelope) == nil {
		appendSearchResponse(fields, grant.CapabilityKey, envelope.Body)
	}
	if !ValidSearchActivity(grant.CapabilityKey, fields) {
		return nil
	}
	return fields
}

// searchError publishes only recognized operator-safe codes without reflecting upstream messages.
// searchError публикует только известные коды без передачи текстов ошибок внешней службы.
func searchError(value any) bool {
	return closedString(value, "INTEGRATION_REQUEST_REJECTED", "INTEGRATION_RESPONSE_INVALID", "INTEGRATION_CREDENTIAL_UNAVAILABLE", "INTEGRATION_CONFIGURATION_INVALID", "INTEGRATION_AUTH_REJECTED", "INTEGRATION_RATE_LIMITED", "INTEGRATION_UNAVAILABLE", "INTEGRATION_OUTCOME_UNKNOWN")
}

// searchFailureCodes maps exact upstream labels to safe categories. An ambiguous duplicate
// suppresses the breakdown without changing the original error count.
// searchFailureCodes переводит точные метки источников в безопасные категории. При повторе
// одного имени пропускает неоднозначную разбивку, сохраняя исходный счётчик.
func searchFailureCodes(rows []json.RawMessage) map[string]any {
	codes := make(map[string]any)
	seen := make(map[string]bool)
	for _, row := range rows {
		var pair []string
		if json.Unmarshal(row, &pair) != nil || len(pair) != 2 || !searchEngine(pair[0]) {
			continue
		}
		name := pair[0]
		if seen[name] {
			return nil
		}
		seen[name] = true
		switch pair[1] {
		case "CAPTCHA":
			codes[name] = "CAPTCHA"
		case "too many requests":
			codes[name] = "RATE_LIMITED"
		case "access denied":
			codes[name] = "ACCESS_DENIED"
		case "timeout":
			codes[name] = "TIMEOUT"
		case "proxy error":
			codes[name] = "PROXY_ERROR"
		case "unavailable":
			codes[name] = "UNAVAILABLE"
		case "parsing error":
			codes[name] = "PARSE_ERROR"
		}
	}
	return codes
}

// validSearchFailures requires a measured response and limits the breakdown to known codes.
// validSearchFailures требует измеренный ответ и разрешает только известные коды ошибок.
func validSearchFailures(fields map[string]any) bool {
	codes, ok := fields["engineFailures"].(map[string]any)
	if !ok || len(codes) == 0 || !boundedInteger(fields["unresponsiveCount"], int64(len(codes)), 32768) ||
		!boundedInteger(fields["resultCount"], 0, 32768) || fields["error"] != nil {
		return false
	}
	for name, code := range codes {
		if !searchEngine(name) || !closedString(code, "CAPTCHA", "RATE_LIMITED", "ACCESS_DENIED", "PARSE_ERROR", "TIMEOUT", "PROXY_ERROR", "UNAVAILABLE") {
			return false
		}
	}
	return true
}

// validSearchStatus ties the optional outcome to measured counts and never infers it from an old receipt.
// validSearchStatus связывает необязательный итог с измеренными счётчиками и не выводит его из старой квитанции.
func validSearchStatus(fields map[string]any, status any) bool {
	if fields["error"] != nil || !boundedInteger(fields["resultCount"], 0, 32768) || !boundedInteger(fields["unresponsiveCount"], 0, 32768) {
		return false
	}
	empty := boundedInteger(fields["resultCount"], 0, 0)
	failed := !boundedInteger(fields["unresponsiveCount"], 0, 0)
	return status == "MATCH" && !empty && !failed || status == "NO_MATCH" && empty && !failed ||
		status == "PARTIAL" && failed || status == "UNAVAILABLE" && empty && failed
}

// appendSearchResponse decodes the two approved response shapes and ignores all other documents.
// appendSearchResponse разбирает две разрешённые формы ответа и игнорирует любые иные документы.
func appendSearchResponse(fields map[string]any, key, body string) {
	var data struct {
		Results []struct {
			URL    string `json:"url"`
			Engine string `json:"engine"`
		} `json:"results"`
		Status       string            `json:"search_status"`
		Unresponsive []json.RawMessage `json:"unresponsive_engines"`
		Markdown     *string           `json:"markdown"`
	}
	if json.Unmarshal([]byte(body), &data) != nil {
		return
	}
	if key == readerCapability {
		if data.Markdown != nil {
			fields["bytes"] = len(*data.Markdown)
		}
		return
	}
	if data.Results == nil {
		return
	}
	fields["resultCount"] = len(data.Results)
	if data.Unresponsive != nil {
		fields["unresponsiveCount"] = len(data.Unresponsive)
		if validSearchStatus(fields, data.Status) {
			fields["searchStatus"] = data.Status
		}
		if codes := searchFailureCodes(data.Unresponsive); len(codes) != 0 {
			fields["engineFailures"] = codes
		}
	}
	sources := make([]any, 0, min(len(data.Results), searchSourceLimit))
	for _, result := range data.Results {
		if text := activityURL(result.URL); text != "" {
			source := map[string]any{"url": text}
			if searchEngine(result.Engine) {
				source["engine"] = result.Engine
			}
			sources = append(sources, source)
			if len(sources) == searchSourceLimit {
				break
			}
		}
	}
	// Сохраняем исходный порядок и параметры запроса, даже если весь список не помещается.
	for len(sources) > 0 {
		fields["sources"] = sources
		if raw, err := json.Marshal(fields); err == nil && len(raw) <= searchDetailBudget {
			return
		}
		sources = sources[:len(sources)-1]
	}
	delete(fields, "sources")
}

// ValidSearchActivity revalidates exact parameter names, operation, budgets and safe URL forms.
// ValidSearchActivity повторно проверяет точные имена параметров, операцию, объём и форму адресов.
func ValidSearchActivity(key string, value any) bool {
	fields, ok := value.(map[string]any)
	if !ok || !closedString(key, searchCapability, readerCapability) || fields["grantVersion"] == nil || fields["connectionVersion"] == nil {
		return false
	}
	raw, err := json.Marshal(fields)
	if err != nil || len(raw) > searchDetailBudget {
		return false
	}
	for name, v := range fields {
		text, _ := v.(string)
		valid := false
		switch name {
		case "grantVersion", "connectionVersion":
			n, err := strconv.ParseInt(text, 10, 64)
			valid = err == nil && n > 0 && strconv.FormatInt(n, 10) == text
		case "error":
			valid = searchError(v)
		case "search":
			valid = key == searchCapability && validPublicSearch(text) && readableActivityText(text)
		case "format":
			valid = key == searchCapability && text == "json" || key == readerCapability && text == "raw"
		case "engines":
			valid = key == searchCapability && searchEngines(text)
		case "language":
			valid = key == searchCapability && closedString(v, "ru-RU", "ru", "en", "all")
		case "page":
			valid = key == searchCapability && boundedInteger(v, 1, 10)
		case "resultCount", "unresponsiveCount":
			valid = key == searchCapability && boundedInteger(v, 0, 32768)
		case "searchStatus":
			valid = key == searchCapability && validSearchStatus(fields, v)
		case "engineFailures":
			valid = key == searchCapability && validSearchFailures(fields)
		case "url":
			valid = key == readerCapability && text != "" && activityURL(text) == text
		case "bytes":
			valid = key == readerCapability && boundedInteger(v, 0, 32768)
		case "sources":
			list, ok := v.([]any)
			if !ok || len(list) > searchSourceLimit || len(list) == 0 {
				return false
			}
			for _, item := range list {
				row, ok := item.(map[string]any)
				url, _ := row["url"].(string)
				engine, _ := row["engine"].(string)
				if !ok || url == "" || url != activityURL(url) || !(exactParameterKeys(row, "url") || exactParameterKeys(row, "url", "engine") && searchEngine(engine)) {
					return false
				}
			}
			valid = key == searchCapability
		}
		if !valid {
			return false
		}
	}
	return true
}
