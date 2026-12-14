-- +goose Up
SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '60s';
SET LOCAL ROLE control_plane_owner;

ALTER TABLE control_plane.provider_account_verifications
    ADD COLUMN probe_model_id text NOT NULL DEFAULT '',
    ADD COLUMN probe_configuration_digest text NOT NULL DEFAULT '',
    ADD CONSTRAINT provider_verification_probe_binding_check CHECK (
        (probe_model_id = '' AND probe_configuration_digest = '')
        OR (probe_model_id ~ '^[A-Za-z0-9._:/-]{1,128}$' AND probe_configuration_digest ~ '^[a-f0-9]{64}$')
    ),
    DROP CONSTRAINT provider_account_verifications_safe_reason_check,
    ADD CONSTRAINT provider_account_verifications_safe_reason_check CHECK (safe_reason IN (
        'VERIFICATION_PENDING', 'CREDENTIAL_REACHABILITY_VERIFIED',
        'CREDENTIAL_VERIFICATION_FAILED', 'VERIFICATION_SOURCE_CHANGED',
        'MODEL_PROBE_VERIFIED', 'MODEL_PROBE_FAILED'));

ALTER TABLE control_plane.provider_model_catalog_observations
    DROP CONSTRAINT provider_model_catalog_observations_source_check,
    ADD CONSTRAINT provider_model_catalog_observations_source_check CHECK (source IN ('REMOTE_API', 'REMOTE_CODEX', 'MODEL_PROBE', ''));

CREATE INDEX provider_verification_latest_probe
    ON control_plane.provider_account_verifications(provider_account_id, probe_model_id, requested_at DESC, id DESC)
    WHERE probe_model_id <> '' AND state <> 'PENDING';

-- +goose StatementBegin
CREATE FUNCTION control_plane.protect_provider_model_probe_binding() RETURNS trigger LANGUAGE plpgsql
SET search_path = pg_catalog AS $$
BEGIN
    IF OLD.probe_model_id IS DISTINCT FROM NEW.probe_model_id
       OR OLD.probe_configuration_digest IS DISTINCT FROM NEW.probe_configuration_digest
       OR (OLD.probe_model_id <> '' AND (
           OLD.ref IS DISTINCT FROM NEW.ref
           OR OLD.organization_id IS DISTINCT FROM NEW.organization_id
           OR OLD.provider_account_id IS DISTINCT FROM NEW.provider_account_id
           OR OLD.account_version IS DISTINCT FROM NEW.account_version
           OR OLD.provider_credential_revision_id IS DISTINCT FROM NEW.provider_credential_revision_id
           OR OLD.requested_by IS DISTINCT FROM NEW.requested_by
           OR (OLD.model_catalog_task_id IS NOT NULL AND OLD.model_catalog_task_id IS DISTINCT FROM NEW.model_catalog_task_id)
           OR OLD.state <> 'PENDING')) THEN
        RAISE EXCEPTION 'provider model probe binding is immutable';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER protect_provider_model_probe_binding BEFORE UPDATE ON control_plane.provider_account_verifications
    FOR EACH ROW EXECUTE FUNCTION control_plane.protect_provider_model_probe_binding();

