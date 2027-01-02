package platform

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/sshcompose"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// fixtureApplicationAdmission constructs deterministic private test evidence without registry access.
// fixtureApplicationAdmission создаёт воспроизводимое заключение без доступа к реестру.
func fixtureApplicationAdmission(t *testing.T) (*Repository, applicationRow, value.ApplicationResult) {
	t.Helper()
	digest := func(c string) string { return strings.Repeat(c, 64) }
	repository := &Repository{roleImages: RoleImageConfig{ApplicationSignerSHA256: digest("1"), ApplicationPromotedRepository: "registry.test/applications", LeaseSigningKey: bytes.Repeat([]byte{7}, 32)}}
	row := applicationRow{ref: "inv_release", state: "ADMITTING", now: time.Unix(1000, 0), version: 3, generation: 2,
		snapshot: sshcompose.Snapshot{OriginGeneration: 1}, input: sshcompose.ApplicationInput{Platform: sshcompose.ApplicationPlatform,
			InputSHA256: digest("a"), PolicySHA256: digest("b"), PolicyVersion: 1}, evidence: applicationEvidence{ManifestDigest: "sha256:" + digest("c"), ProvenanceSHA256: digest("d")}}
	statement := sshcompose.ApplicationAdmission{ReleaseRef: row.ref, InputSHA256: row.input.InputSHA256, ManifestDigest: row.evidence.ManifestDigest, Platform: row.input.Platform,
		ProvenanceSHA256: row.evidence.ProvenanceSHA256, SBOMSHA256: digest("e"), VulnerabilitySHA256: digest("f"), PolicyRevision: 1, PolicySHA256: row.input.PolicySHA256, SignatureIdentity: repository.roleImages.ApplicationSignerSHA256, Verdict: "SUCCEEDED"}
	raw, err := statement.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	return repository, row, value.ApplicationResult{Outcome: statement.Verdict, ManifestDigest: statement.ManifestDigest, ProvenanceSHA256: statement.ProvenanceSHA256,
		SBOMSHA256: statement.SBOMSHA256, VulnerabilitySHA256: statement.VulnerabilitySHA256, PolicySHA256: statement.PolicySHA256, PolicyRevision: statement.PolicyRevision,
		SignatureIdentity: statement.SignatureIdentity, SignatureSHA256: digest("2"), SignedReceipt: raw, AdmissionSHA256: sshcompose.Digest(raw), AdmissionManifestDigest: "sha256:" + digest("3")}
}

// TestApplicationReleaseAdmissionBindsEvidence rejects any replacement of pins, policy or signed bytes.
// TestApplicationReleaseAdmissionBindsEvidence отвергает подмену параметров, политики или подписанных байтов.
func TestApplicationReleaseAdmissionBindsEvidence(t *testing.T) {
	repository, row, valid := fixtureApplicationAdmission(t)
	for _, mutate := range []func(*value.ApplicationResult){
		func(r *value.ApplicationResult) { r.ManifestDigest = r.AdmissionManifestDigest },
		func(r *value.ApplicationResult) { r.PolicyRevision++ },
		func(r *value.ApplicationResult) { r.SignatureIdentity = r.PolicySHA256 },
		func(r *value.ApplicationResult) { r.SBOMSHA256 = r.SignatureSHA256 },
		func(r *value.ApplicationResult) { r.ProvenanceSHA256 = r.SBOMSHA256 },
		func(r *value.ApplicationResult) { r.VulnerabilitySHA256 = r.SBOMSHA256 },
		func(r *value.ApplicationResult) {
			r.SignedReceipt = append(bytes.Clone(r.SignedReceipt), ' ')
			r.AdmissionSHA256 = sshcompose.Digest(r.SignedReceipt)
		},
		func(r *value.ApplicationResult) { r.Outcome = "REJECTED" },
	} {
		r, candidate := valid, row
		mutate(&r)
		if !errors.Is(repository.applicationOutcome(&candidate, value.ApplicationAdmission, r), errs.ErrForbidden) {
			t.Fatal("altered admission accepted")
		}
	}
	if err := repository.applicationOutcome(&row, value.ApplicationAdmission, valid); err != nil || row.state != "PROMOTION_PENDING" {
		t.Fatal("valid admission failed", err)
	}
	promotion := value.ApplicationResult{Outcome: "SUCCEEDED", PromotedReference: "registry.test/applications@" + valid.ManifestDigest, ManifestDigest: valid.ManifestDigest, PromotionReadbackSHA256: valid.AdmissionSHA256}
	row.state = "PROMOTING"
	if err := repository.applicationOutcome(&row, value.ApplicationPromotion, promotion); err == nil {
		t.Fatal("promotion bypassed authorization")
	}
	row.state = "AUTHORIZED"
	failed := row
	if err := repository.applicationOutcome(&failed, value.ApplicationPromotion, value.ApplicationResult{Outcome: "FAILED"}); err != nil || failed.state != "UNKNOWN" {
		t.Fatal("uncertain promotion reopened")
	}
	if err := repository.applicationOutcome(&row, value.ApplicationPromotion, promotion); err != nil || row.state != "READY" {
		t.Fatal("valid promotion failed", err)
	}
}

