package platform

import (
	"context"

	"github.com/codex-k8s/kodex/libs/go/sshcompose"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	repo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/jackc/pgx/v5"
)

// allowsApplicationOperation keeps uninstalled operations out of both grant admission and invocation.
// allowsApplicationOperation закрывает ненастроенные операции при выдаче полномочий и при вызове.
func (repository *Repository) allowsApplicationOperation(operation string, configuration map[string]string) bool {
	application := configuration["runtime_image"] == sshcompose.ApplicationTarget
	switch operation {
	case "application.build", "application.status":
		return application && repository.applicationProfile()
	case "ssh.compose.deploy":
		return !application || repository.applicationProfile()
	default:
		return true
	}
}

// applicationSummary withholds unadmitted image references even from a successful read of a pending release.
// applicationSummary скрывает неподтверждённый образ даже при успешном чтении незавершённого выпуска.
func (row applicationRow) applicationSummary() sshcompose.ApplicationSummary {
	s := sshcompose.ApplicationSummary{ReleaseRef: row.ref, State: row.state, TargetRef: row.input.TargetRef, MergedSHA: row.input.MergedSHA, TreeSHA: row.input.TreeSHA,
		BundleSHA256: row.input.SourceSHA256, RecipeSHA256: row.input.RecipeSHA256}
	if row.state == "READY" {
		s.ImageDigest, s.AdmissionSHA256 = row.evidence.ManifestDigest, row.evidence.AdmissionSHA256
	}
	return s
}

// pinApplicationRelease reopens the original build under its own authority before trusting a status receipt.
// pinApplicationRelease повторно проверяет полномочия исходной сборки до принятия квитанции о состоянии.
func (repository *Repository) pinApplicationRelease(ctx context.Context, tx pgx.Tx, current scope, projectID, connectionID, operation, ref, digest string, summary []byte, predecessor sshcompose.Snapshot, snapshot *sshcompose.Snapshot) error {
	var proof sshcompose.ApplicationSummary
	if sshcompose.Digest(summary) != digest || sshcompose.Decode(summary, &proof, 16384) != nil || proof.ReleaseRef == "" || predecessor.RootRunRef != snapshot.RootRunRef || predecessor.Version != sshcompose.ApplicationProtocol {
		return errs.ErrForbidden
	}
	if operation == "application.status" && (proof.ReleaseRef != ref || proof.State != "BUILD_PENDING") || operation == "ssh.compose.deploy" && (proof.ReleaseRef != predecessor.ApplicationReleaseRef || proof.State != "READY") {
		return errs.ErrForbidden
	}
	build, err := repository.lockApplication(ctx, tx, current, applicationSelection{ref: proof.ReleaseRef})
	if err != nil {
		return err
	}
	if build.projectID != projectID || build.connectionID != connectionID || build.snapshot.RootRunRef != snapshot.RootRunRef || build.snapshot.MergeInvocationRef != snapshot.MergeInvocationRef ||
		build.snapshot.Target != snapshot.Target || build.snapshot.SSHSecret != snapshot.SSHSecret || build.snapshot.MergedSHA != snapshot.MergedSHA || build.input.MergedSHA != snapshot.MergedSHA {
		return errs.ErrForbidden
	}
	expected := build.applicationSummary()
	if operation == "application.status" {
		expected.State, expected.AdmissionSHA256, expected.ImageDigest = "BUILD_PENDING", "", ""
	}
	if expected != proof {
		return errs.ErrForbidden
	}
	snapshot.ApplicationReleaseRef, snapshot.TreeSHA, snapshot.BundleSHA256 = proof.ReleaseRef, proof.TreeSHA, proof.BundleSHA256
	if operation == "ssh.compose.deploy" {
		snapshot.InspectInvocationRef = ref
		snapshot.Application = &sshcompose.ApplicationDeployment{Service: build.input.Service, ManifestDigest: proof.ImageDigest, AdmissionSHA256: proof.AdmissionSHA256, InputSHA256: build.input.InputSHA256}
		if snapshot.Application.Validate() != nil || build.evidence.PromotedReference != build.input.PromotedRepository+"@"+proof.ImageDigest || !exactSHA256(build.evidence.PromotionReadbackSHA256) || sshcompose.Digest(build.evidence.SignedReceipt) != proof.AdmissionSHA256 {
			return errs.ErrForbidden
		}
	}
	return nil
}

// validateApplicationCompletion requires an exact owner read for a successful worker projection.
// validateApplicationCompletion требует точного чтения владельца для успешного результата исполнителя.
func (repository *Repository) validateApplicationCompletion(ctx context.Context, tx pgx.Tx, current scope, binding repo.SSHComposeLeaseBinding, summary []byte, provider string) error {
	row, err := repository.lockApplication(ctx, tx, current, applicationSelection{binding: binding, ref: binding.InvocationRef})
	if err != nil {
		return err
	}
	if row.operation == "application.status" {
		row, err = repository.lockApplication(ctx, tx, current, applicationSelection{ref: row.snapshot.ApplicationReleaseRef})
		if err != nil {
			return err
		}
	}
	var observed sshcompose.ApplicationSummary
	if row.operation != "application.build" || row.state == "" || sshcompose.Decode(summary, &observed, 16384) != nil || observed != row.applicationSummary() || provider != "application:"+row.ref {
		return errs.ErrForbidden
	}
	return nil
}
