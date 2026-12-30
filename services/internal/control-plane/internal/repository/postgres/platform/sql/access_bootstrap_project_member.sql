-- name: access_bootstrap_project_member :one
INSERT INTO control_plane.application_roles (ref, organization_id, stable_key, kind, created_by)
SELECT @ref, organization_id, 'PROJECT_MEMBER', 'SYSTEM', id
FROM control_plane.subjects
WHERE ref = 'sys_platform' AND issuer = 'kodex-system' AND kind = 'SERVICE'
ON CONFLICT (organization_id, stable_key) WHERE stable_key IS NOT NULL DO NOTHING
RETURNING id::text, organization_id::text, created_by::text
