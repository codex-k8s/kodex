package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
)

// jiraDescriptionHistoryType marks the single approved field update in the server changelog without altering the visible text.
// jiraDescriptionHistoryType отмечает согласованное изменение поля в журнале Jira без вставки меток в текст.
const jiraDescriptionHistoryType = "kodex.jira.description.v1"

// jiraDescriptionFields selects the exact projection used by the source, preflight and confirmation reads.
// jiraDescriptionFields задаёт точный набор полей для чтения исходника, сверки перед записью и подтверждения.
const jiraDescriptionFields = "project,summary,status,description,updated"

// jiraDescriptionJSON retains JSON escaping for controls and quotes but does not expand Wiki markup for HTML.
// jiraDescriptionJSON экранирует управляющие знаки и кавычки JSON, сохраняя исходные символы разметки Wiki.
func jiraDescriptionJSON(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buffer.Bytes(), []byte("\n")), nil
}

// jiraDescriptionIntent contains the authorized proposal and the previous revision supplied by the control plane.
// jiraDescriptionIntent содержит согласованное предложение и предыдущую редакцию от сервиса управления.
type jiraDescriptionIntent struct {
	Key      string  `json:"issue_key"`
	ID       string  `json:"issue_id"`
	Updated  string  `json:"updated"`
	Receipt  string  `json:"source_receipt_ref"`
	Before   *string `json:"current_description"`
	Digest   string  `json:"description_sha256"`
	Proposed string  `json:"description_wiki"`
}

// jiraDescriptionIssue retains the source text and revision. Missing and explicitly null descriptions are distinguished.
// jiraDescriptionIssue хранит текст и редакцию источника. Пропущенное поле отличается от явного null.
type jiraDescriptionIssue struct {
	ID, Key string
	Fields  struct {
		Project          struct{ Key string }
		Status           struct{ Name string }
		Summary, Updated string
		Description      json.RawMessage
	}
	Changelog struct {
		StartAt, MaxResults, Total *int
		Histories                  []struct {
			Author          struct{ Key string }
			Created         string
			HistoryMetadata struct {
				Type      string
				ExtraData map[string]string
			}
			Items []struct {
				Field, FieldType     string
				FromString, ToString json.RawMessage
			}
		}
	}
	text, digest string
}

// jiraDescriptionTime accepts only a timestamp with an explicit timezone from the approved Jira profile.
// jiraDescriptionTime принимает только отметку времени с часовым поясом из поддерживаемого профиля Jira.
func jiraDescriptionTime(value string) time.Time {
	parsed, err := time.Parse("2006-01-02T15:04:05.000-0700", value)
	if err != nil {
		parsed, _ = time.Parse(time.RFC3339Nano, value)
	}
	return parsed
}

// readJiraDescription reads the exact issue at the configured project boundary, with optional history for recovery only.
// readJiraDescription читает конкретную задачу в настроенном проекте. Журнал нужен только для сверки.
func (adapter *Adapter) readJiraDescription(ctx context.Context, request Request, capability integrationpackage.Capability, configuration map[string]string, key string, history bool) (jiraDescriptionIssue, error) {
	var issue jiraDescriptionIssue
	if integrationpackage.JiraDescriptionLimit(configuration) == 0 || !jiraIssueInProject(key, configuration["project_key"]) {
		return issue, &SafeError{Code: "INTEGRATION_REQUEST_REJECTED"}
	}
	query := url.Values{"fields": {jiraDescriptionFields}}
	if history {
		query.Set("expand", "changelog")
	}
	body, err := adapter.jiraServerJSON(ctx, request, capability, configuration, http.MethodGet, "/issue/"+url.PathEscape(key), query, nil, "")
	if err != nil {
		return issue, err
	}
	if integrationpackage.ValidateCredentialPermissionJSON(body) != nil || decodeProviderJSON(body, &issue) != nil ||
		!decimalID(issue.ID) || len(issue.ID) > 64 || issue.Key != key || issue.Fields.Project.Key != configuration["project_key"] ||
		jiraDescriptionTime(issue.Fields.Updated).IsZero() || len(issue.Fields.Description) == 0 || json.Unmarshal(issue.Fields.Description, &issue.text) != nil || len(issue.text) > 32768 {
		return issue, &SafeError{Code: providerResponseInvalidCode}
	}
	digest := sha256.Sum256([]byte(issue.text))
	issue.digest = hex.EncodeToString(digest[:])
	return issue, nil
}

