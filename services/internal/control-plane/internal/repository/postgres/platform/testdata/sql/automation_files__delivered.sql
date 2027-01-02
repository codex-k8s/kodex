-- Только изолированная база. Заменяем внешний HTTP-исполнитель синтетической квитанцией.
WITH action AS (
 UPDATE control_plane.automation_actions SET state='SUCCEEDED',attempt=1,generation=1
 WHERE delivery_id=$1 AND state='QUEUED' RETURNING id,organization_id,project_id
)
INSERT INTO control_plane.automation_attempts(action_id,organization_id,project_id,generation,attempt,started_at,completed_at,outcome,http_status)
SELECT id,organization_id,project_id,1,1,statement_timestamp(),statement_timestamp(),'DELIVERED',202 FROM action;
