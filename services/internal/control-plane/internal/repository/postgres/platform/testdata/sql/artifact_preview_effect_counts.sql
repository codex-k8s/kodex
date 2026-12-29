-- name: artifact_preview_effect_counts :one
SELECT
    (SELECT CASE WHEN bool_and(grant_row.consumed_at IS NOT NULL AND grant_row.consumed_at=grant_row.issued_at
                             AND grant_row.expires_at=grant_row.issued_at + interval '1 minute'
                             AND grant_row.revision_id IS NOT NULL) IS FALSE THEN -1 ELSE count(*) END
     FROM control_plane.artifact_download_grants grant_row
     JOIN control_plane.artifact_heads artifact ON artifact.id=grant_row.artifact_id
     WHERE artifact.ref=ANY($1::text[]) AND grant_row.purpose='PREVIEW'),
    (SELECT count(*) FROM control_plane.audit_events audit
     WHERE audit.resource_kind='ARTIFACT' AND audit.resource_ref=ANY($1::text[]) AND audit.action='artifact.preview');
