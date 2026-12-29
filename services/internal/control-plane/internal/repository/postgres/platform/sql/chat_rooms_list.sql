-- name: chat_rooms_list :many
SELECT r.ref, project.ref, r.project_id::text, r.title, r.version, r.creator_id=@actor_id::uuid,
       r.user_refs, r.agent_refs, COALESCE(r.edit_key,''), COALESCE(r.edit_digest,''),
       ARRAY(SELECT s.display_name FROM unnest(r.user_refs) WITH ORDINALITY AS u(ref,pos)
             LEFT JOIN control_plane.subjects s ON s.organization_id=r.organization_id AND s.ref=u.ref AND s.kind='USER' AND s.active
               AND control_plane.chat_project_access(r.organization_id,s.id,r.project_id)
             ORDER BY u.pos),
       staff.names, staff.launchable
FROM control_plane.chat_rooms r
JOIN control_plane.projects project ON project.organization_id=r.organization_id AND project.id=r.project_id
CROSS JOIN LATERAL (
    SELECT array_agg(a.name ORDER BY e.pos) AS names,
           COALESCE(array_agg(a.ref ORDER BY e.pos) FILTER (WHERE a.enabled AND a.state='READY'
               AND EXISTS (SELECT FROM control_plane.agent_instruction_bindings b
                   JOIN control_plane.instruction_versions i ON i.id=b.instruction_id AND i.agent_id=a.id AND i.state='PUBLISHED'
                   WHERE b.organization_id=a.organization_id AND b.agent_id=a.id)
               AND control_plane.catalog_resource_visible(r.organization_id,@actor_id::uuid,'agent.launch','AGENT',
                   a.id,a.project_id,a.created_by,jsonb_build_object('PROJECT',a.project_id::text),statement_timestamp(),false)
           ), ARRAY[]::text[]) AS launchable
    FROM unnest(r.agent_refs) WITH ORDINALITY AS e(ref,pos)
    LEFT JOIN control_plane.agents a ON a.organization_id=r.organization_id AND a.project_id=r.project_id
        AND a.ref=e.ref AND a.system_key IS NULL AND a.state<>'ARCHIVED'
        AND control_plane.catalog_resource_visible(r.organization_id,@actor_id::uuid,'agent.view','AGENT',
            a.id,a.project_id,a.created_by,jsonb_build_object('PROJECT',a.project_id::text),statement_timestamp())
) AS staff
WHERE r.organization_id=@organization_id::uuid
  AND @actor_ref::text=ANY(r.user_refs)
  AND (@project_ref::text='' OR project.ref=@project_ref)
  AND (@room_ref::text='' OR r.ref=@room_ref) AND r.ref>@cursor::text
  AND control_plane.chat_project_access(r.organization_id,@actor_id::uuid,r.project_id)
ORDER BY r.ref
LIMIT 31
