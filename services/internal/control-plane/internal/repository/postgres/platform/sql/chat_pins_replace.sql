-- name: chat_pins_replace :one
INSERT INTO control_plane.chat_pins (organization_id, subject_id, version, items, last_idempotency_key, last_request_sha256)
VALUES (@organization_id::uuid, @subject_id::uuid, @expected_version::bigint + 1, @items::jsonb, @idempotency_key, @request_sha256)
ON CONFLICT (organization_id, subject_id) DO UPDATE
SET version = EXCLUDED.version,
    items = EXCLUDED.items,
    last_idempotency_key = EXCLUDED.last_idempotency_key,
    last_request_sha256 = EXCLUDED.last_request_sha256,
    updated_at = clock_timestamp()
WHERE chat_pins.version = @expected_version::bigint
RETURNING version
