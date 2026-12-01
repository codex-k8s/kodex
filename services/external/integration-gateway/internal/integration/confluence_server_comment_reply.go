package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
)

const confluenceCommentReply = "confluence.page.comment.reply"

// confluenceFooterReplyForm is the closed form sent to the native Server/DC footer reply resource.
// confluenceFooterReplyForm — закрытая форма запроса для нативного ответа под страницей Server/DC.
type confluenceFooterReplyForm struct{ HTML, UUID string }

// replyConfluenceServerComment checks the current page and exact parent before one native write.
// replyConfluenceServerComment проверяет текущую страницу и точный родительский комментарий перед одной записью.
func (adapter *Adapter) replyConfluenceServerComment(ctx context.Context, request Request, capability integrationpackage.Capability,
	configuration map[string]string, input []byte) (Result, error) {
	var value struct {
		PageID          string `json:"page_id"`
		ParentCommentID string `json:"parent_comment_id"`
		Location, Body  string
	}
	prefix, err := atlassianServerContext(configuration)
	if err != nil || !confluenceServerSpaceKey(configuration["space_key"]) {
		return Result{}, &SafeError{Code: providerConfigurationInvalidCode}
	}
	if decodeProviderJSON(input, &value) != nil || !decimalID(value.PageID) || !decimalID(value.ParentCommentID) ||
		value.PageID == value.ParentCommentID || value.Location != "footer" && value.Location != "inline" ||
		strings.TrimSpace(value.Body) == "" || len(value.Body) > 8192 {
		return Result{}, &SafeError{Code: providerRequestRejectedCode}
	}
	if _, err = adapter.readConfluenceServerPage(ctx, request, capability, configuration, value.PageID, false); err != nil {
		return Result{}, err
	}
	expand := url.Values{"expand": {"container,version,body.storage,extensions.inlineProperties"}}
	data, err := adapter.confluenceServerJSON(ctx, request, capability, configuration, http.MethodGet,
		"/content/"+value.ParentCommentID, expand, nil, "")
	if err != nil {
		return Result{}, err
	}
	var parent confluenceServerComment
	if decodeProviderJSON(data, &parent) != nil || parent.ID != value.ParentCommentID || !parent.validForPage(value.PageID, value.Location) {
		return Result{}, &SafeError{Code: providerRequestRejectedCode}
	}
	plain := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(value.Body)
	storage := "<p>" + strings.ReplaceAll(html.EscapeString(plain), "\n", "<br />") + "</p>"
	comment, err := adapter.postConfluenceServerReply(ctx, request, capability, configuration, prefix, value.PageID, parent.ID, value.Location, storage)
	if err != nil {
		return Result{}, err
	}
	data, err = adapter.confluenceServerJSON(ctx, request, capability, configuration, http.MethodGet, "/content/"+comment, expand, nil, "")
	var observed confluenceServerComment
	if err != nil || decodeProviderJSON(data, &observed) != nil || observed.ID != comment || !observed.belongsToPage(value.PageID) ||
		observed.Version.Number != 1 || !confluenceInlineCommentTextMatches(observed.Body.Storage.Value, plain) {
		return Result{}, &UnknownOutcomeError{}
	}
	return providerResult(request, "confluence-comment-reply:"+comment, map[string]any{
		"id": comment, "page_id": value.PageID, "parent_comment_id": parent.ID, "location": value.Location, "version": observed.Version.Number,
	})
}

// postConfluenceServerReply uses the native reply endpoint for the requested thread type and verifies its parent acknowledgment.
// postConfluenceServerReply использует нативный маршрут нужного вида обсуждения и сверяет подтверждённого родителя.
func (adapter *Adapter) postConfluenceServerReply(ctx context.Context, request Request, capability integrationpackage.Capability,
	configuration map[string]string, prefix, pageID, parentID, location, storage string) (string, error) {
	const inline = "/rest/inlinecomments/1.0/comments/"
	var path string
	var query url.Values
	var body any
	if location == "inline" {
		path, query = inline+parentID+"/replies", url.Values{"containerId": {pageID}}
		body = map[string]string{"body": storage, "commentId": parentID}
	} else {
		path, query = "/rest/tinymce/1/content/"+pageID+"/comments/"+parentID+"/comment", url.Values{"actions": {"true"}}
		digest := sha256.Sum256([]byte(request.EffectKey))
		digest[6] = digest[6]&0x0f | 0x40
		digest[8] = digest[8]&0x3f | 0x80
		hexID := hex.EncodeToString(digest[:16])
		body = confluenceFooterReplyForm{HTML: storage, UUID: hexID[:8] + "-" + hexID[8:12] + "-" + hexID[12:16] + "-" + hexID[16:20] + "-" + hexID[20:]}
	}
	data, err := adapter.configuredProviderJSON(ctx, request, capability, configuration, http.MethodPost, prefix+path, query, body, request.EffectKey)
	if err != nil {
		return "", err
	}
	var ack struct{ ID, ParentID json.Number }
	if decodeProviderJSON(data, &ack) != nil || !decimalID(ack.ID.String()) || ack.ID.String() == parentID || ack.ID.String() == pageID {
		return "", &UnknownOutcomeError{}
	}
	if location == "inline" {
		data, err = adapter.configuredProviderJSON(ctx, request, capability, configuration, http.MethodGet,
			prefix+inline+"replies/"+ack.ID.String()+"/commentId", nil, nil, "")
		if err != nil || decodeProviderJSON(data, &ack.ParentID) != nil {
			return "", &UnknownOutcomeError{}
		}
	}
	if ack.ParentID.String() != parentID {
		return "", &UnknownOutcomeError{}
	}
	return ack.ID.String(), nil
}
