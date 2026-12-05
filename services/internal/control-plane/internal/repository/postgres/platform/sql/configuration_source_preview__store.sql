-- name: configuration_source_preview__store :exec
INSERT INTO control_plane.integration_git_source_previews
    (work_ref,source_id,organization_id,source_generation,commit_sha,raw_content,raw_content_sha256,canonical_content_sha256,projection)
VALUES ($1,$2::uuid,$3::uuid,$4,$5,$6,$7,$8,$9::jsonb);
