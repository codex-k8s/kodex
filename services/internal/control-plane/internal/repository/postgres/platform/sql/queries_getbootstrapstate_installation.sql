-- name: queries_getbootstrapstate_installation :one
SELECT bootstrapped_at, onboarding_completed_at FROM control_plane.installation WHERE singleton
