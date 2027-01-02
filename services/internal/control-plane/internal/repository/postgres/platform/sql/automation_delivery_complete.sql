-- name: automation_delivery_complete :exec
WITH retired AS (
 UPDATE control_plane.automation_attempts
 SET outcome=$3,http_status=$4,code=$5,receipt_digest=nullif($6,''),completed_at=clock_timestamp()
 WHERE action_id=$1::uuid AND generation=$2 AND outcome=$7
   AND CASE WHEN $8::boolean THEN expires_at<=clock_timestamp() ELSE expires_at>clock_timestamp() END
 RETURNING action_id
)
UPDATE control_plane.automation_actions a SET state=$9,reason=$5,version=version+1,
 next_attempt_at=clock_timestamp()+make_interval(secs=>$10::double precision),updated_at=clock_timestamp()
 FROM retired t WHERE a.id=t.action_id AND a.generation=$2 AND a.state=$7
