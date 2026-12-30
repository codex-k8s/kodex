package platform

import (
	"context"
	_ "embed"
	"errors"
	"strings"
	"time"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value/automation"
	"github.com/jackc/pgx/v5"
)

// automationFileDelivery joins only the active rule, receiver, terminal source and started delivery generation.
// automationFileDelivery связывает только действующее правило, получателя, итог источника и начатую попытку.
//
//go:embed sql/automation_files__delivery.sql
var automationFileDelivery string

// automationDeliveryScope is derived entirely from the durable delivery rather than receiver claims.
// automationDeliveryScope определяется целиком данными сохранённой доставки независимо от заявлений получателя.
type automationDeliveryScope struct {
	orgID, projectID, project, source, actor, branch, receiver string
	receiverVersion                                            int64
	key                                                        entity.IntegrationCredentialRevision
	pins                                                       []automationPin
	rule                                                       automation.Definition
}

// lookupAutomationDelivery resolves internal identities through the gateway tenant and active receiver.
// lookupAutomationDelivery находит внутренние идентификаторы через организацию шлюза и действующего получателя.
func lookupAutomationDelivery(ctx context.Context, tx pgx.Tx, tenant, delivery string) (automationDeliveryScope, error) {
	var src automationDeliveryScope
	err := tx.QueryRow(ctx, automationFileDelivery, pgx.StrictNamedArgs{"tenant": tenant, "delivery_id": delivery}).Scan(&src.orgID, &src.projectID, &src.project, &src.source, &src.actor, &src.key, &src.pins, &src.branch, &src.rule, &src.receiver, &src.receiverVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return src, errs.ErrForbidden
	}
	if err != nil || src.rule.Validate() != nil {
		return src, errs.ErrUnavailable
	}
	return src, nil
}

// DownloadAutomationFile authenticates each part, rechecks the publication and access and commits an audit before exposing bytes.
// DownloadAutomationFile проверяет подпись фрагмента, публикацию и права, затем фиксирует аудит до выдачи байтов.
func (r *Repository) DownloadAutomationFile(ctx context.Context, p value.Principal, in value.AutomationFileRequest) (value.AutomationFilePart, error) {
	var empty value.AutomationFilePart
	if !in.Valid() {
		return empty, errs.ErrInvalid
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return empty, errs.ErrUnavailable
	}
	defer func() { _ = tx.Rollback(ctx) }()
	src, err := lookupAutomationDelivery(ctx, tx, p.AuthorityTenant, in.DeliveryID)
	if err != nil {
		return empty, err
	}
	path, body := in.SignedTarget()
	if err = r.verifyAutomationMAC(ctx, src.key, in.Signature, path, body); err != nil {
		return empty, err
	}
	if err = lockAutomationGraph(ctx, tx, scope{organizationID: src.orgID, authorityProjectID: src.projectID}, src.project); err != nil {
		return empty, err
	}
	locked, err := lookupAutomationDelivery(ctx, tx, p.AuthorityTenant, in.DeliveryID)
	if err != nil {
		return empty, err
	}
	if locked.projectID != src.projectID || locked.key != src.key || locked.receiver != src.receiver || locked.receiverVersion != src.receiverVersion {
		return empty, errs.ErrForbidden
	}
	src = locked
	actor, err := resolveScopeFrom(ctx, tx, value.Principal{ActorID: src.actor, AuthorityTenant: p.AuthorityTenant, ProjectRef: src.projectID, CorrelationRef: p.CorrelationRef}, nil)
	if err != nil {
		return empty, err
	}
	if err = r.automationAccess(ctx, tx, actor, src.project, true); err != nil {
		return empty, err
	}
	pin, err := src.file(in)
	if err != nil {
		return empty, err
	}
	selected, err := readAutomationSelections(ctx, tx, actor, src.project, src.source, asJSON([]automationPin{pin}), false)
	if err != nil {
		return empty, err
	}
	if len(selected) != 1 || !pin.matches(selected[0].pin) {
		return empty, errs.ErrForbidden
	}
	item := selected[0]
	if in.Offset > item.object.SizeBytes {
		return empty, errs.ErrAutomationFileRange
	}
	content, err := r.readAutomationContent(ctx, item.object, pin, in.Offset, in.Limit)
	if err != nil {
		return empty, err
	}
	if pin.Expires <= time.Now().Unix() {
		return empty, errs.ErrForbidden
	}
	audit, err := newRef("aud")
	if err != nil {
		return empty, errs.ErrUnavailable
	}
	_, err = tx.Exec(ctx, queryArtifactsDownloadartifactInsertAuditEvent, pgx.StrictNamedArgs{
		"audit_ref": audit, "organization_id": actor.organizationID, "project_id": actor.authorityProjectID, "subject_id": actor.actorID,
		"action": "artifact.download", "artifact_ref": item.item.Ref, "safe_summary": "i18n:ARTIFACT_DOWNLOADED", "correlation_ref": actor.correlationRef,
	})
	if err != nil || tx.Commit(ctx) != nil {
		return empty, errs.ErrUnavailable
	}
	return value.AutomationFilePart{Content: content, Size: item.object.SizeBytes, SHA256: strings.TrimPrefix(item.object.Digest, "sha256:"), MediaType: item.item.MediaType}, nil
}

// file restricts an opaque file reference to the published branch's own link selection and expiry.
// file ограничивает ссылку на файл выбранной веткой публикации и сроком действия.
func (src automationDeliveryScope) file(in value.AutomationFileRequest) (automationPin, error) {
	t, err := automationBranch(src.rule, src.branch)
	if err != nil || t.Kind != "WEBHOOK" || t.ConnectionRef != src.receiver || t.ConnectionVersion != src.receiverVersion {
		return automationPin{}, errs.ErrForbidden
	}
	for _, pin := range src.pins {
		if pin.Link != in.FileRef || pin.Origin != in.Signature.Origin || pin.Purpose != "" || pin.Expires <= time.Now().Unix() {
			continue
		}
		for _, f := range t.Files {
			if f.Mode == "LINK" && (pin.Path == f.Path || strings.HasPrefix(pin.Path, f.Path+"/")) {
				return pin, nil
			}
		}
	}
	return automationPin{}, errs.ErrForbidden
}
