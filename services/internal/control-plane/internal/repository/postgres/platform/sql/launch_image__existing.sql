-- name: launch_image__existing :one
-- Даже завершённая или отменённая сборка того же входа исключает
-- автоматическую повторную постановку. Отдельная команда имеет свою политику.
SELECT COALESCE(latest.stage,''), COALESCE(latest.artifact_ref,''), EXISTS (
    SELECT 1 FROM control_plane.image_builds build
    WHERE build.organization_id=@organization_id::uuid AND build.recipe_id=@recipe_id::uuid
      AND build.stage NOT IN ('COMPLETED','CANCELLED','DEAD_LETTER')
) OR EXISTS (
    SELECT 1 FROM control_plane.role_image_promotion_requests promotion
    WHERE promotion.organization_id=@organization_id::uuid AND promotion.recipe_id=@recipe_id::uuid
      AND promotion.state IN ('QUEUED','PROMOTING')
) OR EXISTS (
    SELECT 1 FROM control_plane.image_artifacts artifact
    WHERE artifact.organization_id=@organization_id::uuid AND artifact.recipe_id=@recipe_id::uuid
      AND artifact.admission_state IN ('PENDING','CLAIMED')
)
FROM (VALUES (1)) anchor(n)
LEFT JOIN LATERAL (
    SELECT build.stage, artifact.ref AS artifact_ref
    FROM control_plane.image_builds build
    LEFT JOIN control_plane.image_artifacts artifact
      ON artifact.build_id=build.id AND artifact.organization_id=build.organization_id
     AND artifact.recipe_id=build.recipe_id AND artifact.immutable_build_sha256=build.immutable_build_sha256
    WHERE build.organization_id=@organization_id::uuid AND build.recipe_id=@recipe_id::uuid
      AND build.recipe_generation=@generation AND build.immutable_build_sha256=@input_digest
    ORDER BY build.created_at DESC,build.id DESC LIMIT 1
) latest ON true;