// jiraDescriptionAccess checks EDIT_ISSUES, the system field and the currently editable screen before accepting text.
// jiraDescriptionAccess сверяет EDIT_ISSUES, системное поле и текущий экран редактирования до приёма текста.
func (adapter *Adapter) jiraDescriptionAccess(ctx context.Context, request Request, capability integrationpackage.Capability, configuration map[string]string, key string) (int, error) {
	limit := integrationpackage.JiraDescriptionLimit(configuration)
	if limit == 0 || !jiraIssueInProject(key, configuration["project_key"]) {
		return 0, &SafeError{Code: "INTEGRATION_REQUEST_REJECTED"}
	}
	if err := adapter.requireJiraServerWritePermission(ctx, request, capability, configuration, key); err != nil {
		return 0, err
	}
	body, err := adapter.jiraServerJSON(ctx, request, capability, configuration, http.MethodGet, "/issue/"+url.PathEscape(key)+"/editmeta", nil, nil, "")
	if err != nil {
		return 0, err
	}
	var meta struct {
		Fields struct {
			Description struct {
				Schema     struct{ Type, System string }
				Operations []string
				Renderer   string
				MaxLength  *int
			}
		}
	}
	if integrationpackage.ValidateCredentialPermissionJSON(body) != nil || decodeProviderJSON(body, &meta) != nil {
		return 0, &SafeError{Code: providerResponseInvalidCode}
	}
	field := meta.Fields.Description
	if field.Schema.Type != "string" || field.Schema.System != "description" || !slices.Contains(field.Operations, "set") ||
		(field.Renderer != "" && field.Renderer != "wiki-renderer") || (field.MaxLength != nil && *field.MaxLength < 1) {
		return 0, &SafeError{Code: "INTEGRATION_REQUEST_REJECTED"}
	}
	if field.MaxLength != nil {
		limit = min(limit, *field.MaxLength)
	}
	return limit, nil
}

// prepareJiraDescription extends explicit issue reads with a version and digest for a later independent approval.
// prepareJiraDescription дополняет явно запрошенное чтение версией и дайджестом для последующего отдельного согласования.
func (adapter *Adapter) prepareJiraDescription(ctx context.Context, request Request, capability integrationpackage.Capability, configuration map[string]string, key string) (Result, error) {
	limit, err := adapter.jiraDescriptionAccess(ctx, request, capability, configuration, key)
	if err != nil {
		return Result{}, err
	}
	issue, err := adapter.readJiraDescription(ctx, request, capability, configuration, key, false)
	if err != nil {
		return Result{}, err
	}
	output := map[string]any{"key": issue.Key, "issue_id": issue.ID, "status": issue.Fields.Status.Name, "summary": issue.Fields.Summary, "updated": issue.Fields.Updated, "description_sha256": issue.digest}
	if issue.text != "" {
		output["description"] = strings.ReplaceAll(issue.text, "\r\n", "\n")
	}
	return providerResult(request, "jira-description-source:"+issue.Key+":"+strconv.Itoa(limit), output)
}

// updateJiraDescription sends exactly one PUT by immutable issue ID after a fresh source and permission check.
// updateJiraDescription отправляет один PUT по неизменному ID задачи после свежей сверки исходной редакции и прав.
func (adapter *Adapter) updateJiraDescription(ctx context.Context, request Request, capability integrationpackage.Capability, configuration map[string]string, input []byte) (Result, error) {
	var intent jiraDescriptionIntent
	if request.ApprovalPolicy != "HUMAN_EACH_EFFECT" || decodeProviderJSON(input, &intent) != nil || intent.Before == nil || intent.Receipt == "" || *intent.Before == intent.Proposed ||
		!integrationpackage.ValidJiraWikiDescription(intent.Proposed, integrationpackage.JiraDescriptionLimit(configuration)) {
		return Result{}, &SafeError{Code: "INTEGRATION_REQUEST_REJECTED"}
	}
	limit, err := adapter.jiraDescriptionAccess(ctx, request, capability, configuration, intent.Key)
	if err != nil {
		return Result{}, err
	}
	if !integrationpackage.ValidJiraWikiDescription(intent.Proposed, limit) {
		return Result{}, &SafeError{Code: "INTEGRATION_REQUEST_REJECTED"}
	}
	issue, err := adapter.readJiraDescription(ctx, request, capability, configuration, intent.Key, false)
	if err != nil {
		return Result{}, err
	}
	if issue.ID != intent.ID || issue.Fields.Updated != intent.Updated || issue.digest != intent.Digest || strings.ReplaceAll(issue.text, "\r\n", "\n") != *intent.Before {
		return Result{}, &SafeError{Code: "INTEGRATION_REQUEST_REJECTED"}
	}
	body := map[string]any{"fields": map[string]string{"description": intent.Proposed}, "historyMetadata": map[string]any{"type": jiraDescriptionHistoryType, "extraData": map[string]string{"effectKey": request.EffectKey}}}
	response, err := adapter.jiraServerJSON(ctx, request, capability, configuration, http.MethodPut, "/issue/"+issue.ID, nil, body, request.EffectKey)
	if err != nil {
		return Result{}, err
	}
	if len(response) != 0 {
		return Result{}, &UnknownOutcomeError{}
	}
	return adapter.confirmJiraDescription(ctx, request, capability, configuration, intent, "")
}

