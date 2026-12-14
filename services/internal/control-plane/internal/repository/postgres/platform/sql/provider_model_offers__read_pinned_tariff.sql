-- name: provider_model_offers__read_pinned_tariff :one
SELECT offer.spec
FROM control_plane.runtime_revisions revision
JOIN control_plane.provider_model_offer_revisions offer
  ON offer.organization_id = revision.organization_id AND offer.provider_account_id = revision.provider_account_id
  AND offer.model_id = revision.model
  AND offer.offer_ref = revision.safe_snapshot #>> '{modelTariffPin,ref}'
  AND offer.version::text = revision.safe_snapshot #>> '{modelTariffPin,version}'
  AND offer.plan_key = revision.safe_snapshot #>> '{modelTariffPin,plan}'
WHERE revision.organization_id = @organization_id::uuid
  AND revision.id = @revision_id::uuid AND revision.run_id = @run_id::uuid
  AND revision.generation = @generation::bigint
  AND NOT offer.archived;
