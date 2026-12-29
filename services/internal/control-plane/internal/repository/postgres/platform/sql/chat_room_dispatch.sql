-- name: chat_room_dispatch :one
INSERT INTO control_plane.chat_room_dispatches(ref,organization_id,room_ref,message_ref,agent_ref,run_id)
SELECT $1,organization_id,$2,$3,target_ref,id FROM control_plane.runs
WHERE organization_id=$4::uuid AND ref=$5 AND project_id=$6::uuid AND initiated_by=$7::uuid
 AND target_type='AGENT' AND target_ref=$8 AND source='CONTROL_CENTER' AND root_run_id=id
RETURNING ref
