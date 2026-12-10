package platform

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"time"

	"github.com/codex-k8s/kodex/libs/go/controlplaneclient"
	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/jackc/pgx/v5"
)

// runtimeWebReadAuthoritySQL resolves the actor, active native writer, and current authoritative
// environment pins from an exact lease without reading web content or secret values.
// runtimeWebReadAuthoritySQL разрешает инициатора, активного писателя и закреплённое окружение
// по точной аренде без чтения веб-содержимого и секретов.
//
//go:embed sql/runtime_web_read__authority.sql
var runtimeWebReadAuthoritySQL string

// AuthorizeRuntimeWebRead permits a single public HTTPS GET after rechecking current actor
// permissions, execution lineage and the unchanged environment binding. It creates no reusable
// permission and makes no network request. Every redirect and response disclosure is rechecked.
// AuthorizeRuntimeWebRead допускает один публичный HTTPS GET после сверки прав инициатора,
// цепочки выполнения и неизменной привязки окружения. Повторно используемое право и сетевой
// запрос не создаются. Переход по редиректу и выдача ответа требуют повторной проверки.
func (repository *Repository) AuthorizeRuntimeWebRead(ctx context.Context, principal value.Principal, input command.LeaseInput, revisionDigest, rawURL string) error {
	if principal.CallerWorkload != "runtime-controller" || principal.Permission != controlplaneclient.AuthorizeRuntimeWebReadOperation {
		return errs.ErrForbidden
	}
	target, err := runtimecontract.ParseRuntimeWebReadURL(rawURL)
	if err != nil || target.String() != rawURL || !runtimecontract.ValidSHA256Text(revisionDigest) ||
		input.LeaseRef == "" || input.Fence == "" || input.Generation < 1 {
		return errs.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	current, tx, err := repository.beginScopedTransaction(ctx, principal, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return err
	}
	defer rollbackWorkMessageTx(ctx, tx)

	fence := sha256.Sum256([]byte(input.Fence))
	var actorID, actorRef, runRef, agentRef, projectID, projectRef string
	var expiresAt time.Time
	var managedWorkspace bool
	var resources, volumes, network, kube []byte
	var resourceDigest, volumeDigest, networkDigest, kubeDigest string
	err = tx.QueryRow(ctx, runtimeWebReadAuthoritySQL, pgx.StrictNamedArgs{
		"organization_id": current.organizationID, "lease_ref": input.LeaseRef,
		"fence_digest": hex.EncodeToString(fence[:]), "generation": input.Generation, "revision_digest": revisionDigest,
	}).Scan(&actorID, &actorRef, &runRef, &agentRef, &projectID, &projectRef, &expiresAt,
		&managedWorkspace, &resources, &volumes, &network, &kube, &resourceDigest, &volumeDigest, &networkDigest, &kubeDigest)
	if errors.Is(err, pgx.ErrNoRows) {
		return errs.ErrForbidden
	}
	if err != nil {
		return errs.ErrUnavailable
	}
	if current.authorityProjectID != "" && current.authorityProjectID != projectID {
		return errs.ErrForbidden
	}
	policy, err := decodeRuntimeEnvironmentPolicy(managedWorkspace, resources, volumes, network, kube, resourceDigest, volumeDigest, networkDigest, kubeDigest)
	if err != nil {
		return errs.ErrUnavailable
	}
	if !runtimecontract.RuntimeWebAccessAllowsGET(policy.Network.WebAccess, target) {
		return errs.ErrForbidden
	}

	current.actorID, current.actorRef, current.authorityProjectID = actorID, actorRef, projectID
	runAccessUntil, err := repository.requireAccessUntil(ctx, tx, current, "run.view",
		entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "RUN", ResourceRef: runRef, ProjectRef: projectRef})
	if err != nil {
		return concealAccessDenial(err, errs.ErrForbidden)
	}
	agentAccessUntil, err := repository.requireAccessUntil(ctx, tx, current, "agent.launch",
		entity.AccessScope{Kind: "RESOURCE_INSTANCE", ResourceKind: "AGENT", ResourceRef: agentRef, ProjectRef: projectRef})
	if err != nil {
		return concealAccessDenial(err, errs.ErrForbidden)
	}
	now := time.Now()
	if !now.Before(expiresAt) || (!runAccessUntil.IsZero() && !now.Before(runAccessUntil)) ||
		(!agentAccessUntil.IsZero() && !now.Before(agentAccessUntil)) {
		return errs.ErrForbidden
	}
	if tx.Commit(ctx) != nil {
		return errs.ErrUnavailable
	}
	return nil
}
