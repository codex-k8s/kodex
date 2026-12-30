-- name: instruction__realtime_events :one
WITH events AS (
    SELECT sequence, convert_from(payload, 'UTF8')::jsonb AS event
    FROM control_plane.outbox_events
), selected AS (
    SELECT sequence, event
    FROM events
    WHERE event->>'aggregateRef' = $1
      AND event->>'eventName' IN ('AGENT_CHANGED', 'AGENT_INSTRUCTIONS_DRAFT_CHANGED', 'INSTRUCTIONS_PUBLISHED')
)
SELECT (SELECT count(*) FROM selected), event->>'eventName', event->'data'->>'kind',
       COALESCE(event->>'projectRef', ''), (event->>'aggregateVersion')::bigint
FROM (SELECT 1) AS counter
LEFT JOIN (SELECT event FROM selected ORDER BY sequence DESC LIMIT 1) AS latest ON true;
