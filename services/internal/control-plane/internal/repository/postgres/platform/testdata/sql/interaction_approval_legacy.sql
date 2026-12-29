-- name: interaction_approval_legacy :exec
UPDATE control_plane.interaction_deliveries
SET template_data = jsonb_build_object('artifactCount',17,'state','SUCCEEDED','result','Private result') || template_data
WHERE ref=$1;
