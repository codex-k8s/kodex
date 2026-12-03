-- name: branding_update :one
UPDATE control_plane.organizations
SET branding_display_name = $2, branding_logo_png = $3, branding_version = branding_version + 1
WHERE id = $1 AND branding_version = $4
RETURNING branding_version;
