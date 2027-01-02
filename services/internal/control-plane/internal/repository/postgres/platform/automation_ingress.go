package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/codex-k8s/kodex/libs/go/internalrpcauth"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	port "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value/automation"
	"github.com/jackc/pgx/v5"
)

// deliveryIdentifier matches the opaque alphabet accepted by the public transport.
// deliveryIdentifier повторяет допустимый алфавит непрозрачных идентификаторов внешнего транспорта.
var deliveryIdentifier = regexp.MustCompile("^[A-Za-z0-9_-]{8,128}$")

// ConfigureAutomationVerifier installs a verification-only adapter during process startup.
// ConfigureAutomationVerifier задаёт при запуске процесса адаптер только для проверки.
func (r *Repository) ConfigureAutomationVerifier(v port.AutomationVerifier) { r.automationVerifier = v }

// verifyAutomationMAC authenticates the exact URL, delivery, timestamp and unmodified body.
// verifyAutomationMAC проверяет точный адрес, доставку, время и исходное тело запроса.
func (r *Repository) verifyAutomationMAC(ctx context.Context, rev entity.IntegrationCredentialRevision, sig value.AutomationSignature, path string, body []byte) error {
	now := time.Now().Unix()
	if sig.Origin == "" || sig.Origin != r.interactionPublicOrigin || !deliveryIdentifier.MatchString(sig.DeliveryID) || len(sig.Signature) != sha256.Size || sig.TimestampSeconds < now-120 || sig.TimestampSeconds > now+120 {
		return errs.ErrForbidden
	}
	if r.automationVerifier == nil {
		return errs.ErrUnavailable
	}
	prefix := "v1\n" + strconv.FormatInt(sig.TimestampSeconds, 10) + "\n" + sig.DeliveryID + "\n" + sig.Origin + path + "\n"
	msg := append([]byte(prefix), body...)
	defer clear(msg)
	ok, err := r.automationVerifier.VerifyAutomation(ctx, rev, msg, sig.Signature)
	if err != nil {
		return errs.ErrUnavailable
	}
	if !ok {
		return errs.ErrForbidden
	}
	return nil
}

// webhookSource is resolved from the endpoint alone. No field originates from the payload.
// webhookSource определяется только адресом. Ни одно поле не берётся из содержимого запроса.
type webhookSource struct {
	orgID, projectID, project, rule, actor string
	revision                               int64
	definition                             automation.Definition
	key                                    entity.IntegrationCredentialRevision
}

// lookupWebhook resolves the current publisher and destination within the transport tenant.
// lookupWebhook определяет текущего издателя и получателя в организации шлюза.
func lookupWebhook(ctx context.Context, tx pgx.Tx, tenant, endpoint string) (webhookSource, error) {
	var src webhookSource
	err := tx.QueryRow(ctx, automationEndpoint, tenant, endpoint).Scan(&src.orgID, &src.projectID, &src.project, &src.rule, &src.revision, &src.definition, &src.key, &src.actor)
	if errors.Is(err, pgx.ErrNoRows) {
		return src, errs.ErrForbidden
	}
	if err != nil || src.definition.Validate() != nil {
		return src, errs.ErrUnavailable
	}
	return src, nil
}

// ReceiveAutomationEvent verifies the signature before acquiring the project lock. Under that lock
// it rechecks the credential and active revision and commits receipt and branch intents together.
// ReceiveAutomationEvent проверяет подпись до блокировки проекта. Под блокировкой повторно сверяет
// ключ и действующую версию и фиксирует квитанцию вместе с решениями по веткам.
func (r *Repository) ReceiveAutomationEvent(ctx context.Context, p value.Principal, endpoint string, sig value.AutomationSignature, data []byte) (value.AutomationReceipt, error) {
	var empty value.AutomationReceipt
	if len(endpoint) < 22 || len(endpoint) > 96 || !deliveryIdentifier.MatchString(endpoint) || len(data) > 256<<10 {
		return empty, errs.ErrInvalid
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return empty, errs.ErrUnavailable
	}
	defer func() { _ = tx.Rollback(ctx) }()
	src, err := lookupWebhook(ctx, tx, p.AuthorityTenant, endpoint)
	if err != nil {
		return empty, err
	}
	if err = r.verifyAutomationMAC(ctx, src.key, sig, "/api/v1/hooks/"+endpoint, data); err != nil {
		return empty, err
	}
	var document map[string]any
	if !utf8.Valid(data) || internalrpcauth.DecodeStrictJSON(data, &document) != nil {
		return empty, errs.ErrInvalid
	}
	kind, _ := document["eventType"].(string)
	if !automation.ValidName(kind) || len(kind) > 128 {
		return empty, errs.ErrInvalid
	}
	if err = lockAutomationGraph(ctx, tx, scope{organizationID: src.orgID, authorityProjectID: src.projectID}, src.project); err != nil {
		return empty, err
	}
	locked, err := lookupWebhook(ctx, tx, p.AuthorityTenant, endpoint)
	if err != nil {
		return empty, err
	}
	if locked.key != src.key || locked.rule != src.rule || locked.revision != src.revision || locked.projectID != src.projectID {
		return empty, errs.ErrConflict
	}
	s, err := resolveScopeFrom(ctx, tx, value.Principal{ActorID: src.actor, AuthorityTenant: p.AuthorityTenant, ProjectRef: src.projectID, CorrelationRef: p.CorrelationRef}, nil)
	if err != nil {
		return empty, err
	}
	if err = r.automationAccess(ctx, tx, s, src.project, false); err != nil {
		return empty, err
	}
	out, err := r.recordWebhook(ctx, tx, s, src, "hook:"+sig.DeliveryID, kind, data)
	if err != nil {
		return empty, err
	}
	if tx.Commit(ctx) != nil {
		return empty, errs.ErrUnavailable
	}
	return out, nil
}

// recordWebhook returns the original receipt on a byte-identical replay, even after republishing.
// recordWebhook возвращает исходную квитанцию для тех же байтов даже после повторной публикации.
func (r *Repository) recordWebhook(ctx context.Context, tx pgx.Tx, s scope, src webhookSource, key, kind string, data []byte) (value.AutomationReceipt, error) {
	var out value.AutomationReceipt
	var digest string
	err := tx.QueryRow(ctx, automationExistingEvent, s.organizationID, s.authorityProjectID, src.rule, key).Scan(&out.Ref, &digest)
	if err == nil {
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != digest {
			return value.AutomationReceipt{}, errs.ErrConflict
		}
		out.Duplicate = true
		return out, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return out, errs.ErrUnavailable
	}
	id, ref, err := addAutomationEvent(ctx, tx, s, src.rule, src.revision, key, kind, "", data)
	if err != nil {
		return out, err
	}
	out.Ref = ref
	if !slices.Contains(src.definition.Source.EventTypes, kind) {
		return out, writeAutomation(ctx, tx, automationRouteEvent, id, "FILTERED", "EVENT_TYPE")
	}
	return out, r.routeAutomation(ctx, tx, s, src.definition, routeSource{eventID: id, project: src.project, data: data})
}
