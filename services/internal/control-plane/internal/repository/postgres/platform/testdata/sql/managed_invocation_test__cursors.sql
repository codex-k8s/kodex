-- name: managed_invocation_test__cursors :one
SELECT k.xmin::text, s.xmin::text, k.after_ref, s.after_ref
FROM control_plane.kubernetes_invocation_claim_cursors k
JOIN control_plane.ssh_invocation_claim_cursors s USING (organization_id)
WHERE k.organization_id = @organization_id::uuid;
