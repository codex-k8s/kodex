-- name: application_release__lock :one
-- Выбор без заранее заданного выпуска допустим только при захвате задания.
-- Выданный ключ захвата повторно указывает на один выпуск даже после смены этапа.
SELECT i.id::text, i.ref, i.node_id::text, r.project_id::text, i.connection_id::text,
       c.ref, actor.ref, i.operation, i.bounded_input, i.ssh_compose_snapshot,
       COALESCE(i.application_state,''), COALESCE(i.application_version,0), COALESCE(i.application_generation,0),
       i.application_input, i.application_lease, i.application_deadline, i.application_evidence,
       CASE WHEN @read_source::boolean THEN i.application_source ELSE NULL END,
       clock_timestamp(), i.state, LEAST(i.lease_expires_at,i.ssh_compose_deadline), i.claimed_recovery_read_only
FROM control_plane.integration_invocations i
JOIN control_plane.integration_connections c ON c.organization_id=i.organization_id AND c.id=i.connection_id
JOIN control_plane.integration_definitions d ON d.stable_key=c.definition_key
JOIN control_plane.integration_grants g ON g.organization_id=i.organization_id AND g.id=i.grant_id AND g.enabled
JOIN control_plane.run_nodes n ON n.organization_id=i.organization_id AND n.id=i.node_id AND n.run_id=i.run_id
JOIN control_plane.runs r ON r.organization_id=i.organization_id AND r.id=n.run_id AND r.root_run_id=n.root_run_id
JOIN control_plane.runs root ON root.organization_id=r.organization_id AND root.id=r.root_run_id
JOIN control_plane.projects project ON project.organization_id=r.organization_id AND project.id=r.project_id AND project.lifecycle='ACTIVE'
JOIN control_plane.subjects actor ON actor.id=root.initiated_by
WHERE i.organization_id=@organization_id::uuid AND i.resource_kind='SSH_TARGET'
  AND i.ssh_compose_snapshot IS NOT NULL AND NOT i.ssh_compose_admission_blocked AND NOT i.ssh_compose_recovery
  AND root.state IN ('RUNNING','WAITING_HUMAN') AND n.state IN ('RUNNING','SUCCEEDED')
  AND control_plane.runtime_execution_before_deadline(i.organization_id,i.run_id)
  AND c.definition_key='ssh-compose' AND c.enabled AND c.state='CONNECTED'
  AND d.enabled AND d.adapter_readiness='READY' AND d.adapter_owner='integration-gateway'
  AND c.definition_version=i.definition_version AND c.definition_digest=i.definition_digest
  AND g.version=i.grant_version AND g.definition_version=i.definition_version AND g.definition_digest=i.definition_digest
  AND g.resource_scope_digest=i.resource_scope_digest AND g.approval_policy=i.approval_policy
  AND g.capability_key=i.capability_key AND g.target_kind='AGENT'
  AND g.target_ref=(SELECT a.ref FROM control_plane.agents a WHERE a.id=n.agent_id)
  AND EXISTS (
    SELECT 1 FROM control_plane.runtime_revisions revision,
      jsonb_array_elements(COALESCE(revision.safe_snapshot->'integrationGrants','[]'::jsonb)) binding
    WHERE revision.organization_id=i.organization_id AND revision.node_id=n.id
      AND revision.id::text=i.ssh_compose_snapshot->>'originRuntimeRevisionId'
      AND revision.generation=(i.ssh_compose_snapshot->>'originGeneration')::bigint
      AND revision.run_id=n.run_id AND revision.root_run_id=n.root_run_id
      AND revision.agent_id=n.agent_id AND revision.turn_id=n.turn_id AND revision.attempt=n.attempt
      AND binding->>'ref'=g.ref AND binding->>'grantVersion'=g.version::text
      AND binding->>'capabilityKey'=g.capability_key AND binding->>'approvalPolicy'=g.approval_policy
  )
  AND ((i.operation='application.status' AND i.risk='READ' AND i.approval_policy='NONE') OR
    (((i.operation='ssh.compose.deploy' AND i.risk='WRITE') OR (i.operation='application.build' AND i.risk='SENSITIVE')) AND i.approval_policy='HUMAN_EACH_EFFECT'
      AND EXISTS (SELECT 1 FROM control_plane.owner_gates gate
        WHERE gate.integration_invocation_id=i.id AND gate.organization_id=i.organization_id
          AND gate.root_run_id=r.root_run_id AND gate.project_id=r.project_id AND gate.state='APPROVED')))
  AND (
    (@gateway::boolean AND i.ref=@release_ref AND i.state='RUNNING' AND i.claimed_workload='integration-gateway'
      AND i.lease_ref=@invocation_lease AND i.generation=@invocation_generation::bigint
      AND i.effect_fence_digest=@invocation_fence AND i.workload_instance=@invocation_instance
      AND i.lease_expires_at>clock_timestamp() AND (i.ssh_compose_deadline IS NULL OR i.ssh_compose_deadline>clock_timestamp()))
    OR
    (NOT @gateway::boolean AND i.operation='application.build' AND i.state='SUCCEEDED'
      AND i.application_state IS NOT NULL AND (
        (@release_ref<>'' AND i.ref=@release_ref)
        OR (@release_ref='' AND (i.application_state=@pending OR i.application_lease->>'requestHash'=@request_hash
            OR i.application_evidence->'claims' ? @request_hash))))
  )
ORDER BY (i.application_lease->>'requestHash'=@request_hash OR i.application_evidence->'claims' ? @request_hash) DESC NULLS LAST,
         i.created_at,i.id
LIMIT 1
FOR UPDATE OF i NOWAIT FOR SHARE OF c,g,root,r,n NOWAIT;
