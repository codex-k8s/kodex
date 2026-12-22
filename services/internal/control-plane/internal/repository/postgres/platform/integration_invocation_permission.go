package platform

import (
	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
)

// integrationInvocationActorPermission separates assigned Kubernetes/SSH use from Connection editing.
// It accepts only the already validated immutable package; legacy adapters preserve their existing
// management policy. Current grant, root, identity and RuntimeRevision eligibility stay mandatory.
// integrationInvocationActorPermission разделяет assigned Kubernetes/SSH use и редактирование Connection.
// Принимает только validated immutable package; legacy adapters сохраняют прежнюю management policy.
// Current grant/root/identity/RuntimeRevision eligibility остаются обязательными.
func integrationInvocationActorPermission(definition integrationpackage.Package) string {
	delivery, known := definition.ConnectionCredentialDelivery()
	if known && definition.Metadata.Key == integrationpackage.KubernetesDefinitionKey && definition.Spec.Adapter == "KUBERNETES" && delivery.Kind == integrationpackage.CredentialDeliveryBrokerIdentity && delivery.BrokerPurpose == "KUBERNETES_TARGET" {
		return "integration.view"
	}
	if known && (definition.Metadata.Key == integrationpackage.SSHManagedDefinitionKey || definition.Metadata.Key == integrationpackage.SSHExecuteDefinitionKey) && definition.Spec.Adapter == "SSH_TARGET" && delivery.Kind == integrationpackage.CredentialDeliveryBrokerIdentity && delivery.BrokerPurpose == "SSH_TARGET" {
		return "integration.view"
	}
	return "integration.manage"
}

// assignedInvocationPermission selects the initiator permission at resolution and claim.
// Callers verify the grant and the pinned package before checking the exact connection.
// assignedInvocationPermission выбирает право инициатора при создании и захвате вызова.
// Обе точки проверяют назначение и закреплённый пакет до проверки конкретного подключения.
func assignedInvocationPermission(definition integrationpackage.Package, key string, policy entity.IntegrationCredentialPolicy) string {
	if policy != entity.IntegrationCredentialProjectShared || definition.Metadata.Key != "openapi-mcp" ||
		definition.Spec.Adapter != string(integrationpackage.AdapterOpenAPIMCP) ||
		(definition.Metadata.Origin != integrationpackage.OriginUI && definition.Metadata.Origin != integrationpackage.OriginGit) {
		return integrationInvocationActorPermission(definition)
	}
	operation, ok := definition.Capability(key)
	if ok && operation.CallableByAgent() && operation.Risk == string(integrationpackage.RiskRead) &&
		operation.Execution.Idempotency == string(integrationpackage.IdempotencyReadOnly) &&
		operation.OpenAPI != nil && operation.OpenAPI.Method == "GET" && operation.ResourceScope.Kind == "HTTPS_RESOURCE" {
		return "integration.view"
	}
	return "integration.manage"
}
