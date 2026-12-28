-- name: chat_room_file_event :one
SELECT data->>'eventName', COALESCE(data->>'projectRef',''), data->>'aggregateRef',
       data->'data'->>'kind', data::text
FROM (
  SELECT convert_from(payload,'UTF8')::jsonb AS data
  FROM control_plane.outbox_events
  WHERE ordering_key='platform:' || $1::text AND sequence=$2
) event
