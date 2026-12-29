-- name: chat_room_agents :one
SELECT count(*) FROM control_plane.agents a
WHERE a.organization_id=$1::uuid AND a.project_id=$2::uuid AND a.ref=ANY($3::text[])
 AND a.system_key IS NULL AND a.state<>'ARCHIVED'
 AND (a.ref=ANY($5::text[]) OR (a.enabled AND a.state='READY'
      AND EXISTS (SELECT FROM control_plane.agent_instruction_bindings b
          JOIN control_plane.instruction_versions i ON i.id=b.instruction_id AND i.agent_id=a.id AND i.state='PUBLISHED'
          WHERE b.organization_id=a.organization_id AND b.agent_id=a.id)))
 AND control_plane.catalog_resource_visible(a.organization_id,$4::uuid,'agent.view','AGENT',
       a.id,a.project_id,a.created_by,jsonb_build_object('PROJECT',a.project_id::text),statement_timestamp())
