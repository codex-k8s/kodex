-- name: ssh_compose__merge :one
WITH consumer AS MATERIALIZED (
 SELECT node.id,node.root_run_id,node.workflow_step_key,node.workflow_inputs,version.spec
 FROM control_plane.run_nodes node
 JOIN control_plane.runs physical ON physical.id=node.run_id AND physical.organization_id=node.organization_id
 JOIN control_plane.runs root ON root.id=node.root_run_id AND root.organization_id=node.organization_id
 LEFT JOIN control_plane.workflow_versions version ON version.id=root.workflow_version_id AND version.organization_id=root.organization_id
 WHERE node.organization_id=@organization_id::uuid AND node.id=@node_id::uuid
   AND physical.project_id=@project_id::uuid AND root.project_id=physical.project_id
)
SELECT m.resource_scope,m.bounded_input,c.public_configuration,c.version,m.resource_kind,receipt.result_summary,receipt.response_digest,c.ref,
       c.definition_version,c.definition_digest,
       cr.ref,cr.revision,cr.secret_ref,cr.secret_uid,cr.secret_resource_version,cr.content_sha256
FROM consumer CROSS JOIN control_plane.integration_invocations m
JOIN control_plane.runs producer ON producer.id=m.run_id
JOIN control_plane.integration_effect_receipts receipt ON receipt.id=m.effect_receipt_id
  AND receipt.invocation_id=m.id AND receipt.organization_id=m.organization_id
JOIN control_plane.integration_connections c ON c.id=m.connection_id
JOIN control_plane.integration_credential_revisions cr ON cr.id=c.credential_revision_id
 AND cr.connection_id=c.id AND cr.organization_id=c.organization_id
JOIN control_plane.integration_definitions d ON d.stable_key=c.definition_key
WHERE m.organization_id=@organization_id::uuid AND m.ref=@merge_ref
  AND producer.project_id=@project_id::uuid
  AND m.state='SUCCEEDED' AND m.operation='github.pull_request.merge'
  AND receipt.effect_key=m.effect_key AND receipt.input_digest=m.input_digest
  AND c.enabled AND c.state='CONNECTED' AND c.definition_key='github'
  AND d.enabled AND d.adapter_readiness='READY'
  AND c.organization_id=m.organization_id AND c.lifecycle_state='ACTIVE'
  AND c.credential_policy='PROJECT_SHARED'
  AND m.definition_version=c.definition_version AND m.definition_digest=c.definition_digest
  AND m.capability_key='github.pull_request.merge' AND m.approval_policy='HUMAN_EACH_EFFECT'
  AND (m.resource_kind='GITHUB_REPOSITORY' OR (
    m.resource_kind='GITHUB_SCOPE' AND consumer.spec->>'ExecutionMode'='SERVER_DAG_V1'
    AND c.public_configuration->>'scope_kind'='SELECTED'
  ))
AND (COALESCE(consumer.spec->>'ExecutionMode','')=''  OR (consumer.spec->>'ExecutionMode'='SERVER_DAG_V1' AND
    producer.root_run_id=consumer.root_run_id AND EXISTS (
      SELECT 1 FROM jsonb_array_elements(consumer.spec->'Steps') step
      CROSS JOIN LATERAL jsonb_array_elements(step->'ResultRequirements') requirement
      -- Явно выбираем элемент зависимостей шага, чтобы не читать runs.input.
      CROSS JOIN LATERAL jsonb_array_elements(consumer.workflow_inputs) dependency(value)
      JOIN control_plane.run_nodes source ON source.id::text=dependency.value->>'sourceNodeId'
        AND source.organization_id=m.organization_id AND source.root_run_id=consumer.root_run_id
        AND source.workflow_step_origin_node_id IS NULL AND source.workflow_business_attempt=1
        AND source.workflow_step_key=dependency.value->>'stepKey'
      CROSS JOIN LATERAL jsonb_array_elements(source.workflow_attempts) journal
      CROSS JOIN LATERAL jsonb_array_elements(journal->'results') result
      WHERE step->>'Key'=consumer.workflow_step_key AND requirement->>'Kind'='DEPLOYMENT'
        AND requirement->>'Operation'='ssh.compose.deploy' AND requirement->>'TargetRef'=@target_ref
        AND requirement->>'Repository'=@repository
        AND requirement->>'SubjectStepKey'=dependency.value->>'stepKey' AND step->'DependsOn' ? (dependency.value->>'stepKey')
        AND journal=dependency.value->'receipt' AND journal->>'accepted'='true'
        AND result->>'kind'='INTEGRATION_RECEIPT' AND result->>'receiptRef'=receipt.ref
        AND result->>'repository'=@repository
        AND result->>'headSha'=receipt.result_summary::jsonb->>'sha'
        -- SELECTED не хранит имя служебной учётной записи. Сверяем версию
        -- подключения из снимка именно того хода, который выполнил слияние.
        AND (m.resource_kind='GITHUB_REPOSITORY' OR EXISTS (
          SELECT 1 FROM control_plane.run_nodes merger
          JOIN control_plane.runtime_revisions proof ON proof.id::text=merger.workflow_captured_artifacts->>'runtimeRevisionId'
            AND proof.organization_id=merger.organization_id AND proof.root_run_id=merger.root_run_id
            AND proof.run_id=merger.run_id AND proof.node_id=merger.id AND proof.agent_id=merger.agent_id
            AND proof.turn_id=merger.turn_id AND proof.attempt=merger.attempt
          JOIN control_plane.runtime_leases lease ON lease.id::text=merger.workflow_captured_artifacts->>'leaseId'
            AND lease.organization_id=proof.organization_id AND lease.runtime_revision_id=proof.id
            AND lease.node_id=merger.id AND lease.run_id=proof.run_id AND lease.generation=proof.generation
            AND to_jsonb(lease.generation)=merger.workflow_captured_artifacts->'generation' AND lease.state='COMPLETED'
          CROSS JOIN LATERAL jsonb_array_elements(proof.safe_snapshot->'integrationGrants') pin
          WHERE merger.id=m.node_id AND merger.run_id=m.run_id AND merger.organization_id=m.organization_id
            AND merger.root_run_id=source.root_run_id AND merger.agent_id=source.agent_id
            AND COALESCE(merger.workflow_step_origin_node_id,merger.id)=source.id
            AND proof.project_id=@project_id::uuid
            AND pin->>'connectionRef'=c.ref AND pin->>'connectionVersion'=c.version::text
            AND pin->>'operation'=m.operation AND pin->>'definitionDigest'=m.definition_digest
            AND pin->>'grantVersion'=m.grant_version::text AND pin->>'approvalPolicy'=m.approval_policy
            AND pin->>'ref'=(SELECT g.ref FROM control_plane.integration_grants g
              WHERE g.id=m.grant_id AND g.organization_id=m.organization_id AND g.connection_id=c.id)
        ))
        AND 1=(SELECT count(*) FROM jsonb_array_elements(journal->'results') subject
          WHERE subject->>'kind' IN('PULL_REQUEST','INTEGRATION_RECEIPT'))
    )
  ))
FOR SHARE OF m,c,cr NOWAIT;