// recoverJiraDescription never retries a write. Recovery requires the exact effect marker and authenticated author.
// recoverJiraDescription не повторяет запись. Сверка требует точную метку операции и проверенного автора.
func (adapter *Adapter) recoverJiraDescription(ctx context.Context, request Request, capability integrationpackage.Capability, configuration map[string]string, input []byte, userKey string) (Result, error) {
	var intent jiraDescriptionIntent
	if userKey == "" || decodeProviderJSON(input, &intent) != nil || intent.Before == nil || intent.Receipt == "" || request.ApprovalPolicy != "HUMAN_EACH_EFFECT" {
		return Result{}, &UnknownOutcomeError{}
	}
	return adapter.confirmJiraDescription(ctx, request, capability, configuration, intent, userKey)
}

// confirmJiraDescription reads the saved value after a provider acknowledgement or a lost response and emits a bounded receipt.
// confirmJiraDescription читает сохранённое значение после подтверждения или потери ответа и выдаёт ограниченную квитанцию.
func (adapter *Adapter) confirmJiraDescription(ctx context.Context, request Request, capability integrationpackage.Capability, configuration map[string]string, intent jiraDescriptionIntent, userKey string) (Result, error) {
	issue, err := adapter.readJiraDescription(ctx, request, capability, configuration, intent.Key, userKey != "")
	source := jiraDescriptionTime(intent.Updated)
	if err != nil || source.IsZero() || issue.ID != intent.ID || !jiraDescriptionTime(issue.Fields.Updated).After(source) || strings.ReplaceAll(issue.text, "\r\n", "\n") != intent.Proposed {
		return Result{}, &UnknownOutcomeError{}
	}
	if userKey != "" && !issue.confirmsDescriptionChange(intent, request.EffectKey, userKey, source) {
		return Result{}, &UnknownOutcomeError{}
	}
	return providerResult(request, "jira-description:"+issue.ID, map[string]any{"issue_key": issue.Key, "issue_id": issue.ID, "updated": issue.Fields.Updated, "description_sha256": issue.digest})
}

// confirmsDescriptionChange requires a complete history and a single exact transition.
// Partial pages may hide another use of the same marker. Jira reports null for an unset source.
// confirmsDescriptionChange требует полный журнал и единственное точное изменение.
// На другой странице может оказаться та же метка. Для пустого исходного поля Jira возвращает null.
func (issue *jiraDescriptionIssue) confirmsDescriptionChange(intent jiraDescriptionIntent, effectKey, userKey string, source time.Time) bool {
	log := &issue.Changelog
	if log.StartAt == nil || *log.StartAt != 0 || log.Total == nil || *log.Total != len(log.Histories) ||
		log.MaxResults != nil && *log.MaxResults < len(log.Histories) {
		return false
	}
	found := false
	for _, change := range log.Histories {
		if change.HistoryMetadata.Type != jiraDescriptionHistoryType || change.HistoryMetadata.ExtraData["effectKey"] != effectKey {
			continue
		}
		created := jiraDescriptionTime(change.Created)
		if found || change.Author.Key != userKey || !created.After(source) || created.After(jiraDescriptionTime(issue.Fields.Updated)) || len(change.Items) != 1 {
			return false
		}
		item := change.Items[0]
		var before, after string
		if item.Field != "description" || item.FieldType != "jira" ||
			json.Unmarshal(item.FromString, &before) != nil || json.Unmarshal(item.ToString, &after) != nil ||
			strings.ReplaceAll(before, "\r\n", "\n") != *intent.Before || strings.ReplaceAll(after, "\r\n", "\n") != intent.Proposed {
			return false
		}
		found = true
	}
	return found
}
