-- Переходы владельца могут менять состояние подключения, отключать разрешения и закрывать очередь.
-- Сравниваем неизменяемые данные с первым чтением до отключения.
SELECT c.state, c.enabled, c.version,
       (SELECT count(*) FROM control_plane.integration_grants WHERE enabled),
       (SELECT count(*) FROM control_plane.interaction_deliveries),
       (SELECT state FROM control_plane.interaction_deliveries WHERE ref='delivery_mm_queued'),
       jsonb_build_array(
           c.id, c.credential_revision_id, c.public_configuration, c.definition_digest, c.definition_version,
           (SELECT jsonb_agg(r ORDER BY r.id) FROM control_plane.integration_credential_revisions r),
           (SELECT jsonb_agg(to_jsonb(g) - ARRAY['enabled','version','updated_at'] ORDER BY g.id)
            FROM control_plane.integration_grants g),
           (SELECT jsonb_agg(m ORDER BY m.id) FROM control_plane.interaction_message_receipts m),
           (SELECT to_jsonb(d) FROM control_plane.interaction_deliveries d WHERE d.ref='delivery_mm_result'),
           (SELECT jsonb_agg(g ORDER BY g.id) FROM control_plane.owner_gates g),
           (SELECT jsonb_agg(b ORDER BY b.id) FROM control_plane.access_bindings b),
           (SELECT jsonb_agg(r ORDER BY r.id) FROM control_plane.application_role_versions r)
       )::text
FROM control_plane.integration_connections c WHERE c.ref='conn_mm_migration';
