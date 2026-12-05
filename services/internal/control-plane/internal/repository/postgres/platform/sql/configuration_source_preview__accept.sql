-- name: configuration_source_preview__accept :exec
UPDATE control_plane.managed_configuration_git_sources
SET preview_configuration_version=NULL, state='READY',
    accepted_commit_sha=$4, accepted_raw_content=$5, accepted_content_sha256=$6,
    accepted_revision_id=$7::uuid, synced_at=clock_timestamp()
WHERE organization_id=$1::uuid AND id=$2::uuid AND generation=$3
    AND state='PREVIEW_READY' AND preview_configuration_version IS NOT NULL;
