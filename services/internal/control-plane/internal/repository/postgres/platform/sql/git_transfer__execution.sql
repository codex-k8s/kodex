-- name: git_transfer__execution :one
SELECT r.project_id::text,c.ref,c.definition_key,c.definition_version,c.definition_digest,g.capability_key,c.credential_policy,s.ref
FROM control_plane.runtime_leases l
JOIN control_plane.runs r ON r.id=l.run_id
JOIN control_plane.projects p ON p.id=r.project_id AND p.lifecycle='ACTIVE'
JOIN control_plane.runs root ON root.id=r.root_run_id AND root.state IN ('RUNNING','WAITING_HUMAN')
JOIN control_plane.subjects s ON s.id=root.initiated_by AND s.active
JOIN control_plane.run_nodes n ON n.id=l.node_id AND n.state='RUNNING'
JOIN control_plane.agents a ON a.id=n.agent_id
JOIN control_plane.runtime_revisions v ON v.id=l.runtime_revision_id AND v.node_id=n.id
JOIN control_plane.integration_grants g ON g.ref=@grant AND g.target_kind='AGENT' AND g.target_ref=a.ref AND g.enabled
JOIN control_plane.integration_connections c ON c.id=g.connection_id AND c.organization_id=l.organization_id AND c.enabled
 AND ((c.credential_policy='PROJECT_SHARED' AND c.state='CONNECTED') OR
 (c.credential_policy='INITIATOR_REQUIRED' AND control_plane.integration_connection_configuration_ready(c.id)))
 AND g.definition_version=c.definition_version AND g.definition_digest=c.definition_digest
JOIN control_plane.integration_definitions d ON d.stable_key=c.definition_key AND d.enabled AND d.adapter_readiness='READY'
WHERE l.id=@id::uuid AND l.organization_id=@org::uuid AND l.state='CLAIMED' AND l.expires_at>clock_timestamp()
 AND v.generation=(SELECT max(generation) FROM control_plane.runtime_revisions WHERE node_id=n.id)
 AND g.capability_key IN ('github.git.push','gitlab.git.push','github.git.fetch','gitlab.git.fetch')
 AND EXISTS (SELECT 1 FROM jsonb_array_elements(v.safe_snapshot->'integrationGrants') b
   WHERE b->>'ref'=g.ref AND b->>'capabilityKey'=g.capability_key AND b->>'grantVersion'=g.version::text AND b->>'approvalPolicy'=g.approval_policy)
 AND (@invocation='' OR EXISTS(
   SELECT 1 FROM control_plane.integration_invocations i
   JOIN control_plane.integration_effect_receipts e ON e.id=i.effect_receipt_id AND e.input_digest=i.input_digest AND e.effect_key=i.effect_key
   WHERE i.ref=@invocation AND i.run_id=l.run_id AND i.node_id=n.id AND i.organization_id=l.organization_id AND i.grant_id=g.id
     AND i.grant_version=g.version AND i.state='SUCCEEDED' AND i.operation=g.capability_key AND i.connection_id=c.id AND e.result_summary::jsonb->>'bundle_ref'=@ref))
FOR UPDATE OF n,c,g;
