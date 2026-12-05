-- name: scheduler_outcome_event_count :one
SELECT count(*)
FROM control_plane.outbox_events
WHERE convert_from(payload, 'UTF8')::jsonb->>'eventName' = 'SCHEDULE_CHANGED'
  AND convert_from(payload, 'UTF8')::jsonb->>'aggregateRef' = $1
  AND convert_from(payload, 'UTF8')::jsonb->>'projectRef' = $2;
