-- Синтетическая запись предыдущей версии. Содержимого Secret в базе нет.
DO $$
DECLARE
    tenant uuid := gen_random_uuid();
    actor uuid := gen_random_uuid();
    manager uuid := gen_random_uuid();
    worker uuid := gen_random_uuid();
    manager_role uuid := gen_random_uuid();
    manager_version uuid := gen_random_uuid();
    -- Канонический дайджест поставленного пакета 2.2.1 до обновления.
    package_hash constant text := '2dd2c73df95ff1446ca2a50d485b2971986f2ada89ae5c38d6b118c23d9d3d2a';
    -- Профиль с реальным сервером подставляет только координаты одноразовой ветки
    -- и дайджест проекции. Данные попадают в старую схему до проверки миграций.
    peer constant jsonb := current_setting('fixture.mattermost', true)::jsonb;
    team_ref constant text := COALESCE(peer->>'team','team');
    channel_ref constant text := COALESCE(peer->>'channel','channel');
    root_ref constant text := COALESCE(peer->>'root','root');
    user_hash constant text := COALESCE(peer->>'author',repeat('d',64));
    channel_scope constant text := CASE WHEN peer IS NULL THEN '{"base_url":"https://mattermost.example.test","channel_name":"test-channel","team_name":"test-team"}'
        ELSE '{"base_url":"https://mattermost.fixture.test","channel_name":"notification-fixture","team_name":"delivery-fixture"}' END;
    scope_hash constant text := encode(sha256(convert_to(channel_scope,'UTF8')),'hex');
    connection uuid := gen_random_uuid();
    credential uuid := gen_random_uuid();
    binding uuid := gen_random_uuid();
    permission uuid := gen_random_uuid();
    project uuid := gen_random_uuid();
    member_role uuid := gen_random_uuid();
    member_version uuid := gen_random_uuid();
    agent_role uuid := gen_random_uuid();
    delivery_grant uuid := gen_random_uuid();
    task uuid := gen_random_uuid();
    root_node uuid := gen_random_uuid();
    approval_node uuid := gen_random_uuid();
    approval uuid := gen_random_uuid();
