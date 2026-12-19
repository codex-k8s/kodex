-- name: queries_getownergate_select_owner_gates_organization_id_ref_project_id :one
SELECT g.ref,COALESCE(p.ref,''),root.ref,n.ref,g.title,g.prompt,g.context_summary,COALESCE(requester_agent.ref,initiator.ref),COALESCE(requester_agent.name,initiator.display_name),g.allowed_decisions,g.state,COALESCE(g.decision,''),g.decision_comment,COALESCE(s.display_name,''),g.version,g.created_at,g.resolved_at,COALESCE(attachment_set.ref,''),g.scope_kind,organization.ref,g.expires_at,
       control_plane.catalog_resource_visible(g.organization_id,$4::uuid,'gate.resolve','OWNER_GATE',
           g.id,g.project_id,root.initiated_by,jsonb_strip_nulls(jsonb_build_object(
               'PROJECT',g.project_id::text,'RUN',g.root_run_id::text)),transaction_timestamp())
FROM control_plane.owner_gates g
LEFT JOIN control_plane.attachment_sets attachment_set ON attachment_set.id=g.resolution_attachment_set_id
LEFT JOIN control_plane.projects p ON p.id=g.project_id
JOIN control_plane.organizations organization ON organization.id=g.organization_id
JOIN control_plane.runs root ON root.id=g.root_run_id
JOIN control_plane.run_nodes n ON n.id=g.node_id
JOIN control_plane.subjects initiator ON initiator.id=root.initiated_by
LEFT JOIN control_plane.run_nodes requester_node ON requester_node.id=n.parent_node_id
LEFT JOIN control_plane.agents requester_agent ON requester_agent.id=requester_node.agent_id
LEFT JOIN control_plane.subjects s ON s.id=g.resolved_by
WHERE g.organization_id=$1::uuid
  AND g.ref=$2
  AND ($5='' OR g.project_id::text=$5)
  AND ((g.scope_kind='PROJECT' AND p.id IS NOT NULL AND EXISTS (
          SELECT 1 FROM control_plane.catalog_access_targets target
          WHERE target.organization_id=g.organization_id AND target.kind='RUN' AND target.id=g.root_run_id
            AND target.project_id=g.project_id
            AND control_plane.catalog_resource_visible(target.organization_id,$4::uuid,'run.view',target.kind,
                target.id,target.project_id,target.owner_id,target.related_ids,transaction_timestamp())
      )) OR
       (g.scope_kind='ORGANIZATION' AND $5='' AND $3 IN ('OWNER','ADMINISTRATOR')
        AND control_plane.owned_organization_assistant_run(g.organization_id,g.root_run_id)
        AND control_plane.catalog_resource_visible(g.organization_id,$4::uuid,'organization.manage','ORGANIZATION',
            g.organization_id,NULL,NULL,'{}'::jsonb,transaction_timestamp())))
