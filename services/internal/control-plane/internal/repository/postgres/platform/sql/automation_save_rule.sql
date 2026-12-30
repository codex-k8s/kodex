-- name: automation_save_rule :exec
UPDATE control_plane.automation_rules SET draft=$3::jsonb,name=CASE WHEN state='DRAFT' THEN $4 ELSE name END,
 version=version+1,updated_at=clock_timestamp()
 WHERE id=$1::uuid AND version=$2 AND state<>'ARCHIVED'
