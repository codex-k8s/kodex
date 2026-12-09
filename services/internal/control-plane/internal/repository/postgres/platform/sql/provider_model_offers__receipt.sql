-- name: provider_model_offers__receipt :one
SELECT offer_ref, model_id, plan_key, version, archived, spec, catalog_provider_id, catalog_digest, created_at, request_digest
FROM control_plane.provider_model_offer_revisions
WHERE organization_id = @organization_id::uuid AND provider_account_id = @account_id::uuid
  AND actor_id = @actor_id::uuid AND idempotency_key = @idempotency_key;
