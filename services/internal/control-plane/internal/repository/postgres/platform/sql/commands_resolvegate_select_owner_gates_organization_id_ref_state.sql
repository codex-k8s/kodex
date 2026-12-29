-- name: commands_resolvegate_select_owner_gates_organization_id_ref_state :one
SELECT g.id::text,
       g.node_id::text,
       g.root_run_id::text,
       COALESCE(g.project_id::text,''),
       COALESCE(project.ref,''),
       g.version,
       g.allowed_decisions,
       gate_node.ref,
       predecessor.id::text,
       predecessor.ref,
       predecessor.run_id::text,
       run.session_id::text,
       COALESCE(g.integration_invocation_id::text,''),COALESCE(invocation.approval_policy,''),g.text_review
FROM control_plane.owner_gates g
LEFT JOIN control_plane.projects project ON project.id=g.project_id
JOIN control_plane.run_nodes gate_node ON gate_node.id=g.node_id
JOIN control_plane.run_nodes predecessor ON predecessor.id=gate_node.parent_node_id
JOIN control_plane.runs run ON run.id=predecessor.run_id
LEFT JOIN control_plane.integration_invocations invocation
  ON invocation.id=g.integration_invocation_id AND invocation.organization_id=g.organization_id
WHERE g.organization_id=$1::uuid
  AND g.ref=$2
  AND g.state='OPEN'
  AND (g.text_review IS NULL OR (run.id=run.root_run_id AND run.id=g.root_run_id AND run.organization_id=g.organization_id
      AND run.project_id=g.project_id AND run.target_type='AGENT' AND run.source='CONTROL_CENTER'
      AND run.state='WAITING_HUMAN' AND predecessor.state='SUCCEEDED'
      AND EXISTS(SELECT 1 FROM control_plane.session_turns t WHERE t.id=predecessor.turn_id AND t.session_id=run.session_id
          AND t.run_id=run.id AND t.organization_id=run.organization_id AND t.state='COMPLETED'
          AND t.ref=g.text_review->>'requestTurnRef')))
  AND ((g.scope_kind='PROJECT' AND project.id IS NOT NULL) OR
       (g.scope_kind='ORGANIZATION' AND control_plane.owned_organization_assistant_run(g.organization_id,g.root_run_id)))
FOR UPDATE OF g
