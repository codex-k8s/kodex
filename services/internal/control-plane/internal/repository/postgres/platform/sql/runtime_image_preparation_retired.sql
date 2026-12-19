-- name: runtime_image_preparation_retired :one
SELECT EXISTS(
    SELECT FROM control_plane.runtime_image_preparations
    WHERE organization_id = @organization_id::uuid AND ref = @ref
      AND state IN ('REPLACED','FAILED','CANCELLED','SUSPENDED')
);
