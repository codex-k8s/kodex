SELECT event.payload->>'eventName',
       event.payload->>'projectRef',
       event.payload#>>'{data,kind}',
       (event.payload->>'aggregateVersion')::bigint
FROM control_plane.outbox_events AS item
CROSS JOIN LATERAL (SELECT convert_from(item.payload, 'UTF8')::jsonb AS payload) AS event
WHERE event.payload->>'aggregateRef' = $1
  AND event.payload->>'eventName' IN ('PROJECT_CHANGED', 'PROJECT_METADATA_CHANGED')
ORDER BY item.sequence;
