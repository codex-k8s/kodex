package platform

import (
	"context"
	"encoding/json"
	"maps"
	"strconv"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// commonToolParameters keeps exact legacy shape checks independent of the restricted extension.
// commonToolParameters сохраняет строгую проверку общей квитанции отдельно от закрытого расширения.
func commonToolParameters(params map[string]any) map[string]any {
	if _, exists := params[runtimecontract.UserActivityKey]; !exists {
		return params
	}
	result := maps.Clone(params)
	delete(result, runtimecontract.UserActivityKey)
	return result
}

// validUserToolActivity checks typed provenance before storage and before readback.
// validUserToolActivity проверяет происхождение типизированных полей перед записью и чтением.
func validUserToolActivity(input command.RunToolCallInput) bool {
	params := input.SafeParameters
	detail, exists := params[runtimecontract.UserActivityKey]
	if !exists {
		return true
	}
	integration := input.GrantRef != "" && !runtimecontract.IsRuntimeFileTool(input.Tool)
	streams := input.Tool == runtimecontract.NativeToolKindShell || input.Tool == runtimecontract.NativeToolKindDynamicTool && params["namespace"] == "workspace" && params["tool"] == runtimecontract.WorkspaceToolExecute
	if !runtimecontract.ValidUserActivity(detail, input.State == "RUNNING", streams, integration) {
		return false
	}
	if integration {
		connection, _ := params["connection_ref"].(string)
		if connection == "" || params["capability_key"] != input.CapabilityRef {
			return false
		}
		if search, ok := params["searchActivity"].(map[string]any); ok {
			data := detail.(map[string]any)
			if search["grantVersion"] != data["grantVersion"] || search["connectionVersion"] != data["connectionVersion"] {
				return false
			}
		}
	}
	if strings.HasPrefix(input.Tool, "CODEX_") {
		values := maps.Clone(params)
		id, _ := values["codex_item_id"].(string)
		delete(values, "codex_item_id")
		call := runtimecontract.NativeToolCall{CallID: id, Revision: input.Revision, Kind: input.Tool, State: input.State, DurationMS: input.DurationMS, SafeParameters: values, SafeResult: input.SafeResult}
		if values["namespace"] == "workspace" && !strings.HasPrefix(id, "workspace-") {
			return false
		}
		return call.Validate() == nil
	}
	return toolCapabilityMatches(input.Tool, input.CapabilityRef, input.GrantRef != "", true)
}

// validActivityDetails verifies the typed extension before any durable effect. Old receipts
// retain their previous contract without synthesized details.
// validActivityDetails проверяет расширение до записи. Старые квитанции сохраняют прежний
// контракт без восстановления отсутствующих данных.
func validActivityDetails(input command.RunToolCallInput) bool {
	if _, exists := input.SafeParameters["activityRestricted"]; exists || !validUserToolActivity(input) {
		return false
	}
	params := commonToolParameters(input.SafeParameters)
	if fields, present := params["searchActivity"]; present {
		connection, _ := params["connection_ref"].(string)
		return input.Tool == "invoke_integration" && input.GrantRef != "" && len(params) == 3 && params["capability_key"] == input.CapabilityRef &&
			connection != "" && runtimecontract.ValidSearchActivity(input.CapabilityRef, fields)
	}
	if _, present := params["workspaceActivity"]; present {
		id, _ := params["codex_item_id"].(string)
		if !strings.HasPrefix(id, "workspace-") || input.Tool != runtimecontract.NativeToolKindDynamicTool || input.GrantRef != "" || input.CapabilityRef != "" {
			return false
		}
		values := maps.Clone(params)
		delete(values, "codex_item_id")
		call := runtimecontract.NativeToolCall{CallID: id, Revision: input.Revision, Kind: input.Tool, State: input.State, DurationMS: input.DurationMS, SafeParameters: values, SafeResult: input.SafeResult}
		return call.Validate() == nil
	}
	return true
}

// toolNotification excludes permission-dependent fields from durable broadcasts. WebSocket
// consumers rejoin through ListRunEvents under the current viewer's permissions.
// toolNotification исключает поля с изменяемыми правами из рассылки. WebSocket перечитывает
// ListRunEvents с действующими полномочиями текущего пользователя.
func toolNotification(call *entity.RunToolCall) entity.RunToolCall {
	notification := publicToolFields(call)
	if fileReadHasReceipt(call) {
		restrictFileActivity(&notification)
	}
	return notification
}

// publicToolFields copies a call without initiator-only extensions. File receipts still
// require viewer-specific authorization before being exposed to other readers.
// publicToolFields копирует вызов без расширений инициатора. Квитанции чтения требуют
// проверки прав конкретного читателя до выдачи другим пользователям.
func publicToolFields(call *entity.RunToolCall) entity.RunToolCall {
	notification := *call
	notification.SafeParameters = maps.Clone(call.SafeParameters)
	delete(notification.SafeParameters, catalogRequestKey)
	delete(notification.SafeParameters, runtimecontract.UserActivityKey)
	delete(notification.SafeParameters, "searchActivity")
	delete(notification.SafeParameters, "workspaceActivity")
	return notification
}

// restrictActivityDetails runs after run.view and before ordinary/debug projection alike. It
// reuses the active snapshot and resolves at most one grant set per emitting agent on this page.
// restrictActivityDetails работает после run.view до разделения обычной и отладочной проекций.
// В том же снимке для каждого сотрудника на странице разрешается один набор действующих прав.
func (repository *Repository) restrictActivityDetails(ctx context.Context, tx pgx.Tx, current scope, projectRef string, initiator bool, events []entity.RunEvent) error {
	if err := projectFileActivity(ctx, tx, current, initiator, events); err != nil {
		return err
	}
	grants := map[string][]runtimecontract.RunnerIntegrationGrant{}
	var search searchActivityPage
	var workspaceChecked, workspaceAllowed bool
	for i := range events {
		event := &events[i]
		tool := event.ToolCall
		if tool == nil {
			continue
		}
		params := tool.SafeParameters
		delete(params, catalogRequestKey)
		_, hadDetails := params[runtimecontract.UserActivityKey]
		if !initiator {
			*tool = publicToolFields(tool)
			if hadDetails && !fileReadHasReceipt(tool) {
				tool.SafeParameters["activityRestricted"] = true
			}
			continue
		}
		if _, ok := params[runtimecontract.UserActivityKey]; ok {
			if !validUserToolActivity(command.RunToolCallInput{Tool: tool.Tool, Revision: tool.Revision, State: tool.State, DurationMS: tool.DurationMS, SafeResult: tool.SafeResult, SafeParameters: params, GrantRef: tool.GrantRef, CapabilityRef: tool.CapabilityRef}) {
				delete(params, runtimecontract.UserActivityKey)
			}
		}
		_, workspace := params["workspaceActivity"]
		_, detail := params[runtimecontract.UserActivityKey]
		if detail && tool.Tool == "find_platform_resources" {
			activity, _ := params[runtimecontract.UserActivityKey].(map[string]any)
			response, _ := activity["response"].(string)
			permitted, err := repository.canReadPlatformSearchActivity(ctx, tx, current, &search, response)
			if err != nil {
				return err
			}
			if !permitted {
				params["activityRestricted"] = true
				delete(params, runtimecontract.UserActivityKey)
			}
			continue
		}
		if workspace || detail && (strings.HasPrefix(tool.Tool, "CODEX_") || runtimecontract.IsRuntimeFileTool(tool.Tool) || tool.Tool == runtimecontract.WorkspacePolicyTool) {
			if !workspaceChecked {
				authority, err := repository.capabilityAuthority(ctx, tx, current, projectRef, event.Actor.Ref)
				if err != nil {
					return err
				}
				workspaceAllowed = authority.allowed("artifact.view", entity.AccessScope{Kind: "RESOURCE_KIND", ProjectRef: projectRef, ResourceKind: "ARTIFACT"})
				workspaceChecked = true
			}
			if !workspaceAllowed {
				if detail {
					params["activityRestricted"] = true
				}
				delete(params, runtimecontract.UserActivityKey)
			}
			name, _ := params["tool"].(string)
			if !workspaceAllowed || tool.Tool != runtimecontract.NativeToolKindDynamicTool || params["namespace"] != "workspace" || !runtimecontract.ValidWorkspaceActivity(name, params["workspaceActivity"]) {
				delete(params, "workspaceActivity")
			}
		}
		if _, ok := params["searchActivity"]; !ok && !(detail && tool.GrantRef != "" && !runtimecontract.IsRuntimeFileTool(tool.Tool)) {
			continue
		}
		ref := event.Actor.Ref
		if _, ok := grants[ref]; !ok {
			_, allowed, err := repository.agentCapabilityAuthority(ctx, tx, current, projectRef, ref, nil)
			if err != nil {
				return err
			}
			grants[ref] = runtimeRevisionGrants(allowed)
		}
		if !canReadIntegrationActivity(tool, grants[ref]) {
			if detail {
				params["activityRestricted"] = true
			}
			delete(params, runtimecontract.UserActivityKey)
		}
		if !canReadSearchActivity(tool, grants[ref]) {
			delete(params, "searchActivity")
		}
	}
	return nil
}

// searchActivityTarget names an immutable reference for the same visibility check as the original search.
// searchActivityTarget задаёт точную ссылку для той же проверки доступа, что выполнялась при поиске.
type searchActivityTarget struct {
	Kind       string `json:"kind"`
	Ref        string `json:"ref"`
	ProjectRef string `json:"project_ref"`
}

// searchActivityPage reuses the reader's bindings and exact visibility decisions only within this snapshot.
// searchActivityPage хранит права читателя и решения по отдельным объектам только в пределах одного снимка.
type searchActivityPage struct {
	authority capabilityAuthority
	visible   map[searchActivityTarget]bool
}

// canReadPlatformSearchActivity checks every stored match against current access without rerunning the search.
// canReadPlatformSearchActivity проверяет доступ к каждой сохранённой строке без повторного поиска.
func (repository *Repository) canReadPlatformSearchActivity(ctx context.Context, tx pgx.Tx, current scope, page *searchActivityPage, response string) (bool, error) {
	if response == "" {
		return true, nil
	}
	var result struct {
		Items   []searchActivityTarget
		Results map[string]int
	}
	if json.Unmarshal([]byte(response), &result) != nil || len(result.Items) > maximumAssistantSearchResults || result.Items == nil && result.Results == nil {
		return false, nil
	}
	for _, item := range result.Items {
		if item.Kind == "" || item.Ref == "" || item.Kind == "SECRET" {
			return false, nil
		}
		if page.visible == nil {
			authority, err := repository.capabilityAuthority(ctx, tx, current, "", "")
			if err != nil {
				return false, err
			}
			page.authority = authority
			page.visible = make(map[searchActivityTarget]bool)
		}
		allowed, seen := page.visible[item]
		if !seen {
			a := &page.authority
			var err error
			allowed, err = repository.resourceVisible(ctx, tx, current, a.subject, a.bindings, item.Kind, item.Ref, item.ProjectRef, a.evaluatedAt)
			if err != nil {
				return false, err
			}
			page.visible[item] = allowed
		}
		if !allowed {
			return false, nil
		}
	}
	return true, nil
}

// canReadIntegrationActivity binds user content to the original connection and grant generation.
// canReadIntegrationActivity сверяет содержимое с исходными версиями подключения и разрешения.
func canReadIntegrationActivity(tool *entity.RunToolCall, grants []runtimecontract.RunnerIntegrationGrant) bool {
	detail, _ := tool.SafeParameters[runtimecontract.UserActivityKey].(map[string]any)
	for _, grant := range grants {
		if grant.Ref == tool.GrantRef && grant.CapabilityKey == tool.CapabilityRef && grant.ConnectionRef == tool.SafeParameters["connection_ref"] && detail["grantVersion"] == strconv.FormatInt(grant.GrantVersion, 10) && detail["connectionVersion"] == strconv.FormatInt(grant.ConnectionVersion, 10) {
			return true
		}
	}
	return false
}

// canReadSearchActivity requires the exact original grant and connection versions. A new grant
// for the same operation cannot reveal an older request after revocation or rebinding.
// canReadSearchActivity требует исходные версии разрешения и подключения. Повторная выдача права
// на ту же операцию после отзыва или смены привязки не открывает старый запрос.
func canReadSearchActivity(tool *entity.RunToolCall, grants []runtimecontract.RunnerIntegrationGrant) bool {
	fields, _ := tool.SafeParameters["searchActivity"].(map[string]any)
	if tool.Tool != "invoke_integration" || !runtimecontract.ValidSearchActivity(tool.CapabilityRef, fields) {
		return false
	}
	for _, grant := range grants {
		if runtimecontract.SearchActivityGrant(grant) && grant.Ref == tool.GrantRef && grant.CapabilityKey == tool.CapabilityRef &&
			grant.ConnectionRef == tool.SafeParameters["connection_ref"] && fields["grantVersion"] == strconv.FormatInt(grant.GrantVersion, 10) &&
			fields["connectionVersion"] == strconv.FormatInt(grant.ConnectionVersion, 10) {
			return true
		}
	}
	return false
}
