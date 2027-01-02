-- name: automation_expire_inputs :exec
WITH expired AS MATERIALIZED (
 SELECT e.id FROM control_plane.automation_events e
 WHERE e.organization_id=$1::uuid
   AND e.state IN ('ROUTED','FILTERED','REJECTED','CANCELLED')
   AND e.updated_at < statement_timestamp()-interval '30 days'
   AND (e.input IS NOT NULL OR EXISTS (SELECT 1 FROM control_plane.automation_actions a
        WHERE a.event_id=e.id AND a.input IS NOT NULL))
   AND NOT EXISTS (SELECT 1 FROM control_plane.automation_actions a WHERE a.event_id=e.id
        AND (a.state NOT IN ('SUCCEEDED','CANCELLED','REJECTED','SKIPPED','FAILED','DEAD_LETTER')
          OR a.updated_at >= statement_timestamp()-interval '30 days'))
 ORDER BY e.updated_at,e.id LIMIT 32 FOR UPDATE OF e SKIP LOCKED
), clear_actions AS (
 UPDATE control_plane.automation_actions a
 SET input=NULL,version=version+1,updated_at=statement_timestamp()
 FROM expired WHERE a.event_id=expired.id AND a.organization_id=$1::uuid AND a.input IS NOT NULL
)
UPDATE control_plane.automation_events e SET input=NULL,version=version+1,updated_at=statement_timestamp()
FROM expired WHERE e.id=expired.id AND e.organization_id=$1::uuid
