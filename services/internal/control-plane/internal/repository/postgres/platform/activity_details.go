package platform

import (
	"context"
	"maps"
	"strconv"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// validActivityDetails verifies the typed extension before any durable effect. Old receipts
// retain their previous contract without synthesized details.
// validActivityDetails проверяет расширение до записи. Старые квитанции сохраняют прежний
// контракт без восстановления отсутствующих данных.
func validActivityDetails(input command.RunToolCallInput) bool {
	params := input.SafeParameters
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
	notification := *call
	notification.SafeParameters = maps.Clone(call.SafeParameters)
	delete(notification.SafeParameters, "searchActivity")
	delete(notification.SafeParameters, "workspaceActivity")
	return notification
}

// restrictActivityDetails runs after run.view and before ordinary/debug projection alike. It
// reuses the active snapshot and resolves at most one grant set per emitting agent on this page.
// restrictActivityDetails работает после run.view до разделения обычной и отладочной проекций.
// В том же снимке для каждого сотрудника на странице разрешается один набор действующих прав.
func (repository *Repository) restrictActivityDetails(ctx context.Context, tx pgx.Tx, current scope, projectRef string, events []entity.RunEvent) error {
	grants := map[string][]runtimecontract.RunnerIntegrationGrant{}
	var workspaceChecked, workspaceAllowed bool
	for i := range events {
		event := &events[i]
		tool := event.ToolCall
		if tool == nil {
			continue
		}
		params := tool.SafeParameters
		if _, ok := params["workspaceActivity"]; ok {
			if !workspaceChecked {
				authority, err := repository.capabilityAuthority(ctx, tx, current, projectRef, event.Actor.Ref)
				if err != nil {
					return err
				}
				workspaceAllowed = authority.allowed("artifact.view", entity.AccessScope{Kind: "RESOURCE_KIND", ProjectRef: projectRef, ResourceKind: "ARTIFACT"})
				workspaceChecked = true
			}
			name, _ := params["tool"].(string)
			if !workspaceAllowed || tool.Tool != runtimecontract.NativeToolKindDynamicTool || params["namespace"] != "workspace" || !runtimecontract.ValidWorkspaceActivity(name, params["workspaceActivity"]) {
				delete(params, "workspaceActivity")
			}
		}
		if _, ok := params["searchActivity"]; !ok {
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
		if !canReadSearchActivity(tool, grants[ref]) {
			delete(params, "searchActivity")
		}
	}
	return nil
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
