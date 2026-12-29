-- +goose Up
SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '60s';
SET LOCAL ROLE control_plane_owner;

ALTER TABLE control_plane.provider_account_verifications
    DROP CONSTRAINT provider_account_verifications_safe_reason_check,
    ADD CONSTRAINT provider_account_verifications_safe_reason_check CHECK (safe_reason IN (
        'VERIFICATION_PENDING', 'CREDENTIAL_REACHABILITY_VERIFIED',
        'CREDENTIAL_VERIFICATION_FAILED', 'VERIFICATION_SOURCE_CHANGED',
        'MODEL_PROBE_VERIFIED', 'MODEL_PROBE_FAILED') OR
        (state = 'FAILED' AND probe_model_id <> '' AND safe_reason IN (
            'MODEL_PROBE_NETWORK', 'MODEL_PROBE_BUDGET', 'MODEL_PROBE_TIMEOUT', 'MODEL_PROBE_INVALID_REPLY',
            'MODEL_PROBE_AUTHORIZATION_REJECTED', 'MODEL_PROBE_UNAVAILABLE')));

ALTER TABLE control_plane.provider_model_catalog_observations
    ADD COLUMN local_route_digest text CHECK (local_route_digest ~ '^[0-9a-f]{64}$');

-- Список локального сервера получаем после публикации, когда появится ключ аккаунта.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION control_plane.transition_model_provider_route_registration(
    p_ref text, p_expected_version bigint, p_registration_sha256 text, p_action text,
    p_plan_sha256 text, p_catalog_sha256 text, p_cluster_uid uuid, p_namespace_uid uuid,
    p_descriptor jsonb
) RETURNS jsonb
LANGUAGE plpgsql SECURITY INVOKER SET search_path = pg_catalog AS $$
DECLARE
    gate control_plane.model_provider_route_registrations%ROWTYPE;
    next_state text;
    next_problem text := '';
    system_actor uuid;
    witness control_plane.provider_route_reviews%ROWTYPE;
    activated bigint;
