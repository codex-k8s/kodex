-- name: configuration_source_preview__catalog :one
SELECT preview.work_ref,preview.commit_sha,preview.raw_content,preview.raw_content_sha256,preview.canonical_content_sha256,preview.projection,
       work.input_snapshot,work.input_sha256,work.source_generation
FROM control_plane.integration_git_source_previews preview
JOIN control_plane.managed_configuration_source_work work
  ON work.ref=preview.work_ref AND work.source_id=preview.source_id AND work.organization_id=preview.organization_id
 AND work.source_generation=preview.source_generation
WHERE preview.organization_id=$1::uuid AND preview.source_id=$2::uuid AND preview.source_generation<=$3
  AND work.state='COMPLETED' AND preview.projection ? 'Entries'
ORDER BY preview.source_generation DESC LIMIT 1;
