-- name: configuration_source_preview__detach :exec
UPDATE control_plane.managed_configuration_git_sources
SET preview_configuration_version=NULL, generation=generation+1, state='DETACHED', failure_code=''
WHERE organization_id=$1::uuid AND id=$2::uuid AND generation=$3 AND preview_configuration_version IS NOT NULL;
