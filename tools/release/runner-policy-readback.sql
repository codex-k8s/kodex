-- #1258: состояние перехода policy без credential, specification и пользовательского текста.
BEGIN TRANSACTION READ ONLY;
SET LOCAL statement_timeout = '10s';
-- Исключается только необратимо superseded snapshot без owner request/effect.
-- Drift одного pin, неизвестный owner и прежний external claim остаются blocker.
WITH promotion_candidates AS (
    SELECT artifact.id, COALESCE(
        artifact.admission_state = 'ACCEPTED' AND artifact.admission_verdict = 'ACCEPTED'
        AND artifact.promotion_state = 'PENDING' AND artifact.promotion_request_id IS NULL
        AND artifact.promoted_reference = '' AND artifact.promotion_fence = 0
        AND artifact.promotion_authority_generation = 0 AND artifact.promotion_claimant_workload IS NULL
        AND artifact.promotion_claim_token_sha256 IS NULL AND artifact.promotion_claim_expires_at IS NULL
        AND artifact.promotion_authorization_token_sha256 IS NULL AND artifact.promotion_authorization_expires_at IS NULL
        AND NOT EXISTS (SELECT 1 FROM control_plane.role_image_promotion_requests request
            WHERE request.image_artifact_id = artifact.id)
        AND artifact.spec_sha256 ~ '^[a-f0-9]{64}$' AND artifact.policy_sha256 ~ '^[a-f0-9]{64}$'
        AND artifact.policy_revision > 0 AND artifact.role_runtime_contract_revision > 0
        AND artifact.role_runtime_contract_sha256 ~ '^[a-f0-9]{64}$'
        AND artifact.manifest_digest ~ '^sha256:[a-f0-9]{64}$'
        AND artifact.provenance_sha256 ~ '^[a-f0-9]{64}$' AND artifact.immutable_build_sha256 ~ '^[a-f0-9]{64}$'
        AND artifact.sbom_sha256 ~ '^[a-f0-9]{64}$' AND artifact.vulnerability_evidence_sha256 ~ '^[a-f0-9]{64}$'
        AND artifact.signature_identity <> '' AND artifact.signature_sha256 ~ '^[a-f0-9]{64}$'
        AND artifact.admission_revision > 0 AND artifact.admission_receipt_sha256 ~ '^[a-f0-9]{64}$'
        AND artifact.admission_receipt_oci_manifest_digest ~ '^sha256:[a-f0-9]{64}$'
        AND artifact.version > 0 AND artifact.recipe_version > 0 AND artifact.recipe_generation > 0
        AND EXISTS (
            SELECT 1 FROM control_plane.role_image_recipes recipe
            JOIN control_plane.organizations organization ON organization.id = recipe.organization_id
            JOIN control_plane.image_builds build ON build.id = artifact.build_id
            WHERE recipe.id = artifact.recipe_id AND recipe.organization_id = artifact.organization_id
              AND recipe.project_id IS NOT DISTINCT FROM artifact.project_id
              AND recipe.scope_kind = artifact.scope_kind AND build.scope_kind = artifact.scope_kind
              AND ((artifact.scope_kind = 'ORGANIZATION' AND artifact.project_id IS NULL)
                  OR (artifact.scope_kind = 'PROJECT' AND artifact.project_id IS NOT NULL AND EXISTS (
                      SELECT 1 FROM control_plane.projects project
                      WHERE project.id = artifact.project_id AND project.organization_id = artifact.organization_id)))
              AND recipe.state = 'ACTIVE'
              AND recipe.version > artifact.recipe_version AND recipe.generation > artifact.recipe_generation
              AND recipe.spec_sha256 ~ '^[a-f0-9]{64}$' AND recipe.policy_sha256 ~ '^[a-f0-9]{64}$'
              AND recipe.policy_revision > 0 AND recipe.role_runtime_contract_revision > 0
              AND recipe.role_runtime_contract_sha256 ~ '^[a-f0-9]{64}$'
              AND build.organization_id = artifact.organization_id AND build.recipe_id = recipe.id
              AND build.project_id IS NOT DISTINCT FROM artifact.project_id
              AND build.stage = 'COMPLETED' AND build.version = artifact.build_version
              AND build.recipe_version = artifact.recipe_version AND build.recipe_generation = artifact.recipe_generation
              AND build.spec_sha256 = artifact.spec_sha256 AND build.attempt = artifact.build_attempt
              AND artifact.build_version > 0 AND artifact.build_attempt > 0
        ), false) AS superseded_unrequested
    FROM control_plane.image_artifacts artifact
    -- Начальный PENDING не означает promotion: admission PENDING/CLAIMED считается отдельно,
    -- REJECTED/FAILED без запроса/claim не имеет допуска к внешнему эффекту.
    WHERE (artifact.admission_state = 'ACCEPTED' AND artifact.promotion_state = 'PENDING')
       OR artifact.promotion_state IN ('CLAIMED', 'AUTHORIZED')
       OR artifact.admission_state IS NULL OR artifact.admission_state NOT IN ('PENDING', 'CLAIMED', 'ACCEPTED', 'REJECTED', 'FAILED')
       OR artifact.promotion_state IS NULL OR artifact.promotion_state NOT IN ('PENDING', 'CLAIMED', 'AUTHORIZED', 'PROMOTED', 'REJECTED')
       OR artifact.promotion_claimant_workload IS NOT NULL OR artifact.promotion_authority_generation > 0
       OR artifact.promotion_claim_token_sha256 IS NOT NULL OR artifact.promotion_claim_expires_at IS NOT NULL
       OR artifact.promotion_authorization_token_sha256 IS NOT NULL OR artifact.promotion_authorization_expires_at IS NOT NULL
       OR (artifact.promotion_state = 'PENDING' AND artifact.promotion_request_id IS NOT NULL)
       OR EXISTS (SELECT 1 FROM control_plane.role_image_promotion_requests request
           WHERE request.image_artifact_id = artifact.id
             AND (request.state IS NULL OR request.state NOT IN ('PROMOTED', 'FAILED')))
), published AS MATERIALIZED (
    SELECT a.id, concat_ws(':', a.id::text, a.manifest_digest, a.promoted_reference, a.policy_sha256, a.version::text) AS pin,
           encode(sha256(convert_to(to_jsonb(a)::text, 'UTF8')), 'hex') AS row_sha
    FROM control_plane.image_artifacts a
    WHERE a.promotion_state = 'PROMOTED'
), assistant AS (
    -- Та же область владельца, что у reconcileSystemAssistantRuntimeEnvironment.
    -- Передаём только отпечатки, счётчики и доказательство создания одной транзакцией.
    SELECT a.id, jsonb_build_object(
        'owner', encode(sha256(convert_to(jsonb_build_array(s.organization_id, g.id, g.role_definition_id,
            e.id, r.id, v.created_by)::text, 'UTF8')), 'hex'),
        'version', v.version_number, 'generation', r.generation, 'recipeVersion', r.version,
        'image', encode(sha256(convert_to(a.promoted_reference, 'UTF8')), 'hex'),
        'contract', a.role_runtime_contract_sha256, 'policy', a.policy_sha256, 'revision', a.policy_revision,
        'spec', a.spec_sha256, 'build', a.immutable_build_sha256,
        'provenance', a.provenance_sha256, 'evidence', a.signature_sha256,
        'created', COALESCE(
            a.version = 1 AND a.build_version = 1 AND a.build_attempt = 1 AND a.admission_revision = 1
            AND a.admission_receipt_oci_manifest_digest = a.manifest_digest AND a.promoted_at IS NOT NULL
            AND a.specification = jsonb_build_object(
                'BaseImageReference', split_part(a.promoted_reference, '@', 1), 'BaseImageDigest', a.manifest_digest,
                'SourceRef', 'platform-owned:default-role-image', 'SourceRevision', a.manifest_digest,
                'SourceSHA256', substr(a.manifest_digest, 8), 'ContextRef', a.promoted_reference,
                'ContextSHA256', substr(a.manifest_digest, 8), 'BuilderSHA256', a.role_runtime_contract_sha256,
                'FrontendSHA256', a.role_runtime_contract_sha256, 'InstallationBlock', '',
                'ToolchainSHA256', a.role_runtime_contract_sha256, 'EnvironmentKey', 'system-base',
                'PackageKeys', NULL, 'ToolKeys', NULL,
                'Platforms', jsonb_build_array(jsonb_build_object('OS', 'linux', 'Architecture', 'amd64', 'Variant', '')),
                'Packages', NULL, 'Tools', NULL, 'Dockerfile', 'FROM ' || a.promoted_reference || E'\n')
            AND a.sbom_sha256 = a.signature_sha256 AND a.vulnerability_evidence_sha256 = a.signature_sha256
            AND a.admission_receipt_sha256 = a.signature_sha256 AND a.promotion_readback_sha256 = a.signature_sha256
            AND a.admission_fence = 0 AND a.admission_authority_generation = 0 AND a.admission_claimant_workload IS NULL
            AND a.admission_claim_token_sha256 IS NULL AND a.admission_claim_expires_at IS NULL
            AND a.promotion_fence = 0 AND a.promotion_request_id IS NULL
            AND NOT EXISTS (SELECT 1 FROM control_plane.role_image_promotion_requests p WHERE p.image_artifact_id = a.id)
            AND b.version = 1 AND b.attempt = 1 AND b.maximum_attempts = 1 AND b.progress_percent = 100
            AND b.authority_generation = 0 AND b.fence = 0 AND b.claimant_workload IS NULL
            AND b.lease_token_sha256 IS NULL AND b.lease_expires_at IS NULL
            AND a.xmin = b.xmin AND a.xmin = r.xmin AND a.xmin = v.xmin
            AND EXISTS (SELECT 1 FROM control_plane.runtime_environment_versions parent
                JOIN control_plane.image_artifacts prior ON prior.id = parent.role_image_artifact_id
                WHERE parent.id = v.parent_version_id AND parent.environment_set_id = e.id
                  AND parent.version_number + 1 = v.version_number AND parent.organization_id = v.organization_id
                  AND parent.created_by = v.created_by AND prior.recipe_id = r.id
                  AND prior.signature_identity = 'platform-owned-bootstrap'
                  AND prior.recipe_generation + 1 = r.generation AND prior.organization_id = s.organization_id
                  AND prior.project_id IS NULL AND prior.promotion_state = 'PROMOTED')
            AND 1 = (SELECT count(*) FROM control_plane.audit_events audit
                JOIN control_plane.subjects actor ON actor.id = audit.actor_id AND actor.organization_id = s.organization_id
                WHERE audit.xmin = a.xmin AND audit.assistant_agent_id = g.id AND audit.organization_id = s.organization_id
                  AND audit.action = 'system_assistant.runtime_environment_reconciled' AND audit.outcome = 'SUCCEEDED'
                  AND audit.resource_kind = 'RUNTIME_ENVIRONMENT' AND audit.resource_ref = e.ref
                  AND audit.correlation_ref = 'bootstrap' AND actor.issuer = 'kodex-system' AND actor.active),
            false)
    ) AS proof
    FROM control_plane.assistant_runtime s
    JOIN control_plane.agents g ON g.id = s.agent_id AND g.organization_id = s.organization_id
    JOIN control_plane.agent_runtime_environment_bindings binding ON binding.agent_id = g.id
    JOIN control_plane.runtime_environment_sets e ON e.id = binding.environment_set_id AND e.organization_id = s.organization_id
    JOIN control_plane.runtime_environment_versions v ON v.id = e.current_version_id AND v.environment_set_id = e.id
    JOIN control_plane.image_artifacts a ON a.id = v.role_image_artifact_id AND a.organization_id = s.organization_id
    JOIN control_plane.role_image_recipes r ON r.id = a.recipe_id AND r.organization_id = s.organization_id
    JOIN control_plane.image_builds b ON b.id = a.build_id AND b.organization_id = s.organization_id
    WHERE s.stable_key = 'system-assistant' AND g.system_key = s.stable_key AND g.project_id IS NULL
      AND e.project_id IS NULL AND e.state = 'ACTIVE' AND v.organization_id = s.organization_id
      AND r.role_definition_id = g.role_definition_id AND r.name = 'i18n:SYSTEM_BASE_ROLE_IMAGE' AND r.state = 'ACTIVE'
      AND r.project_id IS NULL AND b.project_id IS NULL AND a.project_id IS NULL
      AND r.scope_kind = 'ORGANIZATION' AND b.scope_kind = r.scope_kind AND a.scope_kind = r.scope_kind
      AND r.active_image_artifact_id = a.id AND r.generation = a.recipe_generation AND r.version = a.recipe_version + 1
      AND b.recipe_id = r.id AND b.recipe_generation = r.generation AND b.recipe_version = a.recipe_version
      AND b.stage = 'COMPLETED' AND b.version = a.build_version AND b.attempt = a.build_attempt
      AND b.manifest_digest = a.manifest_digest AND b.staging_reference = a.promoted_reference
      AND a.staging_reference = a.promoted_reference AND split_part(a.promoted_reference, '@', 2) = a.manifest_digest
      AND b.provenance_sha256 = a.provenance_sha256 AND b.immutable_build_sha256 = a.immutable_build_sha256
      AND b.specification = a.specification AND a.specification = r.specification
      AND b.spec_sha256 = a.spec_sha256 AND a.spec_sha256 = r.spec_sha256
      AND a.admission_state = 'ACCEPTED' AND a.admission_verdict = 'ACCEPTED' AND a.promotion_state = 'PROMOTED'
      AND a.signature_identity = 'platform-owned-bootstrap' AND r.specification->>'SourceRef' = 'platform-owned:default-role-image'
      AND r.specification->>'EnvironmentKey' = 'system-base' AND r.specification->>'BaseImageDigest' = a.manifest_digest
      AND r.specification->>'ContextRef' = a.promoted_reference
      AND r.policy_revision = a.policy_revision AND r.policy_sha256 = a.policy_sha256
      AND r.role_runtime_contract_revision = 5 AND a.role_runtime_contract_revision = 5
      AND r.role_runtime_contract_sha256 = a.role_runtime_contract_sha256
), publication AS (
    SELECT count(*) AS total,
        encode(sha256(convert_to(COALESCE(string_agg(pin, E'\n' ORDER BY id), ''), 'UTF8')), 'hex') AS pins,
        encode(sha256(convert_to(COALESCE(string_agg(row_sha, '' ORDER BY id), ''), 'UTF8')), 'hex') AS records,
        encode(sha256(convert_to(COALESCE(string_agg(pin, E'\n' ORDER BY id)
            FILTER (WHERE id IS DISTINCT FROM (SELECT id FROM assistant)), ''), 'UTF8')), 'hex') AS prior_pins,
        encode(sha256(convert_to(COALESCE(string_agg(row_sha, '' ORDER BY id)
            FILTER (WHERE id IS DISTINCT FROM (SELECT id FROM assistant)), ''), 'UTF8')), 'hex') AS prior_records
    FROM published
)
SELECT jsonb_build_object(
    'at', clock_timestamp(),
    'openBuilds', (SELECT count(*) FROM control_plane.image_builds
        WHERE stage NOT IN ('COMPLETED', 'FAILED', 'CANCELLED', 'EXPIRED', 'DEAD_LETTER')),
    'pendingAdmissions', (SELECT count(*) FROM control_plane.image_artifacts
        WHERE admission_state IN ('PENDING', 'CLAIMED')),
    'pendingPromotions', (SELECT count(*) FROM promotion_candidates WHERE NOT superseded_unrequested),
    'supersededUnrequestedPromotions', (SELECT count(*) FROM promotion_candidates WHERE superseded_unrequested),
    'activeRuntimeRuns', (SELECT count(*) FROM control_plane.runs
        WHERE state IN ('QUEUED', 'RUNNING', 'CANCELLING')),
    'claimedRuntimeLeases', (SELECT count(*) FROM control_plane.runtime_leases WHERE state = 'CLAIMED'),
    'promotedArtifactCount', total, 'promotedPinsSHA256', pins, 'promotedRecordsSHA256', records,
    'priorPinsSHA256', prior_pins, 'priorRecordsSHA256', prior_records,
    'assistantBootstrap', (SELECT proof FROM assistant)
)::text FROM publication;
COMMIT;
