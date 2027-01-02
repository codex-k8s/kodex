-- name: integration_claim_pending :one
-- Только проверка наличия работы. Ничего не блокирует и не подтверждает полномочия.
SELECT EXISTS (
    SELECT 1 FROM control_plane.integration_invocations
    WHERE organization_id=$1::uuid
      AND (state='READY' OR (state='UNKNOWN_OUTCOME'
           -- Эти операции сверяются по отдельному протоколу без общего предела поколений.
           AND (generation<4 OR operation IN ('ssh.compose.deploy','synthetic.journal.write'))))
      AND effect_receipt_id IS NULL
);
