-- name: artifacts_downloadartifact_insert_download_grant :one
-- Разрешение используется внутри этой же команды. Отдельный UPDATE своей
-- строки создавал конфликты предикатных блокировок между разными файлами.
WITH g AS MATERIALIZED (
    SELECT @organization_id::uuid AS organization_id,
           NULLIF(@project_id, '')::uuid AS project_id,
           @artifact_id::uuid AS artifact_id,
           @revision_id::uuid AS revision_id,
           @artifact_version::bigint AS artifact_version,
           @subject_id::uuid AS subject_id,
           clock_timestamp() AS issued_at
)
INSERT INTO control_plane.artifact_download_grants(
    ref, organization_id, project_id, artifact_id, revision_id, artifact_version,
    subject_id, purpose, issued_at, expires_at, consumed_at
)
SELECT @grant_ref, g.organization_id, g.project_id, g.artifact_id, g.revision_id, g.artifact_version,
       g.subject_id, @purpose, g.issued_at, g.issued_at + interval '1 minute', g.issued_at
FROM g
WHERE EXISTS (
      SELECT 1
      FROM control_plane.artifact_history ar
      WHERE ar.id = g.artifact_id
        AND ar.organization_id = g.organization_id
        AND ar.project_id IS NOT DISTINCT FROM g.project_id
        AND ar.revision_id = g.revision_id
        AND ar.version = g.artifact_version
        AND ar.scan_state IN ('CLEAN','NOT_SCANNED')
        AND ar.lifecycle_state = 'ACTIVE'
        AND EXISTS (
            SELECT 1 FROM control_plane.catalog_access_targets target
            WHERE target.organization_id=ar.organization_id AND target.kind='ARTIFACT' AND target.id=ar.id
              AND control_plane.catalog_resource_visible(ar.organization_id,g.subject_id,'artifact.view',target.kind,
                  target.id,target.project_id,target.owner_id,target.related_ids,transaction_timestamp())
              AND control_plane.catalog_resource_visible(ar.organization_id,g.subject_id,'artifact.download',target.kind,
                  target.id,target.project_id,target.owner_id,target.related_ids,transaction_timestamp())
        )
  )
RETURNING ref, consumed_at;
