-- name: provider_model_offers__list :many
SELECT DISTINCT ON (offer_ref)
    offer_ref, model_id, plan_key, version, archived, spec, catalog_provider_id, catalog_digest, created_at, request_digest
FROM control_plane.provider_model_offer_revisions
WHERE organization_id = @organization_id::uuid AND provider_account_id = @account_id::uuid
ORDER BY offer_ref, version DESC
LIMIT 129;
