-- Читаем полные строки только в одноразовой БД. Списки упорядочены независимо от планов чтения.
SELECT (SELECT count(*) FROM control_plane.integration_connections WHERE definition_key='mattermost'),
       (SELECT count(*) FROM control_plane.interaction_deliveries d
        JOIN control_plane.owner_gates gate ON gate.id=d.approval_gate_id AND gate.root_run_id=d.root_run_id
        JOIN control_plane.interaction_message_receipts receipt ON receipt.root_run_id=gate.root_run_id
          AND receipt.subject_id=gate.resolved_by AND receipt.connection_id=d.connection_id
        JOIN control_plane.memberships member ON member.organization_id=d.organization_id AND member.project_id=d.project_id
          AND member.subject_id=receipt.subject_id AND member.active
        JOIN control_plane.integration_grants g ON g.id=d.grant_id AND g.enabled
        JOIN control_plane.agents agent ON agent.organization_id=d.organization_id AND agent.project_id=d.project_id
          AND agent.ref=g.target_ref AND agent.enabled
        WHERE d.state='SUCCEEDED' AND gate.state='APPROVED' AND receipt.outcome='RUN_STARTED'
          AND member.permissions @> ARRAY['LAUNCH_RUNS','RESOLVE_GATES']
          AND NOT 'MANAGE_INTEGRATIONS'=ANY(member.permissions)),
       jsonb_build_array(
           (SELECT jsonb_agg(c ORDER BY c.id) FROM control_plane.integration_connections c),
           (SELECT jsonb_agg(r ORDER BY r.id) FROM control_plane.integration_credential_revisions r),
           (SELECT jsonb_agg(g ORDER BY g.id) FROM control_plane.integration_grants g),
           (SELECT jsonb_agg(i ORDER BY i.id) FROM control_plane.interaction_identities i),
           (SELECT jsonb_agg(m ORDER BY m.id) FROM control_plane.interaction_message_receipts m),
           (SELECT jsonb_agg(d ORDER BY d.id) FROM control_plane.interaction_deliveries d),
           (SELECT jsonb_agg(g ORDER BY g.id) FROM control_plane.owner_gates g),
           (SELECT jsonb_agg(b ORDER BY b.id) FROM control_plane.access_bindings b),
           (SELECT jsonb_agg(r ORDER BY r.id) FROM control_plane.application_roles r),
           (SELECT jsonb_agg(v ORDER BY v.id) FROM control_plane.application_role_versions v)
       )::text;
