-- Синтетическая запись предыдущей версии. Содержимого Secret в базе нет.
DO $$
DECLARE
    tenant uuid := gen_random_uuid();
    actor uuid := gen_random_uuid();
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
    INSERT INTO control_plane.organizations(id, ref, name)
    VALUES (tenant, 'org_mm_migration', 'Fixture');
    INSERT INTO control_plane.subjects(id, organization_id, ref, issuer, external_subject_digest, display_name)
    VALUES (actor, tenant, 'usr_mm_migration', 'verified-oidc-subject', repeat('a',64), 'Fixture');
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
         credential_secret_key, definition_version, digest)
    VALUES ('mattermost', 'Mattermost', 'Fixture', 'communications', 'MATTERMOST_INTERACTION',
            'interaction-gateway', 'INTERACTION', 'READY', 'token', '2.2.1', repeat('b',64));
    INSERT INTO control_plane.integration_connections
        (id, ref, organization_id, name, definition_key, definition_version, definition_digest, state,
         masked_credentials_state, public_configuration, version, created_by)
    VALUES (connection, 'conn_mm_migration', tenant, 'Fixture', 'mattermost', '2.2.1', repeat('b',64),
            'CONNECTED', 'CONFIGURED',
            '{"base_url":"https://mattermost.example.test","team_name":"test-team","channel_name":"test-channel"}', 7, actor);
    INSERT INTO control_plane.integration_credential_revisions
        (id, ref, organization_id, connection_id, revision, secret_ref, secret_uid, secret_resource_version,
         content_sha256, created_by)
    VALUES (credential, 'cred_mm_migration', tenant, connection, 3,
            'kodex-system/kodex-integration-credentials#fixture', gen_random_uuid(), '109', repeat('c',64), actor);
    UPDATE control_plane.integration_connections SET credential_revision_id=credential WHERE id=connection;
    INSERT INTO control_plane.integration_grants
        (id, ref, organization_id, connection_id, capability_key, target_kind, target_ref,
         created_by, resource_kind, definition_version, definition_digest, approval_policy)
    VALUES (permission, 'grant_mm_migration', tenant, connection, 'mattermost.inbound', 'AGENT', 'agent_fixture',
            actor, 'MATTERMOST_CHANNEL', '2.2.1', repeat('b',64), 'NONE');
    INSERT INTO control_plane.interaction_identities
        (id, ref, organization_id, connection_id, connection_version, external_team_ref, external_channel_ref,
         external_user_digest, subject_id, created_by)
    VALUES (binding, 'bind_mm_migration', tenant, connection, 7, 'team', 'channel', repeat('d',64), actor, actor);
    INSERT INTO control_plane.integration_grants
        (id, ref, organization_id, connection_id, capability_key, target_kind, target_ref,
         created_by, resource_kind, definition_version, definition_digest, approval_policy, risk)
    VALUES (delivery_grant, 'grant_mm_result', tenant, connection, 'mattermost.result_mirror', 'AGENT', 'agent_fixture',
            actor, 'MATTERMOST_CHANNEL', '2.2.1', repeat('b',64), 'HUMAN_EACH_EFFECT', 'WRITE');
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
            repeat('b',64), 'SUCCEEDED', 1, 1, 'team', 'channel', 'fixture-post', 'fixture-post', clock_timestamp());
    INSERT INTO control_plane.interaction_message_receipts
        (ref, organization_id, connection_id, grant_id, external_event_digest, external_user_digest,
         outcome, project_id, root_run_id, identity_id, subject_id, external_team_ref, external_channel_ref, external_root_post_ref)
    VALUES ('receipt_mm_migration', tenant, connection, permission, repeat('e',64), repeat('d',64),
            'RUN_STARTED', project, task, binding, actor, 'team', 'channel', 'root');
END $$;
