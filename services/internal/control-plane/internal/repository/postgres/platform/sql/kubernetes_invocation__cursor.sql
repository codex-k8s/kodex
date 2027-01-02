-- name: kubernetes_invocation__cursor :one
WITH held AS (
    SELECT after_created_at, after_ref
    FROM control_plane.kubernetes_invocation_claim_cursors
    WHERE organization_id = @organization_id::uuid
    FOR UPDATE SKIP LOCKED
), fresh AS (
    INSERT INTO control_plane.kubernetes_invocation_claim_cursors (organization_id)
    SELECT @organization_id::uuid
    WHERE NOT EXISTS (
        SELECT 1 FROM control_plane.kubernetes_invocation_claim_cursors
        WHERE organization_id = @organization_id::uuid
    )
    ON CONFLICT (organization_id) DO NOTHING
    RETURNING after_created_at, after_ref
)
SELECT after_created_at, after_ref FROM held
UNION ALL
SELECT after_created_at, after_ref FROM fresh;
