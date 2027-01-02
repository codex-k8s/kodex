-- name: coordinator_retry__reopen :exec
WITH reopened AS (
  UPDATE control_plane.runs SET state='RUNNING',finished_at=NULL,result_summary='',safe_error_code='',safe_error_message='',
    version=version+1,updated_at=clock_timestamp()
  WHERE id=@root_id::uuid AND organization_id=@organization_id::uuid AND state='FAILED' AND root_run_id=id
  RETURNING id
)
UPDATE control_plane.run_nodes SET state='RUNNING',finished_at=NULL,safe_error_code='',safe_error_message='',version=version+1
WHERE root_run_id=(SELECT id FROM reopened) AND organization_id=@organization_id::uuid AND type='ROOT_PROCESS' AND state='FAILED';
