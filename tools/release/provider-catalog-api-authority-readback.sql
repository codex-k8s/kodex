BEGIN READ ONLY;
SET LOCAL statement_timeout = '5s';
SET LOCAL lock_timeout = '1s';
SET LOCAL idle_in_transaction_session_timeout = '5s';
WITH observed AS MATERIALIZED (
    SELECT internal_rpc_authority.authority_rotation_status() AS status
), head AS (
    SELECT source_revision, source_digest_sha256, policy_revision, predecessor_revision,
           predecessor_digest_sha256, publication_intent_id, snapshot_compact_jws
    FROM internal_rpc_authority.authority_snapshot_history ORDER BY source_revision DESC LIMIT 1
)
SELECT jsonb_build_object(
    'status', observed.status,
    'signedHeadMatches', COALESCE(head.source_revision = (observed.status->>'sourceRevision')::bigint
      AND head.source_digest_sha256 = observed.status->>'sourceDigestSHA256'
      AND head.publication_intent_id = (observed.status->>'intentId')::uuid
      AND head.snapshot_compact_jws <> '' AND head.policy_revision = 125, false),
    'genesisOnly', COALESCE(head.source_revision = 1 AND head.predecessor_revision = 0
      AND head.predecessor_digest_sha256 = repeat('0',64)
      AND (SELECT count(*) FROM internal_rpc_authority.authority_rotation_intents) = 1
      AND NOT EXISTS (SELECT 1 FROM internal_rpc_authority.authority_rotation_operations),false),
    'fenceAllows', internal_rpc_authority.runtime_restore_fence_allows_work()
)
FROM observed LEFT JOIN head ON true;
ROLLBACK;
