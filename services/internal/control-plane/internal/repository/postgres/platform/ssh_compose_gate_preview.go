package platform

import (
	"context"
	_ "embed"

	"github.com/codex-k8s/kodex/libs/go/sshcompose"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// querySSHComposeGatePreview reads only safe immutable release coordinates after gate eligibility.
// querySSHComposeGatePreview читает только безопасные immutable координаты после eligibility Gate.
//
//go:embed sql/ssh_compose__gate_preview.sql
var querySSHComposeGatePreview string

// projectSSHComposeGatePreview exposes the owner snapshot without secret or private execution pins.
// projectSSHComposeGatePreview показывает owner snapshot без secret и private execution pins.
func (repository *Repository) projectSSHComposeGatePreview(ctx context.Context, runner queryRunner, current scope, gateRef string, intent *entity.IntegrationIntent) error {
	var targetRef, sha, tree, bundle, image, manifest, admission string
	if err := runner.QueryRow(ctx, querySSHComposeGatePreview, pgx.StrictNamedArgs{"organization_id": current.organizationID, "gate_ref": gateRef, "operation": intent.Operation}).Scan(&targetRef, &sha, &tree, &bundle, &image, &manifest, &admission); err != nil {
		return errs.ErrUnavailable
	}
	if _, err := repository.sshComposeAdmission.TargetFromResourceScope(intent.ResourceScope); err != nil {
		intent.EffectPreview["approvalAvailable"] = false
	}
	return appendSSHComposeGatePreview(intent, targetRef, sha, tree, bundle, image, manifest, admission)
}

// appendSSHComposeGatePreview adds fixed bounded metadata and never upgrades an incomplete preview.
// appendSSHComposeGatePreview добавляет fixed bounded metadata, не повышая неполный preview до полного.
func appendSSHComposeGatePreview(intent *entity.IntegrationIntent, targetRef, sha, tree, bundle, image string, release ...string) error {
	if intent == nil || intent.EffectPreview == nil {
		return errs.ErrUnavailable
	}
	target, err := sshcompose.RecordedTarget(intent.ResourceScope)
	if err != nil || target.Ref != targetRef || target.RuntimeImage != image || !sshComposeCommitPattern.MatchString(sha) {
		return errs.ErrUnavailable
	}
	fields, ok := intent.EffectPreview["fields"].([]any)
	if !ok || len(fields) >= 64 {
		return errs.ErrUnavailable
	}
	if intent.Operation == "application.build" {
		if target.Protocol() != sshcompose.ApplicationProtocol || tree != "" || bundle != "" || len(release) != 2 || release[0] != "" || release[1] != "" {
			return errs.ErrUnavailable
		}
		intent.EffectPreview["fields"] = append(fields, sshComposeGateField("merged_sha", sha))
		return nil
	}
	if intent.Operation != "ssh.compose.deploy" || !sshComposeCommitPattern.MatchString(tree) || !validRuntimeSecretSHA256(bundle) || len(fields) > 60 {
		return errs.ErrUnavailable
	}
	coordinates := []struct{ key, text string }{{"merged_sha", sha}, {"tree_sha", tree}, {"bundle_sha256", bundle}, {"runtime_image", image}}
	if target.Protocol() == sshcompose.ApplicationProtocol {
		if len(release) != 2 || !exactManifestDigest(release[0]) || !exactSHA256(release[1]) || len(fields) > 59 {
			return errs.ErrUnavailable
		}
		coordinates[3].text = release[0]
		coordinates = append(coordinates, struct{ key, text string }{"admission_sha256", release[1]})
	}
	for _, value := range coordinates {
		fields = append(fields, sshComposeGateField(value.key, value.text))
	}
	intent.EffectPreview["fields"] = fields
	return nil
}

// sshComposeGateField projects a verified public coordinate without changing the original approval flags.
// sshComposeGateField показывает проверенную публичную координату без изменения условий согласования.
func sshComposeGateField(key, text string) map[string]any {
	return map[string]any{"key": key, "type": "STRING", "value": text, "bytes": len(text), "opaque": false, "truncated": false}
}