BEGIN
    -- Эти полномочия прежний Bootstrap регистрирует отдельно от миграций.
    INSERT INTO control_plane.permission_registry
        (permission_key, name_key, description_key, risk, allowed_scopes, resource_kinds)
    VALUES ('integration.manage','integration.manage','integration.manage','ADMIN',
            ARRAY['ORGANIZATION','PROJECT','RESOURCE_KIND','RESOURCE_INSTANCE'], ARRAY['INTEGRATION']),
           ('agent.manage','agent.manage','agent.manage','ADMIN',
            ARRAY['ORGANIZATION','PROJECT','RESOURCE_KIND','RESOURCE_INSTANCE'], ARRAY['AGENT'])
    ON CONFLICT (permission_key) DO NOTHING;
    INSERT INTO control_plane.organizations(id, ref, name)
    VALUES (tenant, 'org_mm_migration', 'Fixture');
    INSERT INTO control_plane.subjects(id, organization_id, ref, issuer, external_subject_digest, display_name)
    VALUES (actor, tenant, 'usr_mm_migration', 'verified-oidc-subject', repeat('a',64), 'Fixture');
    INSERT INTO control_plane.subjects(id, organization_id, ref, issuer, external_subject_digest, display_name, kind)
    VALUES (manager, tenant, 'usr_mm_manager', 'verified-oidc-subject', repeat('f',64), 'Manager', 'USER'),
           (worker, tenant, 'sys_platform', 'kodex-system', repeat('1',64), 'System', 'SERVICE');
    INSERT INTO control_plane.application_roles(id, ref, organization_id, stable_key, kind, created_by)
    VALUES (manager_role, 'arole_mm_manager', tenant, 'OWNER', 'SYSTEM', manager);
    INSERT INTO control_plane.application_role_versions
        (id, ref, organization_id, role_id, revision, name, permission_keys, allowed_scopes, created_by)
    VALUES (manager_version, 'arv_mm_manager', tenant, manager_role, 1, 'Owner',
            ARRAY['integration.view','integration.manage','agent.manage'], ARRAY['ORGANIZATION'], manager);
    UPDATE control_plane.application_roles SET current_version_id=manager_version WHERE id=manager_role;
    INSERT INTO control_plane.access_bindings
        (ref, organization_id, subject_kind, subject_id, role_version_id, scope_kind, presentation_kind, created_by)
    VALUES ('abnd_mm_manager', tenant, 'USER', manager, manager_version, 'ORGANIZATION', 'PLATFORM_MEMBERSHIP', manager),
           ('abnd_mm_worker', tenant, 'USER', worker, manager_version, 'ORGANIZATION', 'PLATFORM_MEMBERSHIP', manager);
    INSERT INTO control_plane.projects(id, ref, organization_id, name, created_by)
    VALUES (project, 'project_mm_migration', tenant, 'Delivery project', actor);
    INSERT INTO control_plane.application_roles(id, ref, organization_id, stable_key, kind, created_by)
    VALUES (member_role, 'arole_mm_migration', tenant, 'MEMBER', 'SYSTEM', actor);
    INSERT INTO control_plane.application_role_versions
        (id, ref, organization_id, role_id, revision, name, permission_keys, allowed_scopes, created_by)
    VALUES (member_version, 'arv_mm_migration', tenant, member_role, 1, 'Member',
            ARRAY['project.view'], ARRAY['ORGANIZATION'], actor);
    UPDATE control_plane.application_roles SET current_version_id=member_version WHERE id=member_role;
    INSERT INTO control_plane.access_bindings
        (ref, organization_id, subject_kind, subject_id, role_version_id, scope_kind, presentation_kind, created_by)
    VALUES ('abnd_mm_migration', tenant, 'USER', actor, member_version, 'ORGANIZATION', 'PLATFORM_MEMBERSHIP', actor);
    PERFORM control_plane.create_project_membership('abnd_mm_project', tenant, project, actor, actor,
        ARRAY['VIEW','LAUNCH_RUNS','RESOLVE_GATES']);

    INSERT INTO control_plane.runtime_profiles(stable_key, name, provider, model, runtime_revision, resource_limits)
    VALUES ('mm-migration', 'Synthetic runtime', 'synthetic', 'synthetic', 'fixture', '{}');
    INSERT INTO control_plane.role_definitions(id, ref, organization_id, project_id, name, role_type, created_by)
    VALUES (agent_role, 'role_mm_migration', tenant, project, 'Fixture role', 'developer', actor);
    INSERT INTO control_plane.agents
        (ref, organization_id, project_id, role_definition_id, name, runtime_key, state, enabled, created_by)
    VALUES ('agent_fixture', tenant, project, agent_role, 'Fixture agent', 'mm-migration', 'READY', true, actor);
    INSERT INTO control_plane.integration_definitions
        (stable_key, name, description, category, adapter, adapter_owner, execution_route, adapter_readiness,
         credential_secret_key, definition_version, digest, capabilities)
    VALUES ('mattermost', 'Mattermost', 'Fixture', 'communications', 'MATTERMOST_INTERACTION',
            'interaction-gateway', 'INTERACTION', 'READY', 'token', '2.2.1', package_hash,
            '[{"key":"mattermost.inbound","name":"Inbound","operation":"mattermost.inbound","risk":"READ"},
              {"key":"mattermost.result_mirror","name":"Result","operation":"mattermost.result_mirror","risk":"WRITE"}]');
    INSERT INTO control_plane.integration_connections
        (id, ref, organization_id, name, definition_key, definition_version, definition_digest, state,
         masked_credentials_state, public_configuration, version, created_by)
    VALUES (connection, 'conn_mm_migration', tenant, 'Fixture', 'mattermost', '2.2.1', package_hash,
            'CONNECTED', 'CONFIGURED',
            channel_scope::jsonb, 7, actor);
    INSERT INTO control_plane.integration_credential_revisions
        (id, ref, organization_id, connection_id, revision, secret_ref, secret_uid, secret_resource_version,
         content_sha256, created_by)
    VALUES (credential, 'cred_mm_migration', tenant, connection, 3,
            'kodex-system/kodex-integration-credentials#' || CASE WHEN peer IS NULL THEN 'fixture' ELSE 'peer-token' END,
            gen_random_uuid(), '109', COALESCE(peer->>'credential',repeat('c',64)), actor);
    UPDATE control_plane.integration_connections SET credential_revision_id=credential WHERE id=connection;
    INSERT INTO control_plane.integration_grants
        (id, ref, organization_id, connection_id, capability_key, target_kind, target_ref,
         created_by, resource_kind, resource_scope, resource_scope_digest, definition_version, definition_digest, approval_policy)
    VALUES (permission, 'grant_mm_migration', tenant, connection, 'mattermost.inbound', 'AGENT', 'agent_fixture',
            actor, 'MATTERMOST_CHANNEL', channel_scope::jsonb, scope_hash, '2.2.1', package_hash, 'NONE');
    INSERT INTO control_plane.interaction_identities
        (id, ref, organization_id, connection_id, connection_version, external_team_ref, external_channel_ref,
         external_user_digest, subject_id, created_by)
    VALUES (binding, 'bind_mm_migration', tenant, connection, 7, team_ref, channel_ref, user_hash, actor, actor);
    INSERT INTO control_plane.integration_grants
        (id, ref, organization_id, connection_id, capability_key, target_kind, target_ref,
         created_by, resource_kind, resource_scope, resource_scope_digest, definition_version, definition_digest, approval_policy, risk)
    VALUES (delivery_grant, 'grant_mm_result', tenant, connection, 'mattermost.result_mirror', 'AGENT', 'agent_fixture',
            actor, 'MATTERMOST_CHANNEL', channel_scope::jsonb, scope_hash, '2.2.1', package_hash, 'HUMAN_EACH_EFFECT', 'WRITE');
    INSERT INTO control_plane.runs
        (id, ref, organization_id, project_id, root_run_id, target_type, target_ref,
         source, title, task, state, initiated_by, result_summary, finished_at)
    VALUES (task, 'run_mm_migration', tenant, project, task, 'AGENT', 'agent_fixture',
            'MATTERMOST', 'Report', 'Prepare report', 'SUCCEEDED', actor, 'Fixture result', clock_timestamp());
    INSERT INTO control_plane.run_nodes
        (id, ref, organization_id, root_run_id, run_id, parent_node_id, type, state, display_name, finished_at)
    VALUES (root_node, 'node_mm_root', tenant, task, task, NULL, 'ROOT_PROCESS', 'SUCCEEDED', 'Report', clock_timestamp()),
           (approval_node, 'node_mm_gate', tenant, task, task, root_node, 'HUMAN_GATE', 'SUCCEEDED', 'Delivery', clock_timestamp());
    INSERT INTO control_plane.owner_gates
        (id, ref, organization_id, project_id, root_run_id, node_id, title, prompt, allowed_decisions, state,
         decision, resolved_by, resolved_at, version)
    VALUES (approval, 'gate_mm_migration', tenant, project, task, approval_node, 'Delivery', 'Confirm',
            ARRAY['APPROVE','REJECT','CANCEL'], 'APPROVED', 'APPROVE', actor, clock_timestamp(), 2);
    INSERT INTO control_plane.interaction_deliveries
        (ref, organization_id, project_id, connection_id, grant_id, root_run_id, approval_gate_id, capability_key,
         message_key, template_data, connection_version, definition_version, definition_digest, state, attempt, generation,
         external_team_ref, external_channel_ref, external_post_ref, external_thread_ref, completed_at)
    VALUES ('delivery_mm_result', tenant, project, connection, delivery_grant, task, approval, 'mattermost.result_mirror',
            'MATTERMOST_RUN_RESULT', '{"title":"Report","result":"Fixture result","artifactCount":0}', 7, '2.2.1',
            package_hash, 'SUCCEEDED', 1, 1, 'team', 'channel', 'fixture-post', 'fixture-post', clock_timestamp());
    INSERT INTO control_plane.interaction_message_receipts
        (ref, organization_id, connection_id, grant_id, external_event_digest, external_user_digest,
         outcome, project_id, root_run_id, identity_id, subject_id, external_team_ref, external_channel_ref, external_root_post_ref)
    VALUES ('receipt_mm_migration', tenant, connection, permission,
            encode(sha256(convert_to('conn_mm_migration','UTF8') || decode('00','hex') || convert_to(COALESCE(peer->>'root','event-original'),'UTF8')),'hex'),
            user_hash,
            'RUN_STARTED', project, task, binding, actor, team_ref, channel_ref, root_ref);
    INSERT INTO control_plane.interaction_deliveries
        (ref, organization_id, project_id, connection_id, grant_id, root_run_id, capability_key, message_key,
         template_data, state, acceptance_receipt_id, external_team_ref, external_channel_ref, target_root_post_ref)
    SELECT 'delivery_mm_queued', tenant, project, connection, permission, task, 'mattermost.acknowledgements',
           'MATTERMOST_RUN_ACCEPTED', jsonb_build_object('receiptRef',ref), 'DUE', id,
           external_team_ref, external_channel_ref, external_root_post_ref
    FROM control_plane.interaction_message_receipts WHERE ref='receipt_mm_migration';
END $$;