// TestApplicationReleaseFence rejects mismatched identity, expiry and stale write authority.
// TestApplicationReleaseFence проверяет отказ для иной личности, просроченной и устаревшей аренды.
func TestApplicationReleaseFence(t *testing.T) {
	repository, row, _ := fixtureApplicationAdmission(t)
	if err := repository.issueApplicationGrant(&row, value.ApplicationAdmission, "worker-instance", "request", "ADMITTING", time.Minute); err != nil {
		t.Fatal(err)
	}
	valid, err := repository.applicationAttempt(row)
	if err != nil || !repository.matchesApplicationGrant(row, value.ApplicationAdmission, valid) {
		t.Fatal("active lease rejected", err)
	}
	for _, mutate := range []func(*value.ApplicationAttempt){
		func(a *value.ApplicationAttempt) { a.Instance = "another-instance" }, func(a *value.ApplicationAttempt) { a.Version++ },
		func(a *value.ApplicationAttempt) { a.Generation++ }, func(a *value.ApplicationAttempt) { a.LeaseRef = "another-lease" },
		func(a *value.ApplicationAttempt) { a.Fence = "another-fence" }, func(a *value.ApplicationAttempt) { a.ExpiresAt = a.ExpiresAt.Add(time.Second) },
		func(a *value.ApplicationAttempt) { a.InputSHA256 = "another-source" }, func(a *value.ApplicationAttempt) { a.Attempt++ },
	} {
		changed := valid
		mutate(&changed)
		if repository.matchesApplicationGrant(row, value.ApplicationAdmission, changed) {
			t.Fatal("altered lease accepted")
		}
	}
	row.now = valid.ExpiresAt
	if repository.matchesApplicationGrant(row, value.ApplicationAdmission, valid) {
		t.Fatal("expired grant accepted")
	}
}

// TestApplicationGrantNeedsInstalledProfile blocks grants to uninstalled application builds and deployments, retaining SSHv1 operations.
// TestApplicationGrantNeedsInstalledProfile закрывает выдачу прав на сборку и выкладку без профиля и сохраняет операции SSHv1.
func TestApplicationGrantNeedsInstalledProfile(t *testing.T) {
	repository := &Repository{}
	for _, op := range []string{"application.build", "application.status", "ssh.compose.deploy"} {
		if repository.allowsApplicationOperation(op, map[string]string{"runtime_image": "APPLICATION"}) {
			t.Errorf("operation %s allowed before installation", op)
		}
	}
	if !repository.allowsApplicationOperation("ssh.compose.deploy", map[string]string{"runtime_image": "legacy"}) {
		t.Error("fixed runtime deployment lost")
	}
}
