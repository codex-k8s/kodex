package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	platformrepo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/service/emailpolicy"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// integrationInvocationCandidate keeps only the existing owner-selected claim row, including
// its immutable SSH snapshot. It does not derive actor authority from transported payloads.
// integrationInvocationCandidate хранит существующую owner-selected claim row вместе с
// immutable SSH snapshot; authority не выводится из транспортного payload.
type integrationInvocationCandidate struct {
	id, ref, state, connectionRef, definitionKey, capabilityKey, nodeID, runID string
	initiatorRef                                                               string
	definitionVersion, definitionDigest, operation, risk, approvalPolicy       string
	resourceKind, resourceScopeDigest, effectKey, inputDigest                  string
	approvalScopeDigest, approvalSchemaDigest                                  string
	approvalScopePaths                                                         []string
	grantRef                                                                   string
	grantVersion                                                               int64
	generation                                                                 int64
	configuration, boundedInput, resourceScope                                 []byte
	sshSnapshot                                                                []byte
	credential                                                                 entity.IntegrationCredentialRevision
	credentialCreatedAt                                                        *time.Time
	credentialPolicy                                                           entity.IntegrationCredentialPolicy
}

// scanIntegrationInvocationCandidate uses the same canonical projection for claim and begin.
// No shorter begin reader may omit historical workflow, approval or RuntimeRevision predicates.
// scanIntegrationInvocationCandidate использует одну canonical projection для claim и begin.
// Сокращённый begin reader не исключает проверки historical workflow, approval и RuntimeRevision.
func scanIntegrationInvocationCandidate(row pgx.Row, item *integrationInvocationCandidate) error {
	return row.Scan(
		&item.id, &item.ref, &item.generation, &item.state, &item.connectionRef, &item.definitionKey,
		&item.configuration, &item.capabilityKey, &item.boundedInput, &item.definitionVersion,
		&item.definitionDigest, &item.operation, &item.risk, &item.approvalPolicy,
		&item.resourceKind, &item.resourceScope, &item.resourceScopeDigest, &item.effectKey,
		&item.inputDigest, &item.credential.Ref, &item.credential.Revision, &item.credential.SecretRef,
		&item.credential.SecretUID, &item.credential.SecretResourceVersion, &item.credential.ContentSHA256,
		&item.credentialCreatedAt, &item.initiatorRef, &item.credentialPolicy,
		&item.approvalScopePaths, &item.approvalScopeDigest, &item.approvalSchemaDigest,
		&item.grantRef, &item.grantVersion, &item.nodeID, &item.runID, &item.sshSnapshot,
	)
}

