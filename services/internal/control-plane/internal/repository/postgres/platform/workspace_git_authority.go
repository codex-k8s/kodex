package platform

import (
	"context"
	"encoding/json"

	"github.com/codex-k8s/kodex/libs/go/repositorybundle/gittransfer"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	repo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// gitBinding is reconstructed in both transactions, exclusively from current owner records.
// gitBinding восстанавливается в обеих транзакциях исключительно из текущих записей владельца.
type gitBinding struct{ project, source, grant, target, direction string }

// authorizeGitExecution rechecks the exact runtime generation, grant revision and initiating user's access.
// A completed fetch also requires the receipt of this node referencing the very same immutable transfer.
// authorizeGitExecution сверяет поколение исполнения, версию разрешения и доступ инициатора.
// Для чтения также требуется квитанция этого узла с указателем на тот же неизменяемый пакет.
func (repository *Repository) authorizeGitExecution(ctx context.Context, tx pgx.Tx, current scope, in repo.WorkspaceGitTransfer) (gitBinding, error) {
	var b gitBinding
	r := in.Request
	lease, err := repository.lease(ctx, tx, current, command.LeaseInput{LeaseRef: in.Lease, Fence: in.Fence, Generation: in.Generation}, true)
	if err != nil {
		return b, err
	}
	var connection, provider, version, digest, operation string
	var policy entity.IntegrationCredentialPolicy
	err = tx.QueryRow(ctx, queryGitTransferExecution, pgx.StrictNamedArgs{"id": lease["leaseID"], "org": current.organizationID, "grant": r.Grant, "invocation": r.Invocation, "ref": r.Ref}).Scan(&b.project, &connection, &provider, &version, &digest, &operation, &policy, &current.actorRef)
	if err != nil {
		return b, gitTransferError(err)
	}
	definition, err := repository.integrationPackage(ctx, tx, current.organizationID, connection, provider, version, digest)
	capability, ok := definition.Capability(operation)
	if err != nil || !ok || capability.Operation != operation {
		return b, errs.ErrForbidden
	}
	if repository.requireAccess(ctx, tx, current, assignedInvocationPermission(definition, operation, policy), entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "INTEGRATION", ResourceRef: connection}) != nil {
		return b, errs.ErrForbidden
	}
	b.grant = r.Grant
	if r.Part != nil && operation == provider+".git.push" {
		b.source, b.target, b.direction = in.Lease, r.Target, "PUSH"
	} else if r.Part == nil && operation == provider+".git.fetch" && r.Invocation != "" {
		if _, err := repository.selectPersonalInvocationCredentialTx(ctx, tx, current.organizationID, r.Invocation); err != nil {
			return b, err
		}
		b.source, b.direction = r.Invocation, "FETCH"
	} else {
		return b, errs.ErrForbidden
	}
	return b, nil
}

// authorizeGitInvocation retains the same claim eligibility as dispatch and revalidates the
// approved intent, exact grant, execution mode and personal credential admission on every part.
// authorizeGitInvocation использует тот же допуск, что и при выдаче работы, и повторно сверяет
// утверждённое действие, разрешение, режим записи и допуск личного подключения для каждой части.
func (repository *Repository) authorizeGitInvocation(ctx context.Context, tx pgx.Tx, current scope, in repo.WorkspaceGitTransfer) (gitBinding, error) {
	var b gitBinding
	r := in.Request
	choice, err := repository.selectPersonalInvocationCredentialTx(ctx, tx, current.organizationID, r.Invocation)
	if err != nil {
		return b, err
	}
	var c integrationInvocationCandidate
	err = scanIntegrationInvocationCandidate(tx.QueryRow(ctx, queryWorkersClaimintegrationinvocationsSelectIntegrationInvocationsOrganizationIdState, current.organizationID, 1, "integration-gateway", "MANAGED_MCP", false, r.Invocation, false, false, false), &c)
	if err != nil {
		return b, gitTransferError(err)
	}
	if c.ref != r.Invocation || c.generation != in.Generation || c.credentialPolicy != choice.context.policy || c.definitionKey != "github" && c.definitionKey != "gitlab" || c.operation != c.capabilityKey {
		return b, errs.ErrForbidden
	}
	if c.approvalPolicy == "HUMAN_SCOPED" {
		if err := lockIntegrationApprovalCallTx(ctx, tx, current.organizationID, c.id); err != nil {
			return b, err
		}
	}
	credential := ""
	personal := c.credentialPolicy == entity.IntegrationCredentialInitiatorRequired
	if personal {
		if choice.selection.Credential == nil {
			return b, errs.ErrForbidden
		}
		credential = choice.selection.Credential.Ref
	}
	err = tx.QueryRow(ctx, queryGitTransferInvocation, pgx.StrictNamedArgs{"id": c.id, "org": current.organizationID, "lease": in.Lease, "generation": in.Generation, "digest": gittransfer.Digest([]byte(in.Fence)), "instance": in.Instance, "personal": personal, "binding": choice.bindingID, "binding_generation": choice.selection.BindingGeneration, "credential": credential}).Scan(&b.project)
	if err != nil {
		return b, gitTransferError(err)
	}
	definition, err := repository.integrationPackage(ctx, tx, current.organizationID, c.connectionRef, c.definitionKey, c.definitionVersion, c.definitionDigest)
	current.actorRef = c.initiatorRef
	if err != nil || repository.requireAccess(ctx, tx, current, assignedInvocationPermission(definition, c.capabilityKey, c.credentialPolicy), entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "INTEGRATION", ResourceRef: c.connectionRef}) != nil {
		return b, errs.ErrForbidden
	}
	b.grant = c.grantRef
	if r.Part != nil && c.operation == c.definitionKey+".git.fetch" {
		b.source, b.direction, b.target = r.Invocation, "FETCH", gittransfer.Digest([]byte(in.Lease))
	} else if r.Part == nil && c.operation == c.definitionKey+".git.push" {
		var fields map[string]any
		if json.Unmarshal(c.boundedInput, &fields) != nil || fields["bundle_ref"] != r.Ref {
			return b, errs.ErrForbidden
		}
		b.direction, b.target = "PUSH", gittransfer.TargetDigest(fields)
	} else {
		return b, errs.ErrForbidden
	}
	return b, nil
}