-- +goose StatementBegin
CREATE FUNCTION control_plane.provider_effective_model_catalog(
    tenant_id uuid, account_id uuid, account_version bigint, authority_version bigint, credential_id uuid, configuration_digest text
) RETURNS TABLE (
    observation_ref text, state text, observed_at timestamptz, expires_at timestamptz, source text, failure text, models jsonb,
    content_digest text, remote_observed_at timestamptz, remote_expires_at timestamptz
) LANGUAGE sql STABLE SECURITY INVOKER SET search_path = pg_catalog AS $$
    WITH latest AS (
        SELECT event.*, event.account_version BETWEEN authority_version AND provider_effective_model_catalog.account_version
               AND event.provider_credential_revision_id IS NOT DISTINCT FROM credential_id AS current
        FROM control_plane.provider_model_catalog_observations event
        WHERE event.organization_id = tenant_id AND event.provider_account_id = account_id
          AND NOT EXISTS (SELECT 1 FROM control_plane.provider_account_verifications attempt
              WHERE attempt.model_catalog_task_id = event.task_id AND attempt.probe_model_id <> '')
        ORDER BY event.created_at DESC, event.id DESC LIMIT 1
    ), last_success AS (
        SELECT event.content_digest, event.models FROM control_plane.provider_model_catalog_observations event
        WHERE event.organization_id = tenant_id AND event.provider_account_id = account_id
          AND event.failure = 'NONE' AND event.source IN ('REMOTE_API', 'REMOTE_CODEX')
        ORDER BY event.created_at DESC, event.id DESC LIMIT 1
    ), remote AS (
        SELECT latest.* FROM latest
        WHERE latest.current AND latest.failure = 'NONE' AND latest.expires_at > statement_timestamp()
    ), newest_probes AS (
        SELECT DISTINCT ON (attempt.probe_model_id) attempt.probe_model_id, attempt.state, attempt.model_catalog_task_id
        FROM control_plane.provider_account_verifications attempt
        WHERE attempt.organization_id = tenant_id AND attempt.provider_account_id = account_id
          AND attempt.account_version = provider_effective_model_catalog.account_version
          AND attempt.provider_credential_revision_id = credential_id
          AND attempt.probe_configuration_digest = configuration_digest
          AND attempt.probe_model_id <> '' AND attempt.state <> 'PENDING'
        ORDER BY attempt.probe_model_id, attempt.requested_at DESC, attempt.id DESC
    ), probes AS (
        SELECT min(event.observed_at) AS observed_at, min(event.expires_at) AS expires_at,
               min(event.id::text) AS observation_ref,
               jsonb_agg(event.models->0 ORDER BY newest_probes.probe_model_id) AS models,
               jsonb_agg(event.content_digest ORDER BY newest_probes.probe_model_id) AS digests
        FROM newest_probes
        JOIN control_plane.provider_model_catalog_observations event ON event.task_id = newest_probes.model_catalog_task_id
          AND event.organization_id = tenant_id AND event.provider_account_id = account_id
        WHERE newest_probes.state = 'VERIFIED' AND event.source = 'MODEL_PROBE' AND event.failure = 'NONE'
          AND event.expires_at > statement_timestamp()
    ), remote_in_active_configuration AS (
        SELECT COALESCE(jsonb_agg(entry.model ORDER BY entry.position), '[]'::jsonb) AS models
        FROM remote CROSS JOIN probes
        CROSS JOIN LATERAL jsonb_array_elements(remote.models) WITH ORDINALITY AS entry(model, position)
        WHERE NOT COALESCE(probes.models @> jsonb_build_array(jsonb_build_object('id', entry.model->>'id')), false)
          AND EXISTS (
            SELECT 1
            FROM control_plane.provider_accounts bound
            JOIN control_plane.provider_definitions definition ON definition.stable_key = bound.definition_key
            CROSS JOIN LATERAL jsonb_array_elements(definition.capabilities#>'{modelProvider,models}') AS allowed(model)
            WHERE bound.organization_id = tenant_id AND bound.id = account_id
              AND definition.capabilities->>'configurationDigest' = configuration_digest
              AND allowed.model->>'id' = entry.model->>'id'
        )
    ) SELECT COALESCE(remote.id::text, probes.observation_ref, latest.id::text, ''),
        CASE WHEN probes.models IS NOT NULL THEN 'READY'
             WHEN NOT COALESCE(latest.current, false) THEN 'PENDING'
             WHEN latest.failure <> 'NONE' THEN 'FAILED'
             WHEN latest.expires_at <= statement_timestamp() THEN 'EXPIRED' ELSE 'READY' END,
        CASE WHEN probes.models IS NOT NULL THEN LEAST(remote.observed_at, probes.observed_at) ELSE latest.observed_at END,
        CASE WHEN probes.models IS NOT NULL THEN LEAST(remote.expires_at, probes.expires_at) ELSE latest.expires_at END,
        CASE WHEN probes.models IS NULL THEN COALESCE(latest.source, '')
             WHEN remote.id IS NULL THEN 'MODEL_PROBE' ELSE 'COMBINED' END,
        CASE WHEN probes.models IS NULL THEN COALESCE(latest.failure, '') ELSE 'NONE' END,
        CASE WHEN probes.models IS NOT NULL THEN remote_in_active_configuration.models || probes.models
             WHEN remote.id IS NOT NULL AND configuration_digest <> '' THEN remote_in_active_configuration.models
             ELSE COALESCE(last_success.models, '[]'::jsonb) END,
        CASE WHEN probes.models IS NULL THEN COALESCE(last_success.content_digest, '')
             ELSE encode(sha256(convert_to(jsonb_build_object('remote', COALESCE(remote.content_digest, ''),
                    'configuration', configuration_digest, 'models', probes.digests)::text, 'UTF8')), 'hex') END,
        remote.observed_at, remote.expires_at
    FROM probes CROSS JOIN remote_in_active_configuration
    LEFT JOIN latest ON true LEFT JOIN remote ON true LEFT JOIN last_success ON true;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION control_plane.provider_effective_model_catalog(uuid, uuid, bigint, bigint, uuid, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION control_plane.provider_effective_model_catalog(uuid, uuid, bigint, bigint, uuid, text) TO control_plane_runtime;

RESET ROLE;
