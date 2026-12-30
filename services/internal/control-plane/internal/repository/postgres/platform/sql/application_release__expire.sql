-- name: application_release__expire :execrows
-- Без повторного исполнения. Возможный внешний эффект сохраняется для последующей сверки.
WITH expired AS (
  SELECT id FROM control_plane.integration_invocations
  WHERE organization_id=@organization_id::uuid AND application_state IN ('BUILDING','ADMITTING','PROMOTING','AUTHORIZED')
    AND application_deadline<=clock_timestamp()
  ORDER BY application_deadline,id LIMIT 16 FOR UPDATE SKIP LOCKED
)
UPDATE control_plane.integration_invocations i
   SET application_state=CASE WHEN i.application_state='PROMOTING' THEN 'CANCELLED' ELSE 'UNKNOWN' END,
       application_source=NULL, application_lease=NULL, application_deadline=NULL, application_version=application_version+1
  FROM expired WHERE expired.id=i.id;
