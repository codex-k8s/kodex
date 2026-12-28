-- name: runtime_delegate__failure :one
-- Только независимое поручение обычного чата. Процессы и их обязательные этапы
-- используют собственные правила завершения. Отсутствие результата не является успехом.
WITH origin AS (
    SELECT child.id, edge.id AS edge_id, edge.ref AS edge_ref, parent.id AS parent_id,
        parent.ref AS parent_ref, parent.run_id, node.id AS node_id,
        CASE WHEN child.safe_error_code IN ('PROVIDER_UNAVAILABLE','PROVIDER_RATE_LIMITED',
            'PROVIDER_OVERLOADED','PROVIDER_RESPONSE_INVALID','PROVIDER_EMPTY_RESULT','RUNTIME_UNAVAILABLE')
          AND NOT EXISTS (SELECT 1 FROM control_plane.integration_invocations i
              WHERE i.organization_id=child.organization_id AND i.run_id=child.id)
          AND NOT EXISTS (SELECT 1 FROM control_plane.artifacts a
              WHERE a.organization_id=child.organization_id AND a.run_id=child.id AND a.source='AGENT_RESULT')
          AND NOT EXISTS (SELECT 1 FROM control_plane.run_events event
              WHERE event.organization_id=child.organization_id AND event.root_run_id=root.id
                AND event.node_ref=node.ref AND event.type='TOOL_CALL_RECORDED'
                AND COALESCE(event.tool_call->>'tool','') NOT IN
                    ('search_files','get_file_metadata','preview_file','get_file_manifest','read_file',
                     'get_workspace_policy','list_workspace_files','read_workspace_file'))
          THEN 'i18n:CHILD_AGENT_FAILED_RETRYABLE' ELSE 'i18n:CHILD_AGENT_FAILED_REVIEW' END AS summary
    FROM control_plane.runs child
    JOIN control_plane.runs root ON root.id=child.root_run_id AND root.root_run_id=root.id
      AND root.organization_id=child.organization_id AND root.project_id=child.project_id
      AND root.initiated_by=child.initiated_by AND root.id=child.parent_run_id
      AND root.state='RUNNING' AND root.target_type='AGENT' AND root.workflow_version_id IS NULL
    JOIN control_plane.run_nodes node ON node.run_id=child.id AND node.id=@node_id::uuid
      AND node.organization_id=root.organization_id AND node.root_run_id=root.id
      AND node.state='FAILED' AND node.type='AGENT_EXECUTION' AND NOT node.human_gate_after
    JOIN control_plane.run_edges edge ON edge.root_run_id=root.id AND edge.organization_id=root.organization_id
      AND edge.type='CALLBACK_TO' AND edge.source_node_id=node.id
    JOIN control_plane.run_nodes parent ON parent.id=edge.target_node_id AND parent.id=node.parent_node_id
      AND parent.run_id=root.id AND parent.organization_id=root.organization_id
      AND parent.type='AGENT_EXECUTION' AND parent.state IN ('RUNNING','SUCCEEDED')
    WHERE child.id=@child_run_id::uuid AND child.organization_id=@organization_id::uuid
      AND child.source='AGENT_DELEGATION' AND child.state='FAILED' AND child.workflow_version_id IS NULL
      AND NOT EXISTS (SELECT 1 FROM control_plane.run_edges nested
          WHERE nested.root_run_id=root.id AND nested.source_node_id=node.id AND nested.type='DELEGATED_TO')
), limit_actions AS (
    UPDATE control_plane.run_nodes node SET next_actions=ARRAY['OPEN']
    FROM origin WHERE node.id=origin.node_id
)
UPDATE control_plane.runs child SET result_summary=origin.summary
FROM origin WHERE child.id=origin.id
RETURNING origin.edge_id::text,origin.edge_ref,origin.parent_id::text,origin.parent_ref,origin.run_id::text,origin.summary
