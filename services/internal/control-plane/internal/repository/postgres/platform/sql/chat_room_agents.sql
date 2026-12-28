-- name: chat_room_agents :one
SELECT count(*) FROM control_plane.agents a
WHERE a.organization_id=$1::uuid AND a.project_id=$2::uuid AND a.ref=ANY($3::text[])
 AND a.system_key IS NULL AND a.state<>'ARCHIVED'
 AND control_plane.catalog_resource_visible(a.organization_id,$4::uuid,'agent.view','AGENT',
       a.id,a.project_id,a.created_by,jsonb_build_object('PROJECT',a.project_id::text),statement_timestamp())
