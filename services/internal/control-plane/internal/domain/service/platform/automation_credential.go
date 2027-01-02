package platform

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/integrationpackage"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/command"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value/automation"
)

// automationBearer accepts the same bounded header alphabet as the outbound adapter.
// automationBearer использует тот же ограниченный алфавит заголовка, что и исходящий адаптер.
var automationBearer = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

// ConfigureAutomationCredential checks the exact project, change and existing receiver before any secret write.
// Only versioned descriptors leave this boundary. A repeated key reconciles the same storage slot.
// ConfigureAutomationCredential проверяет проект, изменение и получателя до записи секрета.
// За границу выходят только версионные дескрипторы. Повтор сверяет ту же запись хранилища.
func (s *Service) ConfigureAutomationCredential(ctx context.Context, p value.Principal, k command.Kind, m value.Mutation, in command.AutomationInput, sign, bearer []byte) (command.Result, error) {
	owner, p, err := s.automationReader(ctx, p, command.AutomationPermission(k))
	if err != nil {
		return command.Result{}, err
	}
	if len(m.IdempotencyKey) < 8 || len(m.IdempotencyKey) > 128 || len(sign) < 32 || len(sign) > 4096 || len(bearer) > 4096 || bytes.Equal(sign, bearer) || !bytes.Equal(sign, bytes.TrimSpace(sign)) || bytes.ContainsAny(sign, "\r\n\x00") || in.ProjectRef == "" || in.Signing != nil || in.Bearer != nil {
		return command.Result{}, errs.ErrInvalid
	}
	if (k == command.CreateAutomationReceiver) != (m.ExpectedVersion == nil) || m.ExpectedVersion != nil && *m.ExpectedVersion < 1 {
		return command.Result{}, errs.ErrInvalid
	}
	switch k {
	case command.CreateAutomationReceiver, command.UpdateAutomationReceiver:
		r := in.Receiver
		if r == nil || !automation.ValidName(r.Name) || integrationpackage.ValidateTelegramPublicOrigin(r.Origin) != nil || len(r.Path) > 512 || !integrationpackage.ValidHTTPSResourcePath(r.Path) || (r.AuthScheme != "HMAC_SHA256" && r.AuthScheme != "HMAC_SHA256_BEARER") || (r.AuthScheme == "HMAC_SHA256_BEARER") != (len(bearer) > 0) || len(bearer) > 0 && !automationBearer.Match(bearer) {
			return command.Result{}, errs.ErrInvalid
		}
	case command.RotateAutomationKey:
		if in.RuleRef == "" || len(bearer) != 0 || in.Receiver != nil {
			return command.Result{}, errs.ErrInvalid
		}
	default:
		return command.Result{}, errs.ErrForbidden
	}
	if err = owner.CheckAutomationCredential(ctx, p, k, m, in); err != nil {
		return command.Result{}, err
	}
	if s.credentialMaterializer == nil {
		return command.Result{}, errs.ErrUnavailable
	}
	store := func(purpose string, data []byte) (*entity.IntegrationCredentialRevision, error) {
		hash := sha256.Sum256([]byte(strings.Join([]string{"automation", string(k), p.AuthorityTenant, p.ActorID, in.ProjectRef, in.RuleRef, in.ReceiverRef, m.IdempotencyKey, purpose}, "\x00")))
		key := "integration-" + hex.EncodeToString(hash[:16])
		raw := bytes.Clone(data)
		defer clear(raw)
		stored, e := s.credentialMaterializer.Materialize(ctx, key, raw)
		if errors.Is(e, ErrCredentialMaterializationConflict) {
			return nil, errs.ErrIdempotencyReuse
		}
		content := sha256.Sum256(data)
		if e != nil || stored.ContentSHA256 != hex.EncodeToString(content[:]) || !strings.HasSuffix(stored.SecretRef, "#"+key) || stored.SecretUID == "" || stored.SecretResourceVersion == "" {
			return nil, errs.ErrUnavailable
		}
		return &entity.IntegrationCredentialRevision{Ref: key, Revision: 1, SecretRef: stored.SecretRef, SecretUID: stored.SecretUID, SecretResourceVersion: stored.SecretResourceVersion, ContentSHA256: stored.ContentSHA256}, nil
	}
	if in.Signing, err = store("signature", sign); err != nil {
		return command.Result{}, err
	}
	if len(bearer) > 0 {
		if in.Bearer, err = store("authorization", bearer); err != nil {
			return command.Result{}, err
		}
	}
	return s.executeResolved(ctx, command.Command{Principal: p, Kind: k, Mutation: m, Payload: in})
}

// automationIntentCredential keeps stable content identity across unrelated writes to the shared Secret.
// automationIntentCredential сохраняет идентичность содержимого при посторонних изменениях общего Secret.
func automationIntentCredential(v *entity.IntegrationCredentialRevision) *entity.IntegrationCredentialRevision {
	if v == nil {
		return nil
	}
	return &entity.IntegrationCredentialRevision{Ref: v.Ref, ContentSHA256: v.ContentSHA256}
}
