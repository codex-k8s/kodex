-- name: model_provider_route_installation :one
SELECT EXISTS (
    SELECT 1 FROM control_plane.owner_claim_contracts
    WHERE organization_id = @organization_id::uuid AND stable_key='installation-owner'
      AND state = 'CLAIMED' AND (subject_id = @actor_id::uuid OR @is_admin::boolean)
);
