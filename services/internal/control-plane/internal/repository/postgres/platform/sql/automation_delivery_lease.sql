-- name: automation_delivery_lease :one
WITH claimed AS (
 UPDATE control_plane.automation_actions SET state='CLAIMED',reason='',version=version+1,generation=generation+1,attempt=attempt+1,
  updated_at=clock_timestamp(),next_attempt_at=clock_timestamp()+interval '60 seconds'
 WHERE id=$1::uuid AND generation=$2 AND state IN ('QUEUED','RETRY_WAIT')
 RETURNING *
), receipt AS (
 INSERT INTO control_plane.automation_attempts(action_id,organization_id,project_id,generation,attempt,
    lease_ref,fence_digest,workload_instance,expires_at,outcome)
 SELECT id,organization_id,project_id,generation,attempt,$3,$4,$5,next_attempt_at,'CLAIMED' FROM claimed
 RETURNING action_id
)
SELECT a.generation,a.attempt,a.next_attempt_at,a.input FROM claimed a JOIN receipt t ON t.action_id=a.id