BEGIN
    IF SESSION_USER <> 'postgres' THEN
        RAISE EXCEPTION 'Installation operator identity is required' USING ERRCODE = '42501';
    END IF;

    SELECT request.* INTO gate FROM control_plane.model_provider_route_registrations request
    JOIN control_plane.owner_claim_contracts claim ON claim.organization_id = request.organization_id
       AND claim.stable_key = 'installation-owner' AND claim.state = 'CLAIMED'
    WHERE request.ref = p_ref FOR UPDATE OF request;
    IF NOT FOUND OR gate.version IS DISTINCT FROM p_expected_version
                 OR gate.registration_sha256 IS DISTINCT FROM p_registration_sha256 THEN
        RAISE EXCEPTION 'Provider route registration has changed' USING ERRCODE = '23514';
    END IF;

    IF p_action IS NULL OR p_action NOT IN ('approve', 'begin', 'reconcile', 'resume', 'publish', 'decline', 'invalidate') THEN
        RAISE EXCEPTION 'Invalid provider route registration action' USING ERRCODE = '23514';
    END IF;
    IF gate.decided_by IS NOT NULL THEN
        SELECT * INTO witness FROM control_plane.provider_route_reviews
        WHERE request_id=gate.id AND registration_sha256=gate.registration_sha256
          AND plan_sha256=gate.plan_sha256 AND catalog_sha256=gate.catalog_sha256
          AND cluster_uid=gate.cluster_uid AND namespace_uid=gate.namespace_uid FOR UPDATE;
        IF NOT FOUND OR NOT EXISTS (
            SELECT 1 FROM control_plane.installation_maintenance WHERE singleton AND NOT enabled FOR SHARE
        ) THEN
            RAISE EXCEPTION 'Reviewed publication requires a matching online installation' USING ERRCODE='23514';
        END IF;
        IF p_action='begin' AND (witness.step <> 'VERIFIED' OR witness.expires_at <= clock_timestamp()
            OR witness.request_version+1 <> gate.version
            OR witness.replay IS DISTINCT FROM EXISTS (
                SELECT 1 FROM control_plane.provider_definitions WHERE stable_key='opencode-'||gate.provider_id AND enabled
            )
        ) THEN
            RAISE EXCEPTION 'Publication must be reviewed again' USING ERRCODE='23514';
        END IF;
        IF p_action='publish' AND (witness.step <> 'VERIFYING' OR witness.problem <> ''
           OR p_descriptor->'address_cidrs' IS DISTINCT FROM to_jsonb(witness.addresses)) THEN
            RAISE EXCEPTION 'Consumer verification or route addresses missing' USING ERRCODE='23514';
        END IF;
    ELSIF p_action IN ('begin', 'resume', 'publish') AND NOT EXISTS (
        SELECT 1 FROM control_plane.installation_maintenance WHERE singleton AND enabled FOR SHARE
    ) THEN
        RAISE EXCEPTION 'Installation maintenance mode is required' USING ERRCODE = '23514';
    END IF;
    IF p_action <> 'decline' AND (
        p_plan_sha256 IS NULL OR p_plan_sha256 !~ '^[a-f0-9]{64}$'
        OR p_catalog_sha256 IS NULL OR p_catalog_sha256 !~ '^[a-f0-9]{64}$'
        OR p_cluster_uid IS NULL OR p_namespace_uid IS NULL
    ) THEN
        RAISE EXCEPTION 'Provider route installation pins are incomplete' USING ERRCODE = '23514';
    END IF;
    IF p_action IN ('begin', 'reconcile', 'resume', 'publish', 'invalidate') AND
       ROW(gate.plan_sha256, gate.catalog_sha256, gate.cluster_uid, gate.namespace_uid) IS DISTINCT FROM
       ROW(p_plan_sha256, p_catalog_sha256, p_cluster_uid, p_namespace_uid) THEN
        RAISE EXCEPTION 'Provider route installation pins have changed' USING ERRCODE = '23514';
    END IF;
    IF p_action <> 'publish' AND p_descriptor IS NOT NULL THEN
        RAISE EXCEPTION 'Unexpected provider descriptor' USING ERRCODE = '23514';
    END IF;

    CASE p_action
        WHEN 'approve' THEN
            IF gate.state = 'SUBMITTED' THEN
                next_state := 'APPROVED';
            END IF;
        WHEN 'decline' THEN
            IF gate.state = 'SUBMITTED' THEN
                next_state := 'DECLINED';
                next_problem := 'DECLINED_BY_OPERATOR';
            END IF;
        WHEN 'invalidate' THEN
            IF gate.state = 'APPROVED' AND gate.decided_by IS NOT NULL THEN
                next_state := 'SUBMITTED';
            END IF;
        WHEN 'begin' THEN
            IF gate.state = 'APPROVED' THEN
                next_state := 'APPLYING';
            END IF;
        WHEN 'reconcile' THEN
            IF gate.state = 'APPLYING' THEN
                next_state := 'RECONCILIATION_REQUIRED';
                next_problem := 'DEPLOYMENT_STATE_UNKNOWN';
            END IF;
        WHEN 'resume' THEN
            IF gate.state = 'RECONCILIATION_REQUIRED' THEN
                next_state := 'APPLYING';
            END IF;
        WHEN 'publish' THEN
            IF gate.state IN ('APPLYING', 'RECONCILIATION_REQUIRED') AND EXISTS (
                SELECT 1 FROM control_plane.provider_definitions definition
                WHERE definition.stable_key = 'opencode-' || gate.provider_id
                  AND definition.enabled = COALESCE(witness.replay,true) AND definition.adapter_key = definition.stable_key
                  AND definition.capabilities->>'managedBy' = 'git'
                  AND definition.capabilities->'modelProvider' = p_descriptor
                FOR SHARE
            ) THEN
                next_state := 'PUBLISHED';
            END IF;
    END CASE;
    IF next_state IS NULL THEN
        RAISE EXCEPTION 'Provider route registration transition is unavailable' USING ERRCODE = '23514';
    END IF;

    SELECT subject.id INTO system_actor FROM control_plane.subjects subject
    WHERE subject.ref = 'sys_platform' AND subject.organization_id = gate.organization_id
      AND subject.kind = 'SERVICE' AND subject.active;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Installation audit identity is unavailable' USING ERRCODE = '23514';
    END IF;

    IF gate.decided_by IS NOT NULL AND p_action='invalidate' THEN
        DELETE FROM control_plane.provider_route_reviews WHERE request_id=gate.id;
    END IF;
    UPDATE control_plane.model_provider_route_registrations
    SET decided_by = CASE WHEN p_action='invalidate' THEN NULL ELSE decided_by END,
        state = next_state, version = version + 1, updated_at = clock_timestamp(), problem_code = next_problem,
        plan_sha256 = CASE WHEN p_action='invalidate' THEN NULL WHEN p_action = 'approve' THEN p_plan_sha256 ELSE plan_sha256 END,
        catalog_sha256 = CASE WHEN p_action='invalidate' THEN NULL WHEN p_action = 'approve' THEN p_catalog_sha256 ELSE catalog_sha256 END,
        cluster_uid = CASE WHEN p_action='invalidate' THEN NULL WHEN p_action = 'approve' THEN p_cluster_uid ELSE cluster_uid END,
        namespace_uid = CASE WHEN p_action='invalidate' THEN NULL WHEN p_action = 'approve' THEN p_namespace_uid ELSE namespace_uid END
    WHERE id = gate.id RETURNING * INTO gate;

    IF p_action='publish' AND gate.decided_by IS NOT NULL AND NOT witness.replay THEN
        UPDATE control_plane.provider_definitions SET enabled=true
        WHERE stable_key='opencode-'||gate.provider_id AND NOT enabled
          AND capabilities->'modelProvider'=p_descriptor;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'Staged definition missing' USING ERRCODE='23514';
        END IF;
        UPDATE control_plane.runtime_profiles profile SET enabled=true
        FROM control_plane.provider_definitions definition
        WHERE definition.stable_key='opencode-'||gate.provider_id AND profile.provider=definition.stable_key
          AND profile.runtime_revision='opencode-v1-'||left(definition.capabilities->>'configurationDigest',24)
          AND profile.model IN (SELECT item.body->>'id' FROM jsonb_array_elements(p_descriptor->'models') AS item(body))
          AND NOT profile.enabled;
        GET DIAGNOSTICS activated = ROW_COUNT;
        IF activated IS DISTINCT FROM jsonb_array_length(p_descriptor->'models')::bigint
           OR (activated = 0 AND (
               p_descriptor->>'route_kind' IS DISTINCT FROM 'DIRECT'
               OR coalesce(p_descriptor->>'base_url','') NOT LIKE 'http://%'
               OR coalesce(p_descriptor->>'api','') NOT IN ('CHAT_COMPLETIONS','RESPONSES','MESSAGES')
               OR convert_from(gate.registration, 'UTF8')::jsonb->'models' IS DISTINCT FROM '[]'::jsonb
               OR convert_from(gate.registration, 'UTF8')::jsonb->>'base_url' IS DISTINCT FROM p_descriptor->>'base_url'
               OR convert_from(gate.registration, 'UTF8')::jsonb->>'api' IS DISTINCT FROM p_descriptor->>'api'
           )) THEN
            RAISE EXCEPTION 'Staged profiles do not match' USING ERRCODE='23514';
        END IF;
    END IF;

    INSERT INTO control_plane.audit_events (
        ref, organization_id, actor_id, action, resource_kind, resource_ref, outcome, safe_summary, correlation_ref
    ) VALUES (
        'aud_' || encode(public.gen_random_bytes(18), 'hex'), gate.organization_id, system_actor,
        'controlplane.installation.model_provider_registration.' || p_action, 'MODEL_PROVIDER_ROUTE_REGISTRATION',
        gate.ref, 'SUCCEEDED', 'i18n:MODEL_PROVIDER_ROUTE_INSTALLATION_TRANSITIONED', gate.ref
    );

    RETURN jsonb_build_object('ref', gate.ref, 'version', gate.version, 'state', gate.state,
                              'registrationSha256', gate.registration_sha256);
