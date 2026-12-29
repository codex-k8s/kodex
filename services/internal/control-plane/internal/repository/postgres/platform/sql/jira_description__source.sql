-- name: jira_description__source :one
-- Только квитанция чтения той же задачи этим сотрудником в том же запуске,
-- с действующей привязкой чтения и неизменившейся персональной учётной записью.
SELECT receipt.result_summary,receipt.response_digest
FROM control_plane.integration_effect_receipts receipt
JOIN control_plane.integration_invocations i ON i.id=receipt.invocation_id AND i.organization_id=receipt.organization_id
  AND i.effect_receipt_id=receipt.id AND i.input_digest=receipt.input_digest AND i.effect_key=receipt.effect_key
  AND i.result_summary=receipt.result_summary AND i.state='SUCCEEDED'
JOIN control_plane.run_nodes node ON node.id=i.node_id AND node.organization_id=i.organization_id AND node.run_id=i.run_id
JOIN control_plane.runs run ON run.id=i.run_id AND run.organization_id=i.organization_id
JOIN control_plane.runs root ON root.id=run.root_run_id AND root.organization_id=i.organization_id
JOIN control_plane.integration_connections connection ON connection.id=i.connection_id AND connection.organization_id=i.organization_id
JOIN control_plane.integration_grants g ON g.id=i.grant_id AND g.connection_id=i.connection_id
  AND g.enabled AND g.version=i.grant_version AND g.capability_key=i.capability_key
WHERE receipt.organization_id=@organization_id::uuid AND receipt.ref=@receipt_ref
  AND i.connection_id=@connection_id::uuid AND i.run_id=@run_id::uuid AND node.agent_id=@agent_id::uuid
  AND i.operation='jira.issue.read' AND i.capability_key=i.operation AND i.risk='READ'
  AND i.definition_digest=@definition_digest AND i.resource_scope_digest=@resource_scope_digest
  AND i.bounded_input->>'issue_key'=@issue_key AND i.bounded_input->'for_description_update'='true'::jsonb
  AND receipt.provider_effect_ref='jira-issue:'||@issue_key
  AND (connection.credential_policy='PROJECT_SHARED' OR
       (connection.credential_policy='INITIATOR_REQUIRED' AND EXISTS (
        SELECT 1 FROM control_plane.integration_personal_invocation_credentials pin
        JOIN control_plane.integration_personal_credentials binding ON binding.id=pin.binding_id
            AND binding.connection_id=connection.id AND binding.organization_id=i.organization_id
            AND binding.state='READY' AND binding.subject_id=root.initiated_by AND binding.generation=pin.binding_generation
            AND binding.credential_revision_id=pin.credential_revision_id AND binding.verified_configuration_digest=pin.configuration_digest
        WHERE pin.organization_id=i.organization_id AND pin.invocation_id=i.id AND pin.root_run_id=root.id
          AND pin.subject_id=root.initiated_by AND pin.resource_permission_profile='JIRA_SERVER_PROJECT_OBJECT_READ_V1')))
FOR SHARE OF g;
