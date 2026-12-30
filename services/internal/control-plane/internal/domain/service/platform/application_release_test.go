package platform

import (
	"context"
	"errors"
	"testing"

	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	repo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// applicationTestOwner records which stage reached the repository after transport authority resolution.
// applicationTestOwner фиксирует этапы, допущенные к хранилищу после проверки полномочий.
type applicationTestOwner struct {
	repo.Repository
	repo.ApplicationReleaseRepository
	claims []value.ApplicationStage
}

// ResolvePrincipal preserves authenticated test fields for the exact method comparison.
// ResolvePrincipal сохраняет проверенные тестовые поля для сравнения точного метода.
func (owner *applicationTestOwner) ResolvePrincipal(_ context.Context, p value.Principal) (value.Principal, error) {
	return p, nil
}

// ClaimApplicationStage records accepted claims without granting any external access.
// ClaimApplicationStage фиксирует допущенные запросы без выдачи внешнего доступа.
func (owner *applicationTestOwner) ClaimApplicationStage(_ context.Context, _ value.Principal, stage value.ApplicationStage, _, _ string) (*entity.ApplicationWork, error) {
	owner.claims = append(owner.claims, stage)
	return nil, nil
}

// TestApplicationReleaseAuthority checks the caller and permission independently for all three workers.
// TestApplicationReleaseAuthority проверяет вызывающего и право по отдельности для каждого из трёх исполнителей.
func TestApplicationReleaseAuthority(t *testing.T) {
	for _, stage := range []value.ApplicationStage{value.ApplicationBuild, value.ApplicationAdmission, value.ApplicationPromotion} {
		owner := new(applicationTestOwner)
		service := Service{repository: owner}
		p := value.Principal{ActorID: "fixture_actor", AuthorityTenant: "fixture_tenant", Permission: "platform.application-releases." + applicationOperation(stage, "claim"),
			CorrelationRef: "fixture_correlation", CallerWorkload: string(stage), CredentialRevision: 1}
		if _, err := service.ClaimApplicationStage(t.Context(), p, stage, "fixture-worker", "fixture-request"); err != nil {
			t.Fatal("valid worker rejected", err)
		}
		wrongCaller, wrongMethod, wrongScope := p, p, p
		wrongCaller.CallerWorkload = "integration-gateway"
		wrongMethod.Permission = "platform.application-releases." + applicationOperation(stage, "complete")
		wrongScope.ProjectRef = "fixture_project"
		for _, invalid := range []value.Principal{wrongCaller, wrongMethod, wrongScope} {
			if _, err := service.ClaimApplicationStage(t.Context(), invalid, stage, "fixture-worker", "fixture-request"); !errors.Is(err, errs.ErrForbidden) {
				t.Fatal("unexpected permission result", err)
			}
		}
		if len(owner.claims) != 1 || owner.claims[0] != stage {
			t.Fatal("stage crossed caller boundary")
		}
	}
}
