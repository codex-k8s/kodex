-- name: jira_description_recovery_proof :one
-- Сверяем завершение исходного вызова и обеих попыток чтения в том же проекте.
SELECT
    (SELECT count(*) FROM control_plane.integration_effect_receipts receipt
       WHERE receipt.invocation_id = invocation.id
         AND receipt.organization_id = invocation.organization_id
         AND receipt.id = invocation.effect_receipt_id
         AND receipt.input_digest = invocation.input_digest
         AND receipt.effect_key = $2
         AND receipt.provider_effect_ref = $3
         AND receipt.result_summary = invocation.result_summary),
    count(*), bool_and(audit.safe_summary = 'i18n:INTEGRATION_INVOCATION_COMPLETED')
FROM control_plane.integration_invocations invocation
JOIN control_plane.runs run ON run.id = invocation.run_id
    AND run.organization_id = invocation.organization_id
JOIN control_plane.audit_events audit ON audit.organization_id = invocation.organization_id
    AND audit.project_id = run.project_id
    AND audit.resource_kind = 'INTEGRATION_INVOCATION' AND audit.resource_ref = invocation.ref
    AND audit.action = 'controlplane.complete_integration_invocation'
WHERE invocation.ref = $1 AND invocation.operation = 'jira.issue.description.update'
    AND invocation.state = 'SUCCEEDED'
GROUP BY invocation.id;