// claimIntegrationInvocationCandidateTx preserves the common adapter validation/claim pipeline.
// The SSH caller owns a savepoint around every check, including target actor ACL, so a permanent
// denial can become a durable admission block after all partial lease writes are rolled back.
// Ordinary adapters retain their previous skip/error/lease behavior.
// claimIntegrationInvocationCandidateTx сохраняет общий adapter validation/claim pipeline.
// SSH caller открывает savepoint до всех проверок, включая target actor ACL; permanent denial
// становится durable admission block после отката частичных lease writes. Ordinary adapters
// сохраняют прежние skip/error/lease переходы.
func (repository *Repository) claimIntegrationInvocationCandidateTx(ctx context.Context, tx pgx.Tx, scope scope, principal value.Principal, instance string, sshLane bool, item integrationInvocationCandidate) (map[string]any, error) {
	if (item.credentialPolicy != entity.IntegrationCredentialProjectShared && item.credentialPolicy != entity.IntegrationCredentialInitiatorRequired) ||
		(item.credentialPolicy == entity.IntegrationCredentialInitiatorRequired && item.credential.Ref != "") {
		return nil, errs.ErrForbidden
	}
	initiatorScope := scope
	initiatorScope.actorRef = item.initiatorRef

	if item.definitionKey == "context7" {
		if err := requireCurrentManagedMCPHealth(ctx, tx, scope.organizationID, item.nodeID, item.connectionRef); err != nil {
			return nil, err
		}
	}
	definition, err := repository.integrationPackage(ctx, tx, scope.organizationID, item.connectionRef, item.definitionKey, item.definitionVersion, item.definitionDigest)
	if err != nil {
		return nil, err
	}
	delivery, validDelivery := definition.ConnectionCredentialDelivery()
	if !validDelivery {
		return nil, errs.ErrForbidden
	}
	if delivery.Kind == integrationpackage.CredentialDeliveryBrokerIdentity &&
		!((definition.Metadata.Key == integrationpackage.KubernetesDefinitionKey && delivery.BrokerPurpose == "KUBERNETES_TARGET") ||
			((definition.Metadata.Key == integrationpackage.SSHManagedDefinitionKey || definition.Metadata.Key == integrationpackage.SSHExecuteDefinitionKey) && delivery.BrokerPurpose == "SSH_TARGET")) {
		return nil, errs.ErrForbidden
	}
	capability, capabilityOK := definition.Capability(item.capabilityKey)
	if !capabilityOK || item.grantVersion < 1 || item.grantRef == "" ||
		capability.Risk != item.risk || capability.Operation != item.operation ||
		definition.ValidateInvocationApprovalPolicy(capability, item.approvalPolicy, item.boundedInput) != nil {
		return nil, errs.ErrForbidden
	}
	accessUntil, accessErr := repository.requireAccessUntil(ctx, tx, initiatorScope, assignedInvocationPermission(definition, capability.Key, item.credentialPolicy), entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "INTEGRATION", ResourceRef: item.connectionRef})
	if accessErr != nil {
		if sshLane || item.resourceKind == "KUBERNETES_TARGET" || item.resourceKind == "SSH_TARGET" {
			return nil, accessErr
		}
		return nil, nil
	}
	if item.approvalPolicy == string(integrationpackage.ApprovalHumanScoped) {
		if definition.Metadata.Key == integrationpackage.SSHManagedDefinitionKey {
			canonicalScopeInput, scopeInputErr := storedSSHScopeInput(item.boundedInput, item.inputDigest)
			if scopeInputErr != nil {
				return nil, errs.ErrForbidden
			}
			defer clear(canonicalScopeInput)
			item.boundedInput = canonicalScopeInput
		}
		resolvedScope, scopeErr := capability.ResolveApprovalScope(item.approvalScopePaths, item.boundedInput)
		schemaDigest, digestErr := capability.InputSchemaDigest()
		if scopeErr != nil || digestErr != nil || resolvedScope.Digest != item.approvalScopeDigest ||
			schemaDigest != item.approvalSchemaDigest {
			return nil, errs.ErrForbidden
		}
		if err := lockIntegrationApprovalCallTx(ctx, tx, scope.organizationID, item.id); err != nil {
			return nil, err
		}
	}
	if item.definitionKey == "email" {
		choice, err := repository.requireEmailInvocationMailboxTx(ctx, tx, scope, item.ref)
		if err != nil {
			return nil, err
		}
		if err := emailpolicy.ValidateCommandApprovalPolicy(choice.mailbox, item.operation, item.boundedInput, item.approvalPolicy); err != nil {
			return nil, err
		}
		if item.approvalPolicy == string(integrationpackage.ApprovalHumanScoped) {
			if err := requireEmailApprovalScopeTx(ctx, tx, scope, choice); err != nil {
				return nil, err
			}
		}
	}
	leaseRef, err := newRef("lea")
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	fence, err := newRef("eff")
	if err != nil {
		return nil, errs.ErrUnavailable
	}
	digest := sha256.Sum256([]byte(fence))
	generation := item.generation + 1
	expiresAt := time.Now().UTC().Add(30 * time.Second)
	deadline, expired, deadlineErr := readRuntimeExecutionDeadline(ctx, tx, scope.organizationID, item.runID)
	if deadlineErr != nil {
		return nil, deadlineErr
	}
	if expired {
		return nil, nil
	}
	if deadline != nil && deadline.EffectiveDeadlineAt.Before(expiresAt) {
		expiresAt = deadline.EffectiveDeadlineAt
	}
	tag, err := tx.Exec(ctx, queryWorkersClaimintegrationinvocationsClaimInvocationLease, item.id, leaseRef, hex.EncodeToString(digest[:]), generation, instance, expiresAt, principal.CallerWorkload, item.state)
	if err != nil {
		return nil, serializableTransactionError(err, errs.ErrConflict)
	}
	if tag.RowsAffected() != 1 {
		return nil, errs.ErrConflict
	}
	configuration, bounded := map[string]any{}, map[string]any{}
	resourceScope := map[string]string{}
	_ = json.Unmarshal(item.configuration, &configuration)
	_ = json.Unmarshal(item.boundedInput, &bounded)
	_ = json.Unmarshal(item.resourceScope, &resourceScope)
	workMode := "EXECUTE"
	if item.state == "UNKNOWN_OUTCOME" {
		workMode = "RECOVER_READ_ONLY"
	}
	dispatchUntil := personalInvocationDispatchUntil(item.credentialPolicy, delivery.Kind, expiresAt, accessUntil)
	claim := map[string]any{
		"invocationRef": item.ref, "connectionRef": item.connectionRef, "definitionKey": item.definitionKey,
		"definitionPackage": asJSON(definition),
		"capabilityKey":     item.capabilityKey, "configuration": configuration, "boundedInput": bounded,
		"definitionVersion": item.definitionVersion, "definitionDigest": item.definitionDigest,
		"operation": item.operation, "risk": item.risk, "approvalPolicy": item.approvalPolicy,
		"grantRef": item.grantRef, "grantVersion": item.grantVersion,
		"resourceKind": item.resourceKind, "resourceScope": resourceScope,
		"resourceScopeDigest": item.resourceScopeDigest, "effectKey": item.effectKey, "inputDigest": item.inputDigest,
		"workMode": workMode,
		"leaseRef": leaseRef, "fence": fence, "generation": generation, "expiresAt": dispatchUntil,
	}
	claim["credentialDeliveryKind"] = string(delivery.Kind)
	if item.credentialPolicy == entity.IntegrationCredentialInitiatorRequired && delivery.Kind == integrationpackage.CredentialDeliveryToken {
		claim["credentialAdmissionRequired"] = true
		claim["resourcePermissionProfile"] = integrationpackage.CredentialResourcePermissionProfile(definition, capability)
	}
	if definition.Metadata.Key == integrationpackage.KubernetesDefinitionKey {
		claim["credentialAdmissionRequired"] = false
		claim["resourcePermissionProfile"] = integrationpackage.CredentialResourcePermissionKubernetesScopedV1
	}
	if delivery.Kind == integrationpackage.CredentialDeliveryBrokerIdentity && delivery.BrokerPurpose == "SSH_TARGET" {
		claim["credentialAdmissionRequired"] = false
		claim["resourcePermissionProfile"] = integrationpackage.CredentialResourcePermissionSSHScopedV1
	}
	if sshLane {
		purpose := ""
		if workMode == "RECOVER_READ_ONLY" {
			purpose = "STATUS"
			if _, err := tx.Exec(ctx, querySSHComposeRecovery, pgx.StrictNamedArgs{"invocation_id": item.id}); err != nil {
				return nil, errs.ErrUnavailable
			}
		}
		prepared, prepareErr := repository.issueSSHComposePermit(ctx, tx, scope, platformrepo.SSHComposeLeaseBinding{
			WorkloadInstance: instance, InvocationRef: item.ref, LeaseRef: leaseRef, Fence: fence, Generation: generation,
		}, purpose, false)
		if prepareErr != nil {
			return nil, prepareErr
		}
		claim["sshSnapshot"], claim["sshPermit"], claim["expiresAt"] = prepared["snapshot"], prepared["permit"], prepared["expiresAt"]
	}
	if item.credentialPolicy == entity.IntegrationCredentialProjectShared && definition.RequiresConnectionCredential() && item.credential.Ref != "" && item.credentialCreatedAt != nil {
		item.credential.CreatedAt = *item.credentialCreatedAt
		claim["credential"] = item.credential
	}
	return claim, nil
}

// personalInvocationDispatchUntil tightens only the ordinary personal TOKEN dispatch envelope; broker identities, EMAIL/NONE and shared calls retain their owner-specific lease contracts. It never changes the persisted reconciliation lease or authorizes an unknown delivery kind.
// personalInvocationDispatchUntil сужает лишь ordinary personal TOKEN dispatch envelope; broker identities, EMAIL/NONE и shared calls сохраняют собственные owner lease contracts. DB reconciliation lease не меняется; unknown delivery kind не получает допуска.
func personalInvocationDispatchUntil(policy entity.IntegrationCredentialPolicy, kind integrationpackage.CredentialDeliveryKind, lease, allowance time.Time) time.Time {
	if policy == entity.IntegrationCredentialInitiatorRequired && kind == integrationpackage.CredentialDeliveryToken && !allowance.IsZero() && allowance.Before(lease) {
		return allowance
	}
	return lease
}
