package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	cp "github.com/codex-k8s/kodex/libs/go/controlplaneapi/gen/controlplane/v1"
	sc "github.com/codex-k8s/kodex/libs/go/sshcompose"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// TestApplicationBridgePins protects the closed profile, retention fence and private evidence reads.
// TestApplicationBridgePins проверяет закрытый профиль, сохранённый захват и чтение закрытых доказательств.
func TestApplicationBridgePins(t *testing.T) {
	dir := t.TempDir()
	pin := strings.Repeat("a", 64)
	receipt := &cp.ApplicationReleaseReceipt{ReleaseRef: "inv_fixture_1942", InputSha256: pin, ManifestDigest: "sha256:" + pin, ProvenanceSha256: pin, Platform: sc.ApplicationPlatform}
	attempt := &cp.ApplicationReleaseAttempt{ReleaseRef: receipt.ReleaseRef, InputSha256: pin, WorkloadInstance: "fixture-1942", Lease: &cp.WorkLease{Fence: "fixture", Generation: 1, ExpiresAt: timestamppb.New(time.Now().Add(time.Minute))}}
	work := &cp.ApplicationReleaseWork{Receipt: receipt, Attempt: attempt, PolicyRevision: 1, PolicySha256: pin, StagingReference: "kodex-image-registry-push.kodex-system.svc.cluster.local:5001/staging/applications@" + receipt.ManifestDigest}
	claim := applicationClaim{Profile: "APPLICATION", RunID: attempt.WorkloadInstance, Work: work}
	path := filepath.Join(dir, "claim.json")
	if claim.validate(claim.RunID) != nil || claim.validate("other") == nil || writeExclusiveState(path, claim) != nil || writeExclusiveState(path, claim) != nil {
		t.Fatal("valid owner retry rejected")
	}
	attempt.Lease.Generation++
	if writeExclusiveState(path, claim) == nil {
		t.Fatal("retained claim replaced")
	}
	attempt.Lease.ExpiresAt = timestamppb.New(time.Now().Add(-time.Minute))
	if claim.validate(claim.RunID) == nil {
		t.Fatal("expired claim accepted")
	}
	statement := sc.ApplicationAdmission{ReleaseRef: receipt.ReleaseRef, InputSHA256: pin, ManifestDigest: receipt.ManifestDigest, Platform: receipt.Platform, ProvenanceSHA256: pin, SBOMSHA256: pin, VulnerabilitySHA256: pin, PolicyRevision: 1, PolicySHA256: pin, SignatureIdentity: pin, Verdict: "SUCCEEDED"}
	raw, err := statement.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	sig, manifest := []byte("synthetic signature"), []byte("synthetic evidence")
	for name, data := range map[string][]byte{"application.json": raw, "application.sigstore.json": sig, "application.evidence.json": manifest} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := readApplicationAdmission(work, dir)
	if err != nil || result.GetSignatureSha256() != sc.Digest(sig) || result.GetAdmissionSha256() != sc.Digest(raw) || result.GetAdmissionManifestDigest() != "sha256:"+sc.Digest(manifest) {
		t.Fatal("claim evidence binding missing")
	}
	work.PolicyRevision++
	if _, err := readApplicationAdmission(work, dir); err == nil {
		t.Fatal("other policy accepted")
	}
	work.PolicyRevision--
	if err := os.Chmod(filepath.Join(dir, "application.sigstore.json"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := readApplicationAdmission(work, dir); err == nil {
		t.Fatal("public evidence file accepted")
	}
}
