-- name: role_images_get_supply_work_availability :one
SELECT
  (EXISTS (
    SELECT 1
    FROM control_plane.image_artifacts artifact
    WHERE artifact.organization_id = @organization_id::uuid
      AND artifact.policy_revision = @policy_revision
      AND artifact.policy_sha256 = @policy_sha256
      AND (
        (artifact.admission_state = 'PENDING'
  AND EXISTS (
    SELECT 1 FROM control_plane.role_image_recipes recipe
    JOIN control_plane.image_builds build ON build.id = artifact.build_id
    WHERE recipe.id = artifact.recipe_id AND recipe.organization_id = artifact.organization_id
      AND recipe.project_id IS NOT DISTINCT FROM artifact.project_id AND recipe.state = 'ACTIVE'
      AND recipe.version = artifact.recipe_version AND recipe.generation = artifact.recipe_generation
      AND recipe.spec_sha256 = artifact.spec_sha256
      AND recipe.policy_revision = artifact.policy_revision AND recipe.policy_sha256 = artifact.policy_sha256
      AND recipe.role_runtime_contract_revision = artifact.role_runtime_contract_revision
      AND recipe.role_runtime_contract_sha256 = artifact.role_runtime_contract_sha256
      AND build.organization_id = artifact.organization_id AND build.recipe_id = artifact.recipe_id
      AND build.stage = 'COMPLETED' AND build.attempt = artifact.build_attempt
      AND build.id = (SELECT latest.id FROM control_plane.image_builds latest
        WHERE latest.organization_id = artifact.organization_id AND latest.recipe_id = artifact.recipe_id
        ORDER BY latest.created_at DESC, latest.updated_at DESC, latest.attempt DESC, latest.ref DESC LIMIT 1)
  )
        )
        OR (artifact.admission_state = 'CLAIMED' AND artifact.admission_claim_expires_at <= clock_timestamp())
      )
  ) OR EXISTS (
    SELECT 1
    FROM control_plane.image_artifacts artifact
    WHERE artifact.organization_id = @organization_id::uuid
      AND artifact.admission_state IN ('PENDING', 'CLAIMED')
      AND (artifact.policy_revision <> @policy_revision OR artifact.policy_sha256 <> @policy_sha256)
  ) OR (@application_enabled::boolean AND EXISTS (
    SELECT 1 FROM control_plane.integration_invocations release
    WHERE release.organization_id=@organization_id::uuid AND release.state='SUCCEEDED'
      AND release.application_state='ADMISSION_PENDING'
      AND release.application_input->>'policySha256'=@policy_sha256
      AND (release.application_input->>'policyVersion')::bigint=@policy_revision
      AND control_plane.runtime_execution_before_deadline(release.organization_id,release.run_id)
  ))) AS admission_available,
  (EXISTS (
    SELECT 1
    FROM control_plane.image_artifacts artifact
    JOIN control_plane.role_image_promotion_requests request
      ON request.id = artifact.promotion_request_id
    JOIN control_plane.role_image_recipes recipe
      ON recipe.id = artifact.recipe_id
    WHERE artifact.organization_id = @organization_id::uuid
      AND artifact.admission_state = 'ACCEPTED'
      AND artifact.admission_verdict = 'ACCEPTED'
      AND artifact.promoted_reference = ''
      AND artifact.manifest_digest ~ '^sha256:[a-f0-9]{64}$'
      AND artifact.provenance_sha256 ~ '^[a-f0-9]{64}$'
      AND artifact.immutable_build_sha256 ~ '^[a-f0-9]{64}$'
      AND artifact.sbom_sha256 ~ '^[a-f0-9]{64}$'
      AND artifact.vulnerability_evidence_sha256 ~ '^[a-f0-9]{64}$'
      AND artifact.signature_identity <> ''
      AND artifact.signature_sha256 ~ '^[a-f0-9]{64}$'
      AND artifact.admission_revision > 0
      AND artifact.admission_receipt_sha256 ~ '^[a-f0-9]{64}$'
      AND artifact.admission_receipt_oci_manifest_digest ~ '^sha256:[a-f0-9]{64}$'
      AND request.organization_id = artifact.organization_id
      AND request.image_artifact_id = artifact.id
      AND request.expected_provenance_sha256 = artifact.provenance_sha256
      AND request.manifest_digest = artifact.manifest_digest
      AND request.receipt_sha256 ~ '^[a-f0-9]{64}$'
      AND recipe.organization_id = artifact.organization_id
      AND recipe.project_id IS NOT DISTINCT FROM artifact.project_id
      AND recipe.state = 'ACTIVE'
      AND recipe.version = artifact.recipe_version
      AND recipe.generation = artifact.recipe_generation
      AND recipe.spec_sha256 = artifact.spec_sha256
      AND recipe.policy_revision = artifact.policy_revision
      AND recipe.policy_sha256 = artifact.policy_sha256
      AND recipe.role_runtime_contract_revision = artifact.role_runtime_contract_revision
      AND recipe.role_runtime_contract_sha256 = artifact.role_runtime_contract_sha256
      AND (
        (request.state = 'QUEUED' AND artifact.promotion_state = 'PENDING')
        OR (request.state = 'PROMOTING' AND artifact.promotion_state = 'CLAIMED'
          AND artifact.promotion_claim_expires_at <= clock_timestamp())
        OR (request.state = 'PROMOTING' AND artifact.promotion_state = 'AUTHORIZED'
          AND artifact.promotion_authorization_expires_at <= clock_timestamp())
      )
  ) OR (@application_enabled::boolean AND EXISTS (
    SELECT 1 FROM control_plane.integration_invocations release
    WHERE release.organization_id=@organization_id::uuid AND release.state='SUCCEEDED'
      AND release.application_state='PROMOTION_PENDING'
      AND release.application_input->>'policySha256'=@policy_sha256
      AND (release.application_input->>'policyVersion')::bigint=@policy_revision
      AND control_plane.runtime_execution_before_deadline(release.organization_id,release.run_id)
  ))) AS promotion_available
