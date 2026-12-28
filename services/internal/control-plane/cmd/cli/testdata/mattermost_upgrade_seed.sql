-- Синтетическая запись предыдущей версии. Содержимого Secret в базе нет.
DO $$
DECLARE
    tenant uuid := gen_random_uuid();
    actor uuid := gen_random_uuid();
    connection uuid := gen_random_uuid();
    credential uuid := gen_random_uuid();
    binding uuid := gen_random_uuid();
    permission uuid := gen_random_uuid();
BEGIN
    INSERT INTO control_plane.organizations(id, ref, name)
    VALUES (tenant, 'org_mm_migration', 'Fixture');
    INSERT INTO control_plane.subjects(id, organization_id, ref, issuer, external_subject_digest, display_name)
    VALUES (actor, tenant, 'usr_mm_migration', 'https://auth.example.test', repeat('a',64), 'Fixture');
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
    INSERT INTO control_plane.interaction_message_receipts
        (ref, organization_id, connection_id, grant_id, external_event_digest, external_user_digest,
         outcome, identity_id, subject_id, external_team_ref, external_channel_ref, external_root_post_ref)
    VALUES ('receipt_mm_migration', tenant, connection, permission, repeat('e',64), repeat('d',64),
            'IGNORED', binding, actor, 'team', 'channel', 'root');
END $$;
