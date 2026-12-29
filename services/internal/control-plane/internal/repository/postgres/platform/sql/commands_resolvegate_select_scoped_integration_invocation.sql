-- name: commands_resolvegate_select_scoped_integration_invocation :one
SELECT i.approval_policy,i.bounded_input,i.input_digest,i.capability_key,
       i.definition_version,i.definition_digest,c.ref,c.definition_key,
       i.organization_id::text,COALESCE(r.project_id::text,''),r.root_run_id::text,
       COALESCE(n.agent_id::text,''),i.connection_id::text,i.grant_id::text,
       i.grant_version,i.approval_scope_paths,root.initiated_by::text,initiator.kind,initiator.active
FROM control_plane.integration_invocations i
JOIN control_plane.integration_connections c ON c.id=i.connection_id
JOIN control_plane.integration_grants g ON g.id=i.grant_id
JOIN control_plane.runs r ON r.id=i.run_id
JOIN control_plane.runs root ON root.id=r.root_run_id
JOIN control_plane.subjects initiator ON initiator.id=root.initiated_by AND initiator.organization_id=i.organization_id
JOIN control_plane.run_nodes n ON n.id=i.node_id
JOIN control_plane.owner_gates gate ON gate.id=$5::uuid AND gate.integration_invocation_id=i.id
JOIN control_plane.integration_definitions d ON d.stable_key=c.definition_key
WHERE i.id=$1::uuid AND i.organization_id=$2::uuid AND i.state='WAITING_APPROVAL'
  AND r.root_run_id=$3::uuid AND r.project_id IS NOT DISTINCT FROM NULLIF($4,'')::uuid
  AND gate.organization_id=i.organization_id AND gate.project_id IS NOT DISTINCT FROM r.project_id
  AND (gate.scope_kind='PROJECT' OR (gate.scope_kind='ORGANIZATION'
       AND control_plane.owned_organization_assistant_run(gate.organization_id,r.root_run_id)))
  AND gate.root_run_id=root.id AND gate.state='OPEN'
  AND root.state='WAITING_HUMAN' AND (n.state IN ('RUNNING','SUCCEEDED') OR (
      -- После остановки OpenCode решение остаётся привязано к последней попытке.
      -- Завершённый с ошибкой шаг допустим только с сохранённой привязкой процесса.
      n.type='AGENT_EXECUTION' AND r.target_type='AGENT'
      AND n.run_id=r.id AND n.root_run_id=root.id AND n.organization_id=i.organization_id
      AND r.organization_id=i.organization_id AND i.approval_policy='HUMAN_SCOPED'
      AND root.organization_id=i.organization_id AND root.project_id=r.project_id
      AND ((r.id=root.id AND n.state='QUEUED' AND root.workflow_version_id IS NULL)
          OR (r.id<>root.id AND root.target_type='WORKFLOW' AND n.workflow_business_attempt>0 AND EXISTS (
              SELECT 1 FROM control_plane.workflow_versions version
              WHERE version.id=root.workflow_version_id AND version.id=r.workflow_version_id
                  AND version.organization_id=i.organization_id AND version.spec->>'ExecutionMode'='SERVER_DAG_V1')))
      AND EXISTS (
          SELECT 1 FROM control_plane.runtime_revisions revision
          JOIN control_plane.runtime_leases lease ON lease.runtime_revision_id=revision.id
              AND lease.organization_id=i.organization_id AND lease.run_id=r.id AND lease.node_id=n.id
              AND lease.generation=revision.generation AND lease.input_digest=revision.input_digest
              AND gate.created_at>=lease.created_at
              AND ((n.state='QUEUED' AND n.finished_at IS NULL AND lease.state='EXPIRED' AND lease.expires_at<=clock_timestamp())
                  OR (n.state='FAILED' AND r.state='FAILED' AND n.finished_at IS NOT NULL AND lease.state='COMPLETED'
                      AND n.workflow_captured_artifacts->>'runtimeRevisionId'=revision.id::text
                      AND n.workflow_captured_artifacts->>'leaseId'=lease.id::text))
          WHERE revision.organization_id=i.organization_id AND revision.project_id=r.project_id
              AND revision.node_id=n.id AND revision.run_id=r.id AND revision.root_run_id=root.id
              AND revision.session_id=r.session_id AND revision.turn_id=n.turn_id AND revision.agent_id=n.agent_id
              AND revision.attempt=n.attempt AND revision.safe_snapshot->>'runtimeProvider'='opencode'
              AND NOT EXISTS (SELECT 1 FROM control_plane.runtime_revisions latest
                  WHERE latest.node_id=n.id AND latest.generation>revision.generation)
      )))
  AND c.enabled AND ((c.credential_policy='PROJECT_SHARED' AND c.state='CONNECTED')
      OR (c.credential_policy='INITIATOR_REQUIRED' AND control_plane.integration_connection_configuration_ready(c.id)))
  AND d.enabled AND d.adapter_readiness='READY'
  AND g.enabled AND g.approval_policy=i.approval_policy
  AND g.capability_key=i.capability_key
  AND g.version=i.grant_version AND g.approval_scope_paths=i.approval_scope_paths
  AND g.definition_version=i.definition_version AND g.definition_digest=i.definition_digest
  AND c.definition_version=i.definition_version AND c.definition_digest=i.definition_digest
FOR UPDATE OF i,g,c
