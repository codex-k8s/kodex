-- name: automation_retention_age :exec
WITH old AS (
 UPDATE control_plane.automation_events SET updated_at=statement_timestamp()-interval '31 days'
 WHERE ref IN ($1,$2) RETURNING id
)
UPDATE control_plane.automation_actions SET updated_at=statement_timestamp()-interval '31 days', next_attempt_at=statement_timestamp()+interval '1 hour'
 WHERE event_id IN (SELECT id FROM old)
