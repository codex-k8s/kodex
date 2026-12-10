-- name: provider_model_offers__insert :one
INSERT INTO control_plane.provider_model_offer_revisions (
    organization_id, provider_account_id, actor_id, offer_ref, model_id, plan_key, version, archived,
    spec, catalog_provider_id, catalog_digest, request_digest, idempotency_key
)
SELECT @organization_id::uuid, @account_id::uuid, @actor_id::uuid, @offer_ref, @model_id, @plan_key, @version, @archived,
       @spec::jsonb, @catalog_provider_id, @catalog_digest, @request_digest, @idempotency_key
WHERE @version::integer > 1 OR (
    SELECT count(*) < 128
    FROM control_plane.provider_model_offer_revisions
    WHERE organization_id = @organization_id::uuid AND provider_account_id = @account_id::uuid AND version = 1
)
RETURNING created_at;
