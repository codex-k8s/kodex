-- name: automation_launch_record :exec
WITH updated AS (
 UPDATE control_plane.automation_actions a SET state=$4,reason=$5,version=a.version+1,
  generation=a.generation+1,attempt=a.attempt+1,run_id=u.id,updated_at=clock_timestamp(),
  next_attempt_at=clock_timestamp()+interval '5 seconds'*(1<<least(a.attempt,6))
 FROM (SELECT 1) x LEFT JOIN control_plane.runs u ON u.organization_id=$1::uuid AND u.project_id=$2::uuid
  AND u.ref=$6 AND u.source='INTEGRATION' AND u.id=u.root_run_id AND u.parent_run_id IS NULL
  AND u.initiated_by=$7::uuid AND u.state NOT IN ('SUCCEEDED','FAILED','CANCELLED')
 WHERE a.organization_id=$1::uuid AND a.project_id=$2::uuid AND a.id=$3::uuid
  AND a.state='PENDING' AND a.run_id IS NULL
  AND (($4='STARTED' AND u.target_type=a.target_type AND u.target_ref=a.target_ref
       AND u.input=convert_from(a.input,'UTF8')::jsonb AND u.automation_target_version=a.target_version) OR ($4<>'STARTED' AND $6='' AND u.id IS NULL))
 RETURNING a.*
), recorded AS (
 INSERT INTO control_plane.automation_attempts(action_id,organization_id,project_id,generation,attempt,
    started_at,completed_at,outcome,code)
 SELECT id,organization_id,project_id,generation,attempt,
   CASE WHEN state='STARTED' THEN clock_timestamp() END,
   CASE WHEN state<>'STARTED' THEN clock_timestamp() END,
   CASE WHEN state IN ('PENDING','DEAD_LETTER') THEN 'FAILED' ELSE state END,reason
 FROM updated RETURNING action_id
)
INSERT INTO control_plane.audit_events(ref,organization_id,project_id,actor_id,action,resource_kind,resource_ref,outcome,safe_summary,correlation_ref)
SELECT $8,a.organization_id,a.project_id,$7::uuid,'platform.command.automations.launch','AUTOMATION_ACTION',a.ref,
 CASE WHEN a.state='STARTED' THEN 'SUCCEEDED' WHEN a.state IN ('PENDING','DEAD_LETTER') THEN 'FAILED' ELSE 'REJECTED' END,
 CASE WHEN a.state='STARTED' THEN 'i18n:RUN_CREATED' ELSE a.reason END,$9
FROM updated a JOIN recorded t ON t.action_id=a.id