END $$;
-- +goose StatementEnd

-- Пустой установочный список допускает только модели из подтверждённого
-- ответа для точного локального маршрута. Ручные проверки используют тот же бюджет.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION control_plane.provider_effective_model_catalog(
    tenant_id uuid, account_id uuid, account_version bigint, authority_version bigint, credential_id uuid, configuration_digest text
) RETURNS TABLE (
    observation_ref text, state text, observed_at timestamptz, expires_at timestamptz, source text, failure text, models jsonb,
    content_digest text, remote_observed_at timestamptz, remote_expires_at timestamptz
) LANGUAGE sql STABLE SECURITY INVOKER SET search_path = pg_catalog AS $$
    WITH latest AS (
        SELECT event.*, event.account_version BETWEEN authority_version AND provider_effective_model_catalog.account_version
               AND event.provider_credential_revision_id IS NOT DISTINCT FROM credential_id
               AND (event.local_route_digest IS NULL OR event.local_route_digest = configuration_digest) AS current
        FROM control_plane.provider_model_catalog_observations event
        WHERE event.organization_id = tenant_id AND event.provider_account_id = account_id
          AND NOT EXISTS (SELECT 1 FROM control_plane.provider_account_verifications attempt
              WHERE attempt.model_catalog_task_id = event.task_id AND attempt.probe_model_id <> '')
        ORDER BY event.created_at DESC, event.id DESC LIMIT 1
    ), last_success AS (
        SELECT event.content_digest, event.models FROM control_plane.provider_model_catalog_observations event
        WHERE event.organization_id = tenant_id AND event.provider_account_id = account_id
          AND event.failure = 'NONE' AND event.source IN ('REMOTE_API', 'REMOTE_CODEX')
          AND (event.local_route_digest IS NULL OR (
               event.local_route_digest = configuration_digest
               AND event.account_version BETWEEN authority_version AND provider_effective_model_catalog.account_version
               AND event.provider_credential_revision_id IS NOT DISTINCT FROM credential_id))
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
    ), verified_probes AS (
        SELECT event.*, newest_probes.probe_model_id
        FROM newest_probes
        JOIN control_plane.provider_model_catalog_observations event ON event.task_id = newest_probes.model_catalog_task_id
          AND event.organization_id = tenant_id AND event.provider_account_id = account_id
        WHERE newest_probes.state = 'VERIFIED' AND event.source = 'MODEL_PROBE' AND event.failure = 'NONE'
          AND event.expires_at > statement_timestamp()
        ORDER BY event.observed_at DESC, event.id DESC LIMIT 128
    ), probes AS (
        SELECT min(event.observed_at) AS observed_at, min(event.expires_at) AS expires_at,
               min(event.id::text) AS observation_ref,
               jsonb_agg(COALESCE((
                   SELECT item FROM remote CROSS JOIN LATERAL jsonb_array_elements(remote.models) item
                   WHERE remote.local_route_digest = configuration_digest AND item->>'id' = event.probe_model_id
               ), event.models->0) ORDER BY event.probe_model_id) AS models,
               jsonb_agg(event.content_digest ORDER BY event.probe_model_id) AS digests
        FROM verified_probes event
    ), remote_in_active_configuration AS (
        SELECT COALESCE(jsonb_agg(entry.model ORDER BY entry.position), '[]'::jsonb) AS models
        FROM remote CROSS JOIN probes
        CROSS JOIN LATERAL (
          SELECT item.model, item.position
          FROM jsonb_array_elements(remote.models) WITH ORDINALITY AS item(model, position)
          WHERE NOT COALESCE(probes.models @> jsonb_build_array(jsonb_build_object('id', item.model->>'id')), false)
            AND EXISTS (
              SELECT 1
              FROM control_plane.provider_accounts bound
              JOIN control_plane.provider_definitions definition ON definition.stable_key = bound.definition_key
              WHERE bound.organization_id = tenant_id AND bound.id = account_id
                AND definition.capabilities->>'configurationDigest' = configuration_digest
                AND (definition.capabilities#>'{modelProvider,models}' @> jsonb_build_array(jsonb_build_object('id', item.model->>'id'))
                  OR (remote.local_route_digest = configuration_digest
                      AND definition.capabilities#>>'{modelProvider,base_url}' LIKE 'http://%'
                      AND definition.capabilities#>>'{modelProvider,route_kind}' = 'DIRECT'
                      AND definition.capabilities#>'{modelProvider,models}' = '[]'::jsonb))
            )
          ORDER BY item.position
          LIMIT 128 - jsonb_array_length(coalesce(probes.models, '[]'::jsonb))
        ) entry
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

-- Профиль хранит неизменную идентичность. Его наличие не раскрывает модели
-- из чужой организации, отключённого аккаунта или прежней версии ключа.
-- +goose StatementBegin
CREATE FUNCTION control_plane.selectable_runtime_profiles(tenant_id uuid, viewer_id uuid)
RETURNS SETOF control_plane.runtime_profiles
LANGUAGE sql STABLE SECURITY INVOKER SET search_path = pg_catalog AS $$
    WITH local_models AS MATERIALIZED (
        SELECT DISTINCT account.definition_key, model->>'id' AS model_id,
               'opencode-v1-' || left(definition.capabilities->>'configurationDigest', 24) AS revision
        FROM control_plane.provider_accounts account
        JOIN control_plane.provider_definitions definition ON definition.stable_key = account.definition_key
        CROSS JOIN LATERAL control_plane.provider_effective_model_catalog(
            account.organization_id, account.id, account.version, account.catalog_authority_version,
            account.current_credential_revision_id, definition.capabilities->>'configurationDigest'
        ) observed
        CROSS JOIN LATERAL jsonb_array_elements(observed.models) model
        WHERE definition.enabled AND definition.capabilities#>>'{modelProvider,base_url}' LIKE 'http://%'
          AND account.organization_id = tenant_id AND account.personal_owner_subject_id IS NULL
          AND account.enabled AND account.state = 'AUTHORIZED' AND account.current_credential_revision_id IS NOT NULL
          AND observed.state = 'READY'
          AND control_plane.catalog_resource_visible(account.organization_id, viewer_id, 'provider.account.view',
                'PROVIDER_ACCOUNT', account.id, NULL, account.created_by, '{}'::jsonb, transaction_timestamp())
    )
    SELECT profile.*
    FROM control_plane.runtime_profiles profile
    JOIN control_plane.provider_definitions definition ON definition.stable_key = profile.provider
    WHERE profile.enabled AND definition.enabled AND (
        coalesce(definition.capabilities#>>'{modelProvider,base_url}', '') NOT LIKE 'http://%'
        OR EXISTS (SELECT 1 FROM local_models m WHERE m.definition_key = profile.provider
                   AND m.model_id = profile.model AND m.revision = profile.runtime_revision)
    );
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION control_plane.selectable_runtime_profiles(uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION control_plane.selectable_runtime_profiles(uuid, uuid) TO control_plane_runtime;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Local model provider migration is forward-only';
END $$;
-- +goose StatementEnd
