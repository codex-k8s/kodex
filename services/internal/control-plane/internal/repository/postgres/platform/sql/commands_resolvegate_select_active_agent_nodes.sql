-- name: commands_resolvegate_select_active_agent_nodes :one
SELECT count(*) + CASE WHEN control_plane.legacy_rework_delivery_pending((SELECT organization_id FROM control_plane.runs WHERE id=$1::uuid),$1::uuid) THEN 1 ELSE 0 END
 + (SELECT count(*) FROM control_plane.required_workflow_launches WHERE origin_root_run_id=$1::uuid AND state='OPEN')
 + (SELECT count(*) FROM control_plane.repository_bundle_publications WHERE root_run_id=$1::uuid
      AND (state IN ('WAITING_APPROVAL','QUEUED','CLAIMED','EFFECT_STARTED','UNKNOWN_OUTCOME') OR continuation_state='BLOCKED'))
 + (SELECT count(*) FROM control_plane.runs root
      JOIN control_plane.integration_invocations i ON i.organization_id=root.organization_id AND i.run_id=root.id
      JOIN control_plane.owner_gates gate ON gate.organization_id=root.organization_id AND gate.root_run_id=root.id
        AND gate.project_id=root.project_id AND gate.integration_invocation_id=i.id AND gate.kubernetes_child_id IS NULL
        AND gate.state='APPROVED' AND gate.decision='APPROVE'
      WHERE root.id=$1::uuid AND root.id=root.root_run_id AND root.workflow_version_id IS NULL AND root.target_type='AGENT'
        AND i.state IN ('READY','RUNNING','UNKNOWN_OUTCOME') AND i.operation<>'github.repository.bundle.publish')
FROM control_plane.run_nodes
WHERE root_run_id=$1::uuid
  AND type='AGENT_EXECUTION'
  AND state IN ('QUEUED','RUNNING','WAITING')
