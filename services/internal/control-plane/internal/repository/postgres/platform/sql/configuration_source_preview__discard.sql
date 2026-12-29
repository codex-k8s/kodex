-- name: configuration_source_preview__discard :exec
DELETE FROM control_plane.integration_git_source_previews
WHERE organization_id=$1::uuid AND source_id=$2::uuid AND source_generation<=$3
  AND (NOT $4::boolean OR NOT (projection ? 'Entries'));
