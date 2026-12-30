package platform

import (
	"context"
	"regexp"
	"strings"

	"github.com/codex-k8s/kodex/libs/go/sshcompose"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	repo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// applicationID bounds opaque operation keys without accepting paths or control characters.
// applicationID ограничивает ключи операций и исключает пути и управляющие символы.
var applicationID = regexp.MustCompile(`^[A-Za-z0-9._:-]{8,128}$`)

// applicationDigest accepts only an OCI content digest with an explicit SHA-256 algorithm.
// applicationDigest принимает только адрес содержимого OCI с явным алгоритмом SHA-256.
var applicationDigest = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// applicationOwner resolves the exact method and authenticated producer before any domain lookup.
// applicationOwner проверяет точный метод и удостоверенного исполнителя до обращения к данным.
func (s *Service) applicationOwner(ctx context.Context, p value.Principal, worker, operation string) (repo.ApplicationReleaseRepository, value.Principal, error) {
	p, err := s.principal(ctx, p)
	if err != nil {
		return nil, p, err
	}
	if worker == "" || p.CallerWorkload != worker || p.Permission != "platform.application-releases."+operation || p.ProjectRef != "" {
		return nil, p, errs.ErrForbidden
	}
	owner, ok := s.repository.(repo.ApplicationReleaseRepository)
	if !ok {
		return nil, p, errs.ErrUnavailable
	}
	return owner, p, nil
}

// RegisterApplicationSource requires a fenced integration invocation with an exact tree, never a connection probe.
// RegisterApplicationSource требует аренду вызова с точным деревом и исключает проверку подключения.
func (s *Service) RegisterApplicationSource(ctx context.Context, p value.Principal, b repo.SSHComposeLeaseBinding, key string, source []byte) (entity.ApplicationReleaseReceipt, error) {
	owner, p, err := s.applicationOwner(ctx, p, "integration-gateway", "source.register")
	if err != nil {
		return entity.ApplicationReleaseReceipt{}, err
	}
	if !validSSHComposeLeaseBinding(b) || b.InvocationRef == "" || !applicationID.MatchString(key) || len(source) == 0 || len(source) > sshcompose.MaximumBundleBytes {
		return entity.ApplicationReleaseReceipt{}, errs.ErrInvalid
	}
	return owner.RegisterApplicationSource(ctx, p, b, key, source)
}

// ReadApplicationRelease derives the selected application and disclosure limits from an invocation.
// ReadApplicationRelease выводит выбранное приложение и границы выдачи данных из вызова.
func (s *Service) ReadApplicationRelease(ctx context.Context, p value.Principal, b repo.SSHComposeLeaseBinding) (entity.ApplicationReleaseReceipt, error) {
	owner, p, err := s.applicationOwner(ctx, p, "integration-gateway", "receipt.read")
	if err != nil {
		return entity.ApplicationReleaseReceipt{}, err
	}
	if !validSSHComposeLeaseBinding(b) || b.InvocationRef == "" {
		return entity.ApplicationReleaseReceipt{}, errs.ErrInvalid
	}
	return owner.ReadApplicationRelease(ctx, p, b)
}

// applicationOperation selects only concrete worker methods. An unknown phase never inherits builder access.
// applicationOperation выбирает только конкретные методы исполнителя. Неизвестный этап не наследует доступ к сборке.
func applicationOperation(stage value.ApplicationStage, action string) string {
	switch stage {
	case value.ApplicationBuild:
		return "build." + action
	case value.ApplicationAdmission:
		return "admission." + action
	case value.ApplicationPromotion:
		return "promotion." + action
	default:
		return ""
	}
}

// validApplicationInstance bounds the worker instance before binding it to an attempt.
// validApplicationInstance ограничивает идентификатор исполнителя перед привязкой к попытке.
func validApplicationInstance(instance string) bool {
	return validatePlatformClaimBatch(instance, 1) == nil && len(instance) <= 253 && strings.TrimSpace(instance) == instance && !strings.ContainsAny(instance, "\r\n\x00")
}

// validApplicationAttempt checks only shape. The owner locks and compares the authoritative lease.
// validApplicationAttempt проверяет только форму. Владелец блокирует и сверяет действующую аренду.
func validApplicationAttempt(a value.ApplicationAttempt) bool {
	return validApplicationInstance(a.Instance) && a.Version > 0 && a.Attempt > 0 && a.Generation > 0 && !a.ExpiresAt.IsZero() &&
		applicationID.MatchString(a.ReleaseRef) && applicationID.MatchString(a.LeaseRef) && applicationID.MatchString(a.Fence) &&
		applicationDigest.MatchString("sha256:"+a.InputSHA256)
}

// ClaimApplicationStage selects a single stage fixed by the method, without a caller-chosen release.
// ClaimApplicationStage выбирает один этап по методу без назначаемой исполнителем ссылки на выпуск.
func (s *Service) ClaimApplicationStage(ctx context.Context, p value.Principal, stage value.ApplicationStage, instance, requestID string) (*entity.ApplicationWork, error) {
	operation := applicationOperation(stage, "claim")
	if operation == "" || !validApplicationInstance(instance) || !applicationID.MatchString(requestID) {
		return nil, errs.ErrInvalid
	}
	owner, p, err := s.applicationOwner(ctx, p, string(stage), operation)
	if err != nil {
		return nil, err
	}
	return owner.ClaimApplicationStage(ctx, p, stage, instance, requestID)
}

// RenewApplicationStage cannot renew or transform a one-use publication permission.
// RenewApplicationStage исключает продление или преобразование одноразового разрешения публикации.
func (s *Service) RenewApplicationStage(ctx context.Context, p value.Principal, stage value.ApplicationStage, a value.ApplicationAttempt) (value.ApplicationAttempt, error) {
	if !validApplicationAttempt(a) || (stage != value.ApplicationBuild && stage != value.ApplicationAdmission) {
		return value.ApplicationAttempt{}, errs.ErrInvalid
	}
	owner, p, err := s.applicationOwner(ctx, p, string(stage), applicationOperation(stage, "renew"))
	if err != nil {
		return value.ApplicationAttempt{}, err
	}
	return owner.RenewApplicationStage(ctx, p, stage, a)
}

// AuthorizeApplicationPromotion exchanges the read lease for an exact admitted digest permission.
// AuthorizeApplicationPromotion заменяет аренду чтения разрешением на точный допущенный образ.
func (s *Service) AuthorizeApplicationPromotion(ctx context.Context, p value.Principal, a value.ApplicationAttempt, key, manifest string) (value.ApplicationAttempt, error) {
	owner, p, err := s.applicationOwner(ctx, p, string(value.ApplicationPromotion), "promotion.authorize")
	if err != nil {
		return value.ApplicationAttempt{}, err
	}
	if !validApplicationAttempt(a) || !applicationID.MatchString(key) || !applicationDigest.MatchString(manifest) {
		return value.ApplicationAttempt{}, errs.ErrInvalid
	}
	return owner.AuthorizeApplicationPromotion(ctx, p, a, key, manifest)
}

// CompleteApplicationStage excludes free-form diagnostics and distinguishes unresolved external writes.
// CompleteApplicationStage исключает свободный текст диагностики и выделяет неопределённые внешние записи.
func (s *Service) CompleteApplicationStage(ctx context.Context, p value.Principal, stage value.ApplicationStage, a value.ApplicationAttempt, r value.ApplicationResult) (entity.ApplicationReleaseReceipt, error) {
	operation := applicationOperation(stage, "complete")
	if operation == "" || !validApplicationAttempt(a) || !applicationID.MatchString(r.Key) || len(r.SignedReceipt) > 65536 {
		return entity.ApplicationReleaseReceipt{}, errs.ErrInvalid
	}
	switch r.Outcome {
	case "SUCCEEDED":
		if r.Code != "" || !applicationDigest.MatchString(r.ManifestDigest) {
			return entity.ApplicationReleaseReceipt{}, errs.ErrInvalid
		}
	case "REJECTED":
		if stage != value.ApplicationAdmission || r.Code != "POLICY_REJECTED" {
			return entity.ApplicationReleaseReceipt{}, errs.ErrInvalid
		}
	case "FAILED":
		if r.Code != "INPUT_REJECTED" && r.Code != "EXECUTION_FAILED" {
			return entity.ApplicationReleaseReceipt{}, errs.ErrInvalid
		}
	case "UNKNOWN":
		if r.Code != "OUTCOME_UNKNOWN" {
			return entity.ApplicationReleaseReceipt{}, errs.ErrInvalid
		}
	default:
		return entity.ApplicationReleaseReceipt{}, errs.ErrInvalid
	}
	owner, p, err := s.applicationOwner(ctx, p, string(stage), operation)
	if err != nil {
		return entity.ApplicationReleaseReceipt{}, err
	}
	return owner.CompleteApplicationStage(ctx, p, stage, a, r)
}
