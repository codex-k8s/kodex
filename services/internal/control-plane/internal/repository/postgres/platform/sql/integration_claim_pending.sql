-- name: integration_claim_pending :one
-- Только проверка наличия работы. Ничего не блокирует и не подтверждает полномочия.
SELECT EXISTS (
    SELECT 1 FROM control_plane.integration_invocations
    WHERE organization_id=$1::uuid
      AND state IN ('READY','UNKNOWN_OUTCOME')
      AND effect_receipt_id IS NULL
);
