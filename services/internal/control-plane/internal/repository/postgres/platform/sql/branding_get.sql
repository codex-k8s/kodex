-- name: branding_get :one
SELECT branding_display_name, branding_logo_png, branding_version
FROM control_plane.organizations
WHERE id = $1;
