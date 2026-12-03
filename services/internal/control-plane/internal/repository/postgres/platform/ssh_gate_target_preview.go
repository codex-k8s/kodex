package platform

import (
	"context"
	_ "embed"
	"errors"

	"github.com/codex-k8s/kodex/libs/go/managedssh"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/errs"
	"github.com/codex-k8s/kodex/services/internal/control-plane/internal/domain/types/entity"
	"github.com/jackc/pgx/v5"
)

// querySSHHealthGateTarget reads the original applied probe after the gate visibility check.
// querySSHHealthGateTarget читает исходную применённую проверку цели после проверки видимости запроса.
//
//go:embed sql/ssh_health__gate_target.sql
var querySSHHealthGateTarget string

// projectSSHGateTarget uses current pinned evidence for approval and the immutable receipt for history.
// projectSSHGateTarget использует действующую закреплённую проверку для одобрения и исходную квитанцию для истории.
func projectSSHGateTarget(ctx context.Context, runner queryRunner, current scope, gate *entity.OwnerGate, intent *entity.IntegrationIntent, actorScoped bool) error {
	var display managedssh.HealthTargetDisplay
	var currentPin bool
	target := intent.ResourceScope["target_ref"]
	if actorScoped && managedssh.OwnerReference(target) {
		err := runner.QueryRow(ctx, querySSHHealthGateTarget, pgx.StrictNamedArgs{
			"organization_id": current.organizationID, "gate_ref": gate.Ref,
			"authority_project_id": current.authorityProjectID, "target_ref": target,
		}).Scan(&display.Host, &display.Login, &currentPin)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return errs.ErrUnavailable
		}
	}
	open := gate.State == "OPEN"
	displayable := display.Valid() && (!open || currentPin)
	if !open && !displayable {
		return nil
	}
	if open && !displayable {
		intent.EffectPreview["contentComplete"] = false
		intent.EffectPreview["approvalAvailable"] = false
	}
	fields, ok := intent.EffectPreview["fields"].([]any)
	if !ok || len(fields) > 62 {
		return errs.ErrUnavailable
	}
	for _, field := range []struct{ key, value string }{
		{"ssh_host", display.Host}, {"ssh_login", display.Login},
	} {
		descriptor := map[string]any{
			"key": field.key, "type": "STRING", "format": "SHORT_TEXT",
			"important": true, "required": true, "opaque": !displayable,
		}
		if displayable {
			descriptor["value"], descriptor["bytes"], descriptor["truncated"] = field.value, len(field.value), false
		} else {
			descriptor["missing"] = true
		}
		fields = append(fields, descriptor)
	}
	intent.EffectPreview["fields"] = fields
	return nil
}
