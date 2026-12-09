package platform

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// workflowConfluenceSlot привязывает явно разрешённую на шаге запись к цели штатного
// Confluence Server/DC пакета. Слот закрепляет одну операцию над целью на шаг;
// полный ввод, включая текст, независимо сверяет общий журнал эффектов.
func workflowConfluenceSlot(step entity.WorkflowStep, definitionKey, operation, approvalPolicy string, resourceScope, canonicalInput []byte) (string, error) {
	if definitionKey != "confluence-server-dc" {
		return "", nil
	}
	switch operation {
	case "confluence.page.create", "confluence.page.update", "confluence.page.comment.create",
		"confluence.page.comment.inline.create", "confluence.page.comment.reply":
	default:
		return "", errs.ErrForbidden
	}
	if approvalPolicy != string(integrationpackage.ApprovalHumanEachEffect) || !slices.Contains(step.RequiredCapabilityKeys, operation) {
		return "", errs.ErrForbidden
	}

	var target struct {
		Space         string `json:"space_key"`
		Parent        string `json:"parent_id"`
		Title         string `json:"title"`
		Page          string `json:"page_id"`
		Version       int64  `json:"expected_version"`
		Selection     string `json:"original_selection"`
		ParentComment string `json:"parent_comment_id"`
		Location      string `json:"location"`
	}
	if json.Unmarshal(canonicalInput, &target) != nil {
		return "", errs.ErrInvalid
	}
	slot := []string{operation}
	switch operation {
	case "confluence.page.create":
		if target.Space == "" {
			var scope map[string]string
			if json.Unmarshal(resourceScope, &scope) != nil {
				return "", errs.ErrInvalid
			}
			target.Space = scope["space_key"]
		}
		if target.Space == "" || strings.TrimSpace(target.Title) == "" {
			return "", errs.ErrInvalid
		}
		slot = append(slot, target.Space, target.Parent, target.Title)
	case "confluence.page.update":
		if target.Page == "" || target.Version < 1 {
			return "", errs.ErrInvalid
		}
		slot = append(slot, target.Page, strconv.FormatInt(target.Version, 10))
	case "confluence.page.comment.inline.create":
		if target.Page == "" || target.Version < 1 || strings.TrimSpace(target.Selection) == "" {
			return "", errs.ErrInvalid
		}
		slot = append(slot, target.Page, strconv.FormatInt(target.Version, 10), target.Selection)
	case "confluence.page.comment.create":
		if target.Page == "" {
			return "", errs.ErrInvalid
		}
		slot = append(slot, target.Page)
	case "confluence.page.comment.reply":
		if target.Page == "" || target.ParentComment == "" || (target.Location != "inline" && target.Location != "footer") {
			return "", errs.ErrInvalid
		}
		slot = append(slot, target.Page, target.ParentComment, target.Location)
	}
	return "cf-" + workflowResultSHA([]byte(strings.Join(slot, "\x00")))[:40], nil
}
