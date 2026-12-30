-- name: runtime_catalog__native_model_compatible :one
SELECT NOT EXISTS (
 SELECT 1 FROM control_plane.session_storage storage
 LEFT JOIN control_plane.runtime_revisions revision
   ON revision.id = storage.runtime_revision_id
  AND revision.organization_id = storage.organization_id
  AND revision.session_id = storage.session_id
 LEFT JOIN control_plane.session_turns prior ON prior.id=revision.turn_id AND prior.session_id=revision.session_id
   AND prior.organization_id=revision.organization_id AND prior.run_id=revision.run_id
 LEFT JOIN LATERAL control_plane.session_model_binding(storage.organization_id,storage.session_id) active ON true
 WHERE storage.organization_id = $1::uuid AND storage.session_id = $2::uuid
   AND storage.native_checkpoint IS NOT NULL
   AND NOT COALESCE(active.user_selected AND active.first_turn>prior.turn_number
       AND active.fixed_model=$3 AND active.fixed_profile=$4, false)
   AND (revision.safe_snapshot->>'runtimeModel' IS DISTINCT FROM $3
     OR revision.safe_snapshot->>'runtimeKey' IS DISTINCT FROM $4)
);
