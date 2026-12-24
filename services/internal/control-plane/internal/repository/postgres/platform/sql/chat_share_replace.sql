-- name: chat_share_replace :one
INSERT INTO control_plane.chat_shares(organization_id,session_id,author_id,version,audience,recipients,last_request_sha256,last_idempotency_key)
VALUES (@organization_id::uuid,@session_id::uuid,@actor_id::uuid,@version::bigint+1,@audience,@recipients::text[],@digest,@key)
ON CONFLICT (organization_id,session_id) DO UPDATE SET
  audience=EXCLUDED.audience, recipients=EXCLUDED.recipients, version=EXCLUDED.version,
  last_request_sha256=EXCLUDED.last_request_sha256,last_idempotency_key=EXCLUDED.last_idempotency_key,updated_at=clock_timestamp()
WHERE chat_shares.version=@version AND chat_shares.author_id=EXCLUDED.author_id
RETURNING version
