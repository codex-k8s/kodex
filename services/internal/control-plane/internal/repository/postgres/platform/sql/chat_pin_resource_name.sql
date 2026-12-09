-- name: chat_pin_resource_name :one
SELECT COALESCE(agent.name, workflow.name, project.name), project.ref
FROM control_plane.catalog_access_targets target
JOIN control_plane.projects project ON project.id = target.project_id
   AND project.organization_id = target.organization_id AND project.lifecycle = 'ACTIVE'
LEFT JOIN control_plane.agents agent ON target.kind = 'AGENT' AND agent.id = target.id
   AND agent.organization_id = target.organization_id
LEFT JOIN control_plane.workflows workflow ON target.kind = 'WORKFLOW' AND workflow.id = target.id
   AND workflow.organization_id = target.organization_id
WHERE target.organization_id = @organization_id::uuid AND target.ref = @ref
  AND target.kind = @kind
  AND (@authority_project_id::text = '' OR project.id = NULLIF(@authority_project_id, '')::uuid)
  AND control_plane.catalog_resource_visible(target.organization_id, @actor_id::uuid, @permission,
      target.kind, target.id, target.project_id, target.owner_id, target.related_ids, transaction_timestamp())
