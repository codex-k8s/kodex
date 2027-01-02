-- name: automation_add_branch :exec
INSERT INTO control_plane.automation_actions(ref,organization_id,project_id,event_id,branch_key,target_type,target_ref,target_version,
 state,reason,receiver_id,delivery_id,input,input_digest,files)
 SELECT $1,e.organization_id,e.project_id,e.id,$3,$4,$5,$6,$7,$8,c.id,$9,$10::bytea,
        encode(sha256($10::bytea),'hex'),$11::jsonb
 FROM control_plane.automation_events e
 LEFT JOIN control_plane.automation_receivers c ON $4='WEBHOOK' AND c.ref=$5 AND c.version=$6 AND c.enabled
       AND c.organization_id=e.organization_id AND c.project_id=e.project_id
 WHERE e.id=$2::uuid AND e.state='PENDING'
