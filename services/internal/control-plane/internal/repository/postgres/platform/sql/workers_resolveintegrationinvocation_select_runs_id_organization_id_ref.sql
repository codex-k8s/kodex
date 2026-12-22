-- name: workers_resolveintegrationinvocation_select_runs_id_organization_id_ref :one
SELECT r.id::text,n.id::text,c.id::text,g.id::text,g.ref,COALESCE(r.project_id::text,''),r.root_run_id::text,
	c.definition_key,c.definition_version,c.definition_digest,c.name,
	g.risk,g.approval_policy,g.resource_kind,g.resource_scope,g.resource_scope_digest,initiator.ref,
	g.version,g.approval_scope_paths,COALESCE(n.agent_id::text,''),
	jsonb_build_object('configuration',c.public_configuration,'credentialPolicy',c.credential_policy,
	 'credentialRevision',c.credential_revision_id),
	COALESCE(c.approval_minimum_policies ->> g.capability_key,''),c.credential_policy
FROM control_plane.runs r
JOIN control_plane.runs root ON root.id=r.root_run_id
JOIN control_plane.subjects initiator ON initiator.id=root.initiated_by
JOIN control_plane.run_nodes n ON n.run_id=r.id
JOIN control_plane.integration_connections c
  ON c.organization_id=r.organization_id AND c.ref=$4 AND c.enabled
 AND ((c.credential_policy='PROJECT_SHARED' AND c.state='CONNECTED')
   OR (c.credential_policy='INITIATOR_REQUIRED' AND control_plane.integration_connection_configuration_ready(c.id)))
JOIN control_plane.integration_grants g
  ON g.connection_id=c.id AND g.capability_key=$5
 AND g.target_kind='AGENT'
 AND g.target_ref=(SELECT a.ref FROM control_plane.agents a WHERE a.id=n.agent_id)
 AND g.enabled
 AND (c.definition_key<>'kubernetes-managed' OR (g.resource_kind='KUBERNETES_TARGET'
  AND g.resource_scope->>'namespace'=$6 AND g.resource_scope->>'target_ref'=c.public_configuration->>'target_ref'))
 AND g.definition_version=c.definition_version
 AND g.definition_digest=c.definition_digest
JOIN control_plane.integration_definitions d ON d.stable_key=c.definition_key
WHERE r.organization_id=$1::uuid AND r.ref=$2 AND n.ref=$3 AND n.state='RUNNING'
  AND (r.project_id IS NOT NULL OR control_plane.owned_organization_assistant_run(r.organization_id,r.root_run_id))
  AND root.state IN ('RUNNING','WAITING_HUMAN')
  AND d.enabled AND (d.adapter_owner,d.execution_route) IN
      (('integration-gateway','MANAGED_MCP'),('interaction-gateway','INTERACTION'))
  AND d.adapter_readiness='READY'
  AND (
    EXISTS (
      SELECT 1 FROM jsonb_array_elements(d.capabilities) capability
      WHERE capability->>'key'=g.capability_key
        AND capability->>'operation' NOT IN ('mattermost.inbound','mattermost.gate_decisions')
    )
    OR (c.definition_key='openapi-mcp' AND EXISTS (
      SELECT 1
      FROM control_plane.managed_configuration_bindings binding
      JOIN control_plane.managed_configuration_revisions revision
        ON revision.id=binding.configuration_revision_id
       AND revision.organization_id=binding.organization_id
      WHERE binding.organization_id=c.organization_id
        AND binding.consumer_kind='INTEGRATION_CONNECTION'
        AND binding.consumer_ref=c.ref
        AND binding.configuration_kind='INTEGRATION_DEFINITION'
        AND revision.state='PUBLISHED'
    ))
  )
  AND EXISTS (
    SELECT 1 FROM control_plane.runtime_revisions revision,
      jsonb_array_elements(COALESCE(revision.safe_snapshot->'integrationGrants','[]'::jsonb)) binding
    WHERE revision.node_id=n.id AND revision.organization_id=r.organization_id
      AND revision.generation=(SELECT max(latest.generation) FROM control_plane.runtime_revisions latest WHERE latest.node_id=n.id)
      AND binding->>'ref'=g.ref AND binding->>'capabilityKey'=g.capability_key
	  AND binding->>'grantVersion'=g.version::text
      AND binding->>'approvalPolicy'=g.approval_policy
  )
FOR UPDATE OF n,c,g
