package platform

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/jackc/pgx/v5"
)

// queryJiraDescriptionSource resolves an immutable successful read under the exact execution authority.
// queryJiraDescriptionSource разрешает неизменную квитанцию чтения с точными полномочиями текущего запуска.
//
//go:embed sql/jira_description__source.sql
var queryJiraDescriptionSource string

// jiraDescriptionSourceLimit accepts only the gateway's issue-specific source reference and canonical UTF-16 limit.
// A previous read without an edit limit must be repeated before a new decision.
// jiraDescriptionSourceLimit принимает ссылку шлюза на конкретную задачу и канонический предел в единицах UTF-16.
// Чтение без предела редактора нужно повторить до запроса нового решения.
func jiraDescriptionSourceLimit(ref, key string) int {
	value, ok := strings.CutPrefix(ref, "jira-description-source:"+key+":")
	limit, err := strconv.Atoi(value)
	if !ok || err != nil || limit < 1 || limit > 999999 || strconv.Itoa(limit) != value {
		return 0
	}
	return limit
}

// bindJiraDescription replaces no caller content. It supplies the current issue identity, version and text solely from an owner receipt.
// bindJiraDescription не меняет предложение сотрудника. Идентификатор, версию и текущий текст берёт только из квитанции владельца данных.
func bindJiraDescription(ctx context.Context, tx pgx.Tx, current scope, runID, agentID, connectionID, definitionDigest, resourceScopeDigest string, snapshot, encoded []byte) ([]byte, error) {
	var request map[string]string
	var connection struct{ Configuration map[string]string }
	if json.Unmarshal(snapshot, &connection) != nil || json.Unmarshal(encoded, &request) != nil || len(request) != 3 || request["source_receipt_ref"] == "" || !strings.HasPrefix(request["issue_key"], connection.Configuration["project_key"]+"-") || !integrationpackage.ValidJiraWikiDescription(request["description_wiki"], integrationpackage.JiraDescriptionLimit(connection.Configuration)) {
		return nil, errs.ErrInvalid
	}
	var summary, digest, providerRef string
	err := tx.QueryRow(ctx, queryJiraDescriptionSource, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "receipt_ref": request["source_receipt_ref"], "connection_id": connectionID,
		"run_id": runID, "agent_id": agentID, "definition_digest": definitionDigest, "resource_scope_digest": resourceScopeDigest, "issue_key": request["issue_key"],
	}).Scan(&summary, &digest, &providerRef)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errs.ErrForbidden
	}
	if err != nil {
		return nil, serializableTransactionError(err, errs.ErrUnavailable)
	}
	if !integrationpackage.ValidJiraWikiDescription(request["description_wiki"], jiraDescriptionSourceLimit(providerRef, request["issue_key"])) {
		return nil, errs.ErrInvalid
	}
	hash := sha256.Sum256([]byte(summary))
	var read map[string]string
	if hex.EncodeToString(hash[:]) != digest || json.Unmarshal([]byte(summary), &read) != nil || read["key"] != request["issue_key"] ||
		len(read["description"]) > 32768 || read["issue_id"] == "" || read["updated"] == "" || len(read["description_sha256"]) != 64 || read["description"] == request["description_wiki"] {
		return nil, errs.ErrInvalid
	}
	for _, key := range []string{"issue_id", "updated", "description_sha256"} {
		request[key] = read[key]
	}
	request["current_description"] = read["description"]
	return asJSON(request), nil
}
