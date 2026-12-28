-- Читаем полные строки только в одноразовой БД. Списки упорядочены независимо от планов чтения.
SELECT (SELECT count(*) FROM control_plane.integration_connections WHERE definition_key='mattermost'),
       jsonb_build_array(
           (SELECT jsonb_agg(c ORDER BY c.id) FROM control_plane.integration_connections c),
           (SELECT jsonb_agg(r ORDER BY r.id) FROM control_plane.integration_credential_revisions r),
           (SELECT jsonb_agg(g ORDER BY g.id) FROM control_plane.integration_grants g),
           (SELECT jsonb_agg(i ORDER BY i.id) FROM control_plane.interaction_identities i),
           (SELECT jsonb_agg(m ORDER BY m.id) FROM control_plane.interaction_message_receipts m),
           (SELECT jsonb_agg(d ORDER BY d.id) FROM control_plane.interaction_deliveries d)
       )::text;
