package platform

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/sshcompose"
	repo "github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/repository/platform"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/value"
)

// configureApplicationProfile supplies synthetic policy pins only in the isolated workflow fixture.
// configureApplicationProfile задаёт синтетические параметры политики только в изолированной проверке процесса.
func (f *sshComposeComponentFixture) configureApplicationProfile() {
	f.application = true
	c := &f.repository.roleImages
	c.ApplicationBuilderImage = "registry.invalid/go@sha256:" + strings.Repeat("a", 64)
	c.ApplicationStagingRepository, c.ApplicationPromotedRepository = "registry.invalid/staging", "registry.invalid/application"
	c.PolicySHA256, c.PolicyRevision, c.ApplicationSignerSHA256 = strings.Repeat("b", 64), 1, strings.Repeat("c", 64)
	c.LeaseSigningKey = bytes.Repeat([]byte{7}, 32)
	c.BuildLeaseDuration, c.AdmissionClaimTTL, c.PromotionClaimTTL = time.Minute, time.Minute, time.Minute
}

// applicationBinding forwards only lease fields from a real integration claim.
// applicationBinding передаёт только поля аренды из настоящего захвата интеграции.
func applicationBinding(claim map[string]any) repo.SSHComposeLeaseBinding {
	return repo.SSHComposeLeaseBinding{WorkloadInstance: "ssh-workflow-fixture", InvocationRef: stringMap(claim, "invocationRef"), LeaseRef: stringMap(claim, "leaseRef"), Fence: stringMap(claim, "fence"), Generation: runtimeRevisionMapInt64(claim, "generation")}
}

// completeApplicationInvocation projects the same redacted receipt as the external gateway.
// completeApplicationInvocation выдаёт ту же безопасную квитанцию, что и внешний шлюз.
func (f *sshComposeComponentFixture) completeApplicationInvocation(t *testing.T, gateway value.Principal, claim map[string]any, r entity.ApplicationReleaseReceipt) {
	t.Helper()
	out := sshcompose.ApplicationSummary{ReleaseRef: r.Ref, State: r.State, TargetRef: r.TargetRef, MergedSHA: r.MergedSHA, TreeSHA: r.TreeSHA, BundleSHA256: r.SourceSHA256, RecipeSHA256: r.RecipeSHA256, ImageDigest: r.ManifestDigest, AdmissionSHA256: r.AdmissionSHA256}
	completeSSHFixtureInvocation(t, f, gateway, claim, string(asJSON(out)), "application:"+r.Ref, false)
}

// exerciseApplicationRead proves that a status lease cannot authorize a registry stream.
// exerciseApplicationRead проверяет, что аренда чтения состояния не разрешает поток реестра.
func (f *sshComposeComponentFixture) exerciseApplicationRead(t *testing.T, gateway value.Principal, claim map[string]any, expected entity.ApplicationReleaseReceipt, deploy bool) {
	t.Helper()
	p := f.principal(t, "integration-gateway", "platform.application-releases.receipt.read")
	r, err := f.service.ReadApplicationRelease(f.ctx, p, applicationBinding(claim))
	if err != nil || r.Ref != expected.Ref || r.State != "READY" || deploy != r.TransferExpiresAt.After(time.Now()) {
		t.Fatalf("invalid release read: %v", err)
	}
	if !deploy {
		f.completeApplicationInvocation(t, gateway, claim, r)
	}
}

