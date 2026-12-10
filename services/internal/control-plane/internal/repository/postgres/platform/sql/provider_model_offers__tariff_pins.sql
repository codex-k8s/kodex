-- name: provider_model_offers__tariff_pins :many
SELECT offer_ref, version, plan_key
FROM (
    SELECT DISTINCT ON (plan_key) offer_ref, version, plan_key, archived
    FROM control_plane.provider_model_offer_revisions
    WHERE organization_id = @organization_id::uuid AND provider_account_id = @account_id::uuid
      AND model_id = @model_id
    ORDER BY plan_key, version DESC
) exact_plans
WHERE NOT archived
LIMIT 2;
