WITH events AS (
    SELECT subject, ordering_key, sequence, convert_from(payload, 'UTF8')::jsonb AS body
    FROM control_plane.outbox_events
    WHERE subject LIKE 'control_plane.platform.%.events'
)
SELECT COALESCE(array_agg((body->>'aggregateVersion')::bigint ORDER BY sequence), ARRAY[]::bigint[]),
       COALESCE(bool_and(
           subject = 'control_plane.platform.' || (body->>'organizationRef') || '.events'
           AND ordering_key = 'platform:' || (body->>'organizationRef')
           AND body->>'aggregateRef' = body->>'organizationRef'
           AND NOT (body ? 'projectRef')
           AND body->'data' = '{"kind":"INSTALLATION_MAINTENANCE","safeSummary":"i18n:INSTALLATION_MAINTENANCE_CHANGED"}'::jsonb
       ), TRUE)
FROM events
WHERE body->>'eventName' = 'INSTALLATION_MAINTENANCE_CHANGED';