// exerciseApplicationStages uses real owner commands and modeled external receipts in a disposable database.
// exerciseApplicationStages выполняет штатные команды владельца с модельными внешними квитанциями во временной БД.
func (f *sshComposeComponentFixture) exerciseApplicationStages(t *testing.T, gateway value.Principal, claim map[string]any, target sshcompose.Target, sha string, recoverReceipt bool, next func() map[string]any) entity.ApplicationReleaseReceipt {
	t.Helper()
	b := applicationBinding(claim)
	files := []sshcompose.File{}
	for name, content := range map[string]string{"go.mod": "module example.local/server\n", "main.go": "package main\nfunc main(){}\n", "kodex-deploy.json": `{"containerPort":8080,"healthPath":"/health"}`} {
		raw := []byte(content)
		files = append(files, sshcompose.File{Path: name, Mode: "100644", BlobSHA: sshcompose.GitObjectID("blob", raw), Content: base64.StdEncoding.EncodeToString(raw)})
	}
	bundle := sshcompose.Bundle{Version: sshcompose.ApplicationProtocol, Repository: target.Repository, MergedSHA: sha, TreeSHA: sshcompose.TreeID(files), Files: sshcompose.SortedFiles(files)}
	source, _, err := bundle.ApplicationSource()
	if err != nil {
		t.Fatal(err)
	}
	register := f.principal(t, "integration-gateway", "platform.application-releases.source.register")
	r, err := f.service.RegisterApplicationSource(f.ctx, register, b, b.InvocationRef, source)
	if err != nil || r.State != "BUILD_PENDING" {
		t.Fatalf("register application source: %v", err)
	}
	retry, err := f.service.RegisterApplicationSource(f.ctx, register, b, b.InvocationRef, source)
	if err != nil || retry != r {
		t.Fatal("registration replay changed the intent")
	}
	if recoverReceipt {
		completeSSHFixtureInvocation(t, f, gateway, claim, "", "", true)
		claim = next()
		recovered := applicationBinding(claim)
		if stringMap(claim, "workMode") != "RECOVER_READ_ONLY" || recovered.Generation <= b.Generation || recovered.InvocationRef != b.InvocationRef {
			t.Fatal("application write replayed")
		}
		if _, err = f.service.RegisterApplicationSource(f.ctx, register, recovered, b.InvocationRef, source); err == nil {
			t.Fatal("recovery permitted registration")
		}
		reader := f.principal(t, "integration-gateway", "platform.application-releases.receipt.read")
		retry, err = f.service.ReadApplicationRelease(f.ctx, reader, recovered)
		if err != nil || retry != r {
			t.Fatalf("durable application readback failed: %v", err)
		}
	}
	f.completeApplicationInvocation(t, gateway, claim, r)
	for _, phase := range []struct {
		stage value.ApplicationStage
		name  string
	}{{value.ApplicationBuild, "build"}, {value.ApplicationAdmission, "admission"}, {value.ApplicationPromotion, "promotion"}} {
		principal := func(action string) value.Principal {
			return f.principal(t, string(phase.stage), "platform.application-releases."+phase.name+"."+action)
		}
		controller := f.principal(t, "image-admission-controller", "platform.role-images.supply-work.get")
		controller, err = f.repository.ResolvePrincipal(f.ctx, controller)
		if err != nil {
			t.Fatalf("resolve image admission controller: %v", err)
		}
		hint, err := f.repository.GetSupplyWorkAvailability(f.ctx, controller)
		if err != nil || hint.AdmissionAvailable != (phase.stage == value.ApplicationAdmission) || hint.PromotionAvailable != (phase.stage == value.ApplicationPromotion) {
			t.Fatalf("unexpected application controller hint for %s: %v", phase.name, err)
		}
		instance := "application-worker"
		w, err := f.service.ClaimApplicationStage(f.ctx, principal("claim"), phase.stage, instance, "claim-"+phase.name)
		if err != nil || w == nil || w.Receipt.Ref != b.InvocationRef || (len(w.Source) > 0) != (phase.stage == value.ApplicationBuild) {
			t.Fatalf("claim %s: %v", phase.name, err)
		}
		a := w.Attempt
		result := value.ApplicationResult{Key: "complete-" + phase.name, Outcome: "SUCCEEDED", ManifestDigest: "sha256:" + strings.Repeat("a", 64), ProvenanceSHA256: strings.Repeat("d", 64)}
		if phase.stage == value.ApplicationPromotion {
			result.PromotedReference = w.DestinationRepository + "@" + result.ManifestDigest
			result.PromotionReadbackSHA256 = strings.Repeat("9", 64)
			a, err = f.service.AuthorizeApplicationPromotion(f.ctx, principal("authorize"), a, "authorize-promotion", result.ManifestDigest)
		} else {
			a, err = f.service.RenewApplicationStage(f.ctx, principal("renew"), phase.stage, a)
		}
		if err != nil {
			t.Fatalf("advance %s: %v", phase.name, err)
		}
		if phase.stage == value.ApplicationAdmission {
			result.SBOMSHA256, result.VulnerabilitySHA256, result.SignatureSHA256 = strings.Repeat("4", 64), strings.Repeat("5", 64), strings.Repeat("6", 64)
			result.AdmissionManifestDigest = "sha256:" + strings.Repeat("7", 64)
			result.SignatureIdentity, result.PolicyRevision, result.PolicySHA256 = f.repository.roleImages.ApplicationSignerSHA256, w.PolicyRevision, w.PolicySHA256
			statement := sshcompose.ApplicationAdmission{ReleaseRef: r.Ref, InputSHA256: r.InputSHA256, ManifestDigest: result.ManifestDigest, Platform: r.Platform, PolicyRevision: w.PolicyRevision, PolicySHA256: w.PolicySHA256, SignatureIdentity: result.SignatureIdentity, ProvenanceSHA256: result.ProvenanceSHA256, SBOMSHA256: result.SBOMSHA256, VulnerabilitySHA256: result.VulnerabilitySHA256, Verdict: result.Outcome}
			result.SignedReceipt, err = statement.Canonical()
			if err != nil {
				t.Fatal(err)
			}
			result.AdmissionSHA256 = sshcompose.Digest(result.SignedReceipt)
		}
		if _, err = f.service.CompleteApplicationStage(f.ctx, principal("complete"), phase.stage, w.Attempt, result); err == nil {
			t.Fatal("obsolete attempt accepted")
		}
		r, err = f.service.CompleteApplicationStage(f.ctx, principal("complete"), phase.stage, a, result)
		if err != nil {
			t.Fatalf("complete %s: %v", phase.name, err)
		}
	}
	return r
}
