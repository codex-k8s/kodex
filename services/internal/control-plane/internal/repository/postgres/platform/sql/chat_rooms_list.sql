-- name: chat_rooms_list :many
SELECT r.ref, project.ref, r.project_id::text, r.title, r.version, r.creator_id=@actor_id::uuid,
       r.user_refs, r.agent_refs, COALESCE(r.edit_key,''), COALESCE(r.edit_digest,''),
       ARRAY(SELECT s.display_name FROM unnest(r.user_refs) WITH ORDINALITY AS u(ref,pos)
             LEFT JOIN control_plane.subjects s ON s.organization_id=r.organization_id AND s.ref=u.ref AND s.kind='USER' AND s.active
               AND control_plane.chat_project_access(r.organization_id,s.id,r.project_id)
             ORDER BY u.pos),
       ARRAY(SELECT a.name FROM unnest(r.agent_refs) WITH ORDINALITY AS e(ref,pos)
             LEFT JOIN control_plane.agents a ON a.organization_id=r.organization_id AND a.project_id=r.project_id
               AND a.ref=e.ref AND a.system_key IS NULL AND a.state<>'ARCHIVED'
               AND control_plane.catalog_resource_visible(r.organization_id,@actor_id::uuid,'agent.view','AGENT',
                  a.id,a.project_id,a.created_by,jsonb_build_object('PROJECT',a.project_id::text),statement_timestamp())
             ORDER BY e.pos)
FROM control_plane.chat_rooms r
JOIN control_plane.projects project ON project.organization_id=r.organization_id AND project.id=r.project_id
WHERE r.organization_id=@organization_id::uuid
  AND @actor_ref::text=ANY(r.user_refs)
  AND (@project_ref::text='' OR project.ref=@project_ref)
  AND (@room_ref::text='' OR r.ref=@room_ref) AND r.ref>@cursor::text
  AND control_plane.chat_project_access(r.organization_id,@actor_id::uuid,r.project_id)
ORDER BY r.ref
LIMIT 31
