-- name: prompt_runtime_context :one
SELECT COALESCE(project.language, 'en'), agent.version,
       CASE WHEN root.target_type = 'WORKFLOW' AND NOT root.work_message_pump THEN root.target_ref ELSE '' END,
       COALESCE(version.ref, ''), COALESCE(version.version_number, 0), version.spec,
       COALESCE(delegator.ref, ''), COALESCE(delegator.name, ''), agent.purpose, agent.role_description,
       CASE WHEN root.presentation_metadata->>'userLocale' IN ('ru', 'en')
            THEN root.presentation_metadata->>'userLocale' ELSE '' END,
       (SELECT file_size_limit_mib FROM control_plane.installation_file_limits WHERE singleton),
       agent.file_size_limit_mib
FROM control_plane.run_nodes node
JOIN control_plane.runs run ON run.id = node.run_id
JOIN control_plane.runs root ON root.id = run.root_run_id AND root.organization_id = node.organization_id
JOIN control_plane.agents agent ON agent.id = node.agent_id
LEFT JOIN control_plane.run_nodes parent
       ON parent.id = node.parent_node_id AND parent.organization_id = node.organization_id
      AND parent.root_run_id = node.root_run_id
      AND EXISTS (
          SELECT 1 FROM control_plane.run_edges edge
          WHERE edge.organization_id = node.organization_id AND edge.root_run_id = node.root_run_id
            AND edge.type = 'DELEGATED_TO' AND edge.source_node_id = parent.id AND edge.target_node_id = node.id
      )
LEFT JOIN control_plane.agents delegator
       ON delegator.id = parent.agent_id AND delegator.organization_id = node.organization_id
LEFT JOIN control_plane.projects project ON project.id = run.project_id
LEFT JOIN control_plane.workflow_versions version ON version.id = root.workflow_version_id
WHERE node.organization_id = @organization_id::uuid AND node.ref = @node_ref
  AND agent.organization_id = node.organization_id;
