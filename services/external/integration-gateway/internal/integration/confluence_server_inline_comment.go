package integration

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"html"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
)

const confluenceInlineCreate = "confluence.page.comment.inline.create"

// createConfluenceServerInlineComment adds one native comment to an exact selection on the reviewed page revision.
// createConfluenceServerInlineComment добавляет один нативный комментарий к точному фрагменту проверенной версии страницы.
func (adapter *Adapter) createConfluenceServerInlineComment(ctx context.Context, request Request, capability integrationpackage.Capability,
	configuration map[string]string, input []byte) (Result, error) {
	var value struct {
		PageID            string `json:"page_id"`
		ExpectedVersion   int64  `json:"expected_version"`
		OriginalSelection string `json:"original_selection"`
		Body              string
	}
	prefix, err := atlassianServerContext(configuration)
	if err != nil || !confluenceServerSpaceKey(configuration["space_key"]) {
		return Result{}, &SafeError{Code: "INTEGRATION_CONFIGURATION_INVALID"}
	}
	if decodeProviderJSON(input, &value) != nil || !decimalID(value.PageID) || value.ExpectedVersion < 1 ||
		value.OriginalSelection == "" || strings.TrimSpace(value.OriginalSelection) != value.OriginalSelection ||
		strings.ContainsFunc(value.OriginalSelection, unicode.IsControl) || strings.TrimSpace(value.Body) == "" {
		return Result{}, &SafeError{Code: "INTEGRATION_REQUEST_REJECTED"}
	}
	readStarted := strconv.FormatInt(time.Now().UnixMilli(), 10)
	parent, err := adapter.readConfluenceServerPage(ctx, request, capability, configuration, value.PageID, true)
	if err != nil {
		return Result{}, err
	}
	if parent.Version.Number != value.ExpectedVersion || !confluenceInlineSelection(parent.Body.Storage.Value, value.OriginalSelection, "") {
		return Result{}, &SafeError{Code: "INTEGRATION_REQUEST_REJECTED"}
	}
	plain := strings.ReplaceAll(strings.ReplaceAll(value.Body, "\r\n", "\n"), "\r", "\n")
	expected := "<p>" + strings.ReplaceAll(html.EscapeString(plain), "\n", "<br />") + "</p>"
	payload := map[string]any{
		"containerId": value.PageID, "containerVersion": strconv.FormatInt(value.ExpectedVersion, 10),
		"originalSelection": value.OriginalSelection, "body": expected,
		"matchIndex": 0, "numMatches": 1, "parentCommentId": "0", "lastFetchTime": readStarted,
		"serializedHighlights": "[]",
	}
	// The provider derives and stores the marker. Serialized DOM paths are only for its browser-side refresh.
	// Маркер создаёт и сохраняет провайдер. Пути DOM используются его браузером для обновления представления.
	response, err := adapter.configuredProviderJSON(ctx, request, capability, configuration,
		http.MethodPost, prefix+"/rest/inlinecomments/1.0/comments", nil, payload, request.EffectKey)
	if err != nil {
		return Result{}, err
	}
	var acknowledged struct {
		ID        json.Number
		MarkerRef string
	}
	if decodeProviderJSON(response, &acknowledged) != nil || !decimalID(acknowledged.ID.String()) ||
		acknowledged.ID.String() == value.PageID || acknowledged.MarkerRef == "" || len(acknowledged.MarkerRef) > 256 {
		return Result{}, &UnknownOutcomeError{}
	}
	id := acknowledged.ID.String()
	observed, err := adapter.confluenceServerJSON(ctx, request, capability, configuration, http.MethodGet, "/content/"+id,
		url.Values{"expand": {"container,version,body.storage,extensions.inlineProperties"}}, nil, "")
	var comment confluenceServerComment
	if err != nil || decodeProviderJSON(observed, &comment) != nil || comment.ID != id ||
		!comment.validForPage(value.PageID, "inline") || comment.Version.Number != 1 ||
		!confluenceInlineCommentTextMatches(comment.Body.Storage.Value, plain) ||
		comment.Extensions.InlineProperties.OriginalSelection != value.OriginalSelection ||
		comment.Extensions.InlineProperties.MarkerRef != acknowledged.MarkerRef {
		return Result{}, &UnknownOutcomeError{}
	}
	page, err := adapter.readConfluenceServerPage(ctx, request, capability, configuration, value.PageID, true)
	if err != nil || !confluenceInlineSelection(page.Body.Storage.Value, value.OriginalSelection, acknowledged.MarkerRef) {
		return Result{}, &UnknownOutcomeError{}
	}
	return providerResult(request, "confluence-inline-comment:"+id, map[string]any{
		"id": id, "page_id": value.PageID, "version": comment.Version.Number, "marker_ref": acknowledged.MarkerRef,
	})
}

// confluenceInlineCommentTextMatches accepts provider-normalized escapes and line breaks in one plain paragraph.
// confluenceInlineCommentTextMatches принимает нормализованные сущности и переносы одного текстового абзаца.
func confluenceInlineCommentTextMatches(storage, plain string) bool {
	paragraph, ok := strings.CutPrefix(strings.TrimSpace(storage), "<p>")
	if !ok {
		return false
	}
	inner, ok := strings.CutSuffix(paragraph, "</p>")
	if !ok {
		return false
	}
	inner = strings.NewReplacer("<br />", "\n", "<br/>", "\n", "<br>", "\n").Replace(inner)
	return !strings.Contains(inner, "<") && html.UnescapeString(inner) == plain
}

// confluenceInlineSelection verifies one plain-text fragment, or confirms the native storage marker after a write.
// confluenceInlineSelection проверяет один текстовый фрагмент либо нативный маркер в storage после записи.
func confluenceInlineSelection(storage, quote, marker string) bool {
	decoder := xml.NewDecoder(strings.NewReader(`<root xmlns:ac="ac" xmlns:ri="ri">` + storage + `</root>`))
	decoder.Entity = xml.HTMLEntity
	type scope struct {
		name   xml.Name
		marker string
	}
	var path []scope
	var all strings.Builder
	matches, markers := 0, 0
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return len(path) == 0 && matches == 1 && (marker != "" && markers == 1 ||
				marker == "" && strings.Index(all.String(), quote) == strings.LastIndex(all.String(), quote))
		}
		if err != nil || len(path) > 128 {
			return false
		}
		switch token := token.(type) {
		case xml.StartElement:
			entry := scope{name: token.Name}
			if token.Name == (xml.Name{Space: "ac", Local: "inline-comment-marker"}) {
				for _, attr := range token.Attr {
					if attr.Name == (xml.Name{Space: "ac", Local: "ref"}) {
						entry.marker = attr.Value
					}
				}
			}
			if marker != "" && entry.marker == marker {
				markers++
			}
			path = append(path, entry)
		case xml.EndElement:
			path = path[:len(path)-1]
		case xml.CharData:
			if len(path) < 2 {
				continue
			}
			text := string(token)
			all.WriteString(text)
			parent := path[len(path)-1]
			if marker != "" {
				if parent.marker == marker && text == quote {
					matches++
				}
				continue
			}
			switch parent.name.Local {
			case "p", "li", "td", "th", "h1", "h2", "h3", "h4", "h5", "h6":
			default:
				continue
			}
			if !strings.Contains(text, quote) {
				continue
			}
			for _, ancestor := range path {
				if ancestor.name.Space != "" {
					return false
				}
			}
			matches += strings.Count(text, quote)
		case xml.Directive, xml.ProcInst:
			return false
		}
	}
}
