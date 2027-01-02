-- name: workers_claimintegrationinvocations_select_integration_invocations_organization_id_state :many
SELECT i.id::text,i.ref,i.generation,i.state,c.ref,c.definition_key,c.public_configuration,i.capability_key,i.bounded_input,
	i.definition_version,i.definition_digest,i.operation,i.risk,i.approval_policy,i.resource_kind,i.resource_scope,
	i.resource_scope_digest,i.effect_key,i.input_digest,
	COALESCE(cr.ref,''),COALESCE(cr.revision,0),COALESCE(cr.secret_ref,''),COALESCE(cr.secret_uid::text,''),
	COALESCE(cr.secret_resource_version,''),COALESCE(cr.content_sha256,''),cr.created_at,initiator.ref,c.credential_policy,
	COALESCE(approval.scope_paths,'{}'::text[]),COALESCE(approval.scope_digest,''),
	COALESCE(approval.input_schema_digest,''),g.ref,i.grant_version,n.id::text,r.id::text,i.ssh_compose_snapshot
FROM control_plane.integration_invocations i
JOIN control_plane.integration_connections c ON c.id=i.connection_id
JOIN control_plane.integration_definitions d ON d.stable_key=c.definition_key
JOIN control_plane.integration_grants g ON g.id=i.grant_id AND g.enabled
  AND i.grant_version>0 AND g.version=i.grant_version AND g.approval_policy=i.approval_policy
JOIN control_plane.run_nodes n ON n.id=i.node_id AND n.state IN ('QUEUED','RUNNING','SUCCEEDED','FAILED')
JOIN control_plane.runs r ON r.id=i.run_id
JOIN control_plane.runs root ON root.id=r.root_run_id
JOIN control_plane.subjects initiator ON initiator.id=root.initiated_by
LEFT JOIN control_plane.integration_credential_revisions cr ON cr.id=c.credential_revision_id AND c.credential_policy='PROJECT_SHARED'
LEFT JOIN control_plane.integration_approval_scopes approval ON approval.id=i.approval_scope_id
-- После завершения хода порядок завершения и решения влияет на состояние корня,
-- но не отменяет проверку полномочий, редакции и намерения перед внешней записью.
CROSS JOIN LATERAL (
  SELECT
    n.state='SUCCEEDED' AND (root.state='WAITING_HUMAN' OR (
      root.state='RUNNING' AND n.finished_at IS NOT NULL AND EXISTS (
        -- Отрицательное решение другого Gate уже поставило continuation в очередь.
        -- Только exact native continuation без writer допускает завершение одобренного effect.
        SELECT 1 FROM control_plane.run_edges continuation
        JOIN control_plane.run_nodes queued ON queued.id=continuation.target_node_id
          AND queued.organization_id=i.organization_id AND queued.root_run_id=root.id
          AND queued.run_id=r.id AND queued.parent_node_id=n.id AND queued.agent_id=n.agent_id
          AND queued.type='AGENT_EXECUTION' AND queued.state='QUEUED' AND queued.attempt=n.attempt+1
        JOIN control_plane.session_turns turn ON turn.id=queued.turn_id
          AND turn.session_id=r.session_id AND turn.run_id=r.id AND turn.state='QUEUED'
        JOIN control_plane.session_storage storage ON storage.session_id=r.session_id
          AND storage.organization_id=i.organization_id AND storage.state='LIVE'
          AND storage.native_checkpoint IS NOT NULL AND storage.native_writer_lease_ref IS NULL
        WHERE continuation.organization_id=i.organization_id AND continuation.root_run_id=root.id
          AND continuation.source_node_id=n.id AND continuation.type='CONTINUES'
      )
    )) AND EXISTS (
      SELECT 1 FROM control_plane.owner_gates approved_gate
      WHERE approved_gate.integration_invocation_id=i.id
        AND approved_gate.organization_id=i.organization_id
        AND approved_gate.root_run_id=r.root_run_id
        AND approved_gate.project_id IS NOT DISTINCT FROM r.project_id
        AND approved_gate.state='APPROVED'
    ) AS awaiting_result,
    r.project_id IS NOT NULL AND i.risk<>'READ'
      AND NOT ($5::boolean OR $7::boolean OR $9::boolean) AND c.definition_key<>'email'
      AND i.approval_policy IN ('HUMAN_EACH_EFFECT','HUMAN_SCOPED')
      AND ((r.id=root.id AND root.target_type='AGENT' AND root.workflow_version_id IS NULL)
        OR (root.target_type='WORKFLOW' AND EXISTS (
          SELECT 1 FROM control_plane.workflow_versions version
          WHERE version.id=root.workflow_version_id AND version.organization_id=i.organization_id
            AND version.spec->>'ExecutionMode'='SERVER_DAG_V1'
        ))) AS ordinary_write
) resumed
WHERE i.organization_id=$1::uuid
  AND (c.definition_key='ssh-compose')=$5::boolean
  AND (c.definition_key='kubernetes-managed')=$7::boolean
  AND (c.definition_key IN('ssh-managed','ssh-execute'))=$9::boolean
  AND (NOT $9::boolean OR EXISTS(SELECT 1 FROM control_plane.ssh_invocation_identity_bindings ssh_pin
    WHERE ssh_pin.invocation_id=i.id AND ssh_pin.organization_id=i.organization_id
      AND ssh_pin.connection_id=c.id AND ssh_pin.root_run_id=root.id AND ssh_pin.root_actor_id=root.initiated_by))
  AND (NOT $7::boolean OR EXISTS(SELECT 1 FROM control_plane.kubernetes_invocation_identity_bindings kube_pin
    WHERE kube_pin.invocation_id=i.id AND kube_pin.organization_id=i.organization_id
      AND kube_pin.connection_id=c.id AND kube_pin.root_run_id=root.id AND kube_pin.root_actor_id=root.initiated_by))
  AND (NOT $5::boolean OR NOT i.ssh_compose_admission_blocked)
  AND (r.project_id IS NOT NULL OR control_plane.owned_organization_assistant_run(r.organization_id,r.root_run_id))
  AND root.state IN ('RUNNING','WAITING_HUMAN')
  AND control_plane.runtime_execution_before_deadline(i.organization_id,i.run_id)
  -- Согласие может прийти до завершения исходного хода. Для первой выдачи
  -- такой записи проверяем права запуска так же, как после остановки.
  -- Повторное чтение выданной аренды и сверка неизвестного исхода независимы.
  AND (n.state<>'RUNNING' OR NOT resumed.ordinary_write OR i.state<>'READY' OR i.generation<>0
    OR r.target_type<>'AGENT' OR (r.id=root.id AND r.source<>'CONTROL_CENTER')
    OR (i.approval_policy='HUMAN_SCOPED' AND NOT EXISTS (
      SELECT 1 FROM control_plane.owner_gates gate
      WHERE gate.integration_invocation_id=i.id AND gate.organization_id=i.organization_id
        AND gate.root_run_id=root.id AND gate.project_id=r.project_id
        AND gate.scope_kind='PROJECT' AND gate.state='APPROVED' AND gate.decision='APPROVE'
    )) OR EXISTS (
      SELECT 1 FROM control_plane.catalog_access_targets executor
      WHERE executor.organization_id=i.organization_id AND executor.kind='AGENT'
        AND executor.id=n.agent_id AND executor.project_id=r.project_id
        AND initiator.active AND initiator.organization_id=i.organization_id
        AND control_plane.catalog_resource_visible(i.organization_id,initiator.id,'agent.launch','AGENT',executor.id,
          executor.project_id,executor.owner_id,executor.related_ids,statement_timestamp(),false)
        AND (r.id=root.id OR EXISTS (
          SELECT 1 FROM control_plane.workflow_versions version
          JOIN control_plane.catalog_access_targets target ON target.organization_id=i.organization_id
            AND target.kind='WORKFLOW' AND target.id=version.workflow_id AND target.project_id=root.project_id
          WHERE version.id=root.workflow_version_id AND version.id=r.workflow_version_id AND version.organization_id=i.organization_id
            AND control_plane.catalog_resource_visible(i.organization_id,initiator.id,'workflow.launch','WORKFLOW',target.id,
              target.project_id,target.owner_id,target.related_ids,statement_timestamp(),false)
        ))
    ))
  AND (n.state='RUNNING' OR (
    -- Уже выданный Kubernetes claim может ждать exact child Gate после завершения исходного хода.
    -- Это допускает owner read/renew, но не выдачу нового claim или обход проверки Gate перед Begin.
    $7::boolean AND $6<>'' AND i.ref=$6 AND i.state='RUNNING'
    AND n.state='SUCCEEDED' AND n.finished_at IS NOT NULL AND root.state='WAITING_HUMAN'
    AND EXISTS (SELECT 1 FROM control_plane.owner_gates pending_gate
      JOIN control_plane.kubernetes_execution_children pending_child ON pending_child.id=pending_gate.kubernetes_child_id
        AND pending_child.organization_id=i.organization_id
      JOIN control_plane.kubernetes_execution_plans pending_plan ON pending_plan.id=pending_child.plan_id
        AND pending_plan.organization_id=i.organization_id AND pending_plan.invocation_id=i.id
      WHERE pending_gate.integration_invocation_id=i.id AND pending_gate.organization_id=i.organization_id
        AND pending_gate.root_run_id=root.id AND pending_gate.project_id IS NOT DISTINCT FROM r.project_id
        AND pending_gate.state='OPEN')
  ) OR (n.state='SUCCEEDED' AND control_plane.workflow_evidence_execution_assigned(i.organization_id,n.id,i.id)) OR (
    -- После остановки OpenCode одобренное действие нужно завершить до выдачи новой
    -- аренды модели. Допуск привязан к сохранённому состоянию исходного хода.
    ((NOT ($5::boolean OR $7::boolean OR $9::boolean)
      AND ((n.state='QUEUED' AND n.finished_at IS NULL
          AND (r.state='RUNNING' OR (r.id=root.id AND r.state='WAITING_HUMAN')))
        OR (n.state='SUCCEEDED' AND (r.state='SUCCEEDED' OR r.id=root.id) AND n.finished_at IS NOT NULL
          AND ((resumed.ordinary_write AND resumed.awaiting_result)
            OR (root.state='RUNNING' AND NOT EXISTS (SELECT 1 FROM control_plane.run_edges continuation
            WHERE continuation.organization_id=i.organization_id AND continuation.root_run_id=root.id
              AND continuation.source_node_id=n.id AND continuation.type='CONTINUES'))))
        OR (n.state='FAILED' AND r.state='FAILED' AND n.finished_at IS NOT NULL
          AND n.safe_error_code='PROVIDER_UNAVAILABLE' AND r.safe_error_code=n.safe_error_code)))
    OR (
      -- После решения для SSH_TARGET прямой запуск ждёт квитанцию при уже
      -- завершённом ходе. Ниже обязательны точное решение, снимок и права.
      $9::boolean AND $6<>'' AND i.ref=$6 AND r.id=root.id AND root.state='RUNNING'
      AND n.state='SUCCEEDED' AND n.finished_at IS NOT NULL AND i.risk<>'READ'
      AND NOT EXISTS (SELECT 1 FROM control_plane.run_edges continuation
        WHERE continuation.organization_id=i.organization_id AND continuation.root_run_id=root.id
          AND continuation.source_node_id=n.id AND continuation.type='CONTINUES'))
    OR (
      -- После последнего согласования корень уже RUNNING. Для SSH продолжение
      -- создаётся только по итогу действия, поэтому до него проверяем исходный ход.
      $5::boolean AND root.state='RUNNING' AND r.state='SUCCEEDED' AND n.state='SUCCEEDED'
      AND n.finished_at IS NOT NULL
      AND ((i.operation='ssh.compose.deploy' AND i.risk='WRITE'
            AND i.ssh_compose_snapshot->>'deploymentRef'=i.ref
            AND i.ssh_compose_snapshot->>'deploymentEffectKey'=i.effect_key
            AND i.ssh_compose_snapshot->>'deploymentInputDigest'=i.input_digest)
        OR (i.operation='application.build' AND i.risk='SENSITIVE' AND i.capability_key=i.operation
            AND i.ssh_compose_snapshot->>'version'='2'
            AND i.ssh_compose_snapshot->'target'->>'runtimeImage'='APPLICATION'))
      AND ((i.state='READY' AND i.generation=0 AND NOT i.ssh_compose_recovery)
        OR (i.state='UNKNOWN_OUTCOME' AND i.generation>0))
      AND NOT EXISTS (SELECT 1 FROM control_plane.run_edges continuation
        WHERE continuation.organization_id=i.organization_id AND continuation.root_run_id=root.id
          AND continuation.source_node_id=n.id AND continuation.type='CONTINUES')
    ))
    AND ((i.risk<>'READ' AND (i.approval_policy='HUMAN_EACH_EFFECT'
      OR (i.approval_policy='HUMAN_SCOPED' AND (r.id=root.id OR resumed.ordinary_write))))
      -- После последнего решения прямой запуск уже RUNNING, но CONTINUES
      -- ждёт результата чтения. Для ящика отдельное решение возможно и при NONE.
      -- Ниже обязательны точное ребро Gate, завершённая аренда и актуальные права.
      OR (i.risk='READ' AND n.state='SUCCEEDED' AND r.id=root.id AND root.state='RUNNING'
        AND NOT ($5::boolean OR $7::boolean OR $9::boolean)
        AND (i.approval_policy IN ('HUMAN_EACH_EFFECT','HUMAN_SCOPED')
          OR (c.definition_key='email' AND i.approval_policy='NONE' AND i.mailbox_gate_required))))
    AND (i.state<>'READY' OR i.generation=0)
    AND n.type='AGENT_EXECUTION' AND n.materialization_state='MATERIALIZED'
    AND n.run_id=r.id AND n.root_run_id=root.id
    AND n.organization_id=i.organization_id AND r.organization_id=i.organization_id AND root.organization_id=i.organization_id
    AND r.project_id=root.project_id AND r.target_type='AGENT'
    AND ((r.id<>root.id AND root.target_type='WORKFLOW') OR
      (n.state IN ('QUEUED','SUCCEEDED') AND r.id=root.id AND root.target_type='AGENT' AND root.workflow_version_id IS NULL))
    AND initiator.active AND initiator.organization_id=i.organization_id
    AND c.organization_id=i.organization_id AND c.lifecycle_state='ACTIVE'
    AND g.organization_id=i.organization_id AND g.connection_id=c.id AND g.risk=i.risk
    AND g.target_kind='AGENT' AND g.target_ref=r.target_ref
    AND NOT EXISTS (SELECT 1 FROM control_plane.runtime_leases active WHERE active.node_id=n.id AND active.state='CLAIMED')
    AND EXISTS (
      SELECT 1 FROM control_plane.owner_gates gate
      JOIN control_plane.run_nodes decision ON decision.id=gate.node_id AND decision.type='HUMAN_GATE'
        AND decision.organization_id=i.organization_id AND decision.run_id=r.id AND decision.root_run_id=root.id
        AND decision.parent_node_id=n.id
      JOIN control_plane.run_edges wait ON wait.source_node_id=n.id AND wait.target_node_id=decision.id
        AND wait.organization_id=i.organization_id AND wait.root_run_id=root.id AND wait.type='WAITING_FOR'
      WHERE gate.integration_invocation_id=i.id AND gate.organization_id=i.organization_id
        AND gate.root_run_id=root.id AND gate.project_id=r.project_id
        AND gate.scope_kind='PROJECT' AND gate.state='APPROVED' AND gate.decision='APPROVE'
    )
    AND (((n.state='QUEUED' OR (r.id=root.id AND n.state='SUCCEEDED')) AND EXISTS (
      SELECT 1 FROM control_plane.agents agent
      JOIN control_plane.projects project ON project.id=agent.project_id AND project.organization_id=agent.organization_id AND project.lifecycle='ACTIVE'
      JOIN control_plane.catalog_access_targets executor ON executor.organization_id=agent.organization_id
        AND executor.kind='AGENT' AND executor.project_id=agent.project_id AND executor.id=agent.id
      JOIN control_plane.session_turns turn ON turn.id=n.turn_id
        AND ((n.state='QUEUED' AND turn.state='RUNNING' AND turn.completed_at IS NULL)
          OR (n.state='SUCCEEDED' AND turn.state='COMPLETED' AND turn.completed_at IS NOT NULL))
        AND turn.organization_id=i.organization_id AND turn.session_id=r.session_id AND turn.run_id=r.id
      JOIN control_plane.session_storage storage ON storage.session_id=turn.session_id
        AND storage.organization_id=i.organization_id AND storage.project_id=r.project_id
        AND storage.state='LIVE' AND storage.native_checkpoint IS NOT NULL AND storage.content_generation>0
        AND storage.native_writer_lease_ref IS NULL AND storage.native_writer_revision_id IS NULL
      JOIN control_plane.runtime_revisions revision ON revision.id=storage.runtime_revision_id
        AND revision.organization_id=i.organization_id AND revision.project_id=r.project_id
        AND revision.node_id=n.id AND revision.run_id=r.id AND revision.root_run_id=root.id
        AND revision.agent_id=n.agent_id AND revision.session_id=r.session_id AND revision.turn_id=turn.id
        AND revision.attempt=n.attempt AND revision.safe_snapshot->>'runtimeProvider'='opencode'
      JOIN control_plane.runtime_leases lease ON lease.runtime_revision_id=revision.id
        AND lease.organization_id=i.organization_id AND lease.run_id=r.id AND lease.node_id=n.id
        AND lease.generation=revision.generation AND lease.input_digest=revision.input_digest
        AND ((n.state='QUEUED' AND lease.state='EXPIRED' AND lease.expires_at<=clock_timestamp())
          OR (n.state='SUCCEEDED' AND lease.state='COMPLETED'))
      WHERE agent.id=n.agent_id AND agent.organization_id=i.organization_id AND agent.project_id=r.project_id
        AND agent.enabled AND agent.state='READY' AND agent.ref=r.target_ref
        AND control_plane.catalog_resource_visible(i.organization_id,initiator.id,'agent.launch','AGENT',executor.id,
          executor.project_id,executor.owner_id,executor.related_ids,statement_timestamp(),false)
        AND (r.id=root.id OR EXISTS (
          SELECT 1 FROM control_plane.workflow_versions version
          JOIN control_plane.workflows workflow ON workflow.id=version.workflow_id
            AND workflow.organization_id=i.organization_id AND workflow.project_id=r.project_id AND workflow.ref=root.target_ref
          JOIN control_plane.catalog_access_targets target ON target.organization_id=i.organization_id AND target.kind='WORKFLOW' AND target.id=workflow.id
          WHERE version.organization_id=i.organization_id AND version.id=root.workflow_version_id
            AND version.id=r.workflow_version_id AND version.spec->>'ExecutionMode'='SERVER_DAG_V1'
            AND control_plane.catalog_resource_visible(i.organization_id,initiator.id,'workflow.launch','WORKFLOW',target.id,
              target.project_id,target.owner_id,target.related_ids,statement_timestamp(),false)
        ))
        AND revision.generation=(SELECT max(latest.generation) FROM control_plane.runtime_revisions latest
          WHERE latest.node_id=n.id AND latest.organization_id=i.organization_id)
    ))
    -- При остановке провайдера и штатном завершении хода действие принадлежит
    -- завершённой попытке. Сверяем её намерение, версию и аренду.
    -- Обычная проверка работника ниже продолжает действовать и при сверке.
    OR (n.state IN ('FAILED','SUCCEEDED')
      AND EXISTS (
        SELECT 1 FROM control_plane.workflow_versions version
        JOIN control_plane.workflows workflow ON workflow.id=version.workflow_id
          AND workflow.organization_id=i.organization_id AND workflow.project_id=r.project_id AND workflow.ref=root.target_ref
        JOIN control_plane.projects project ON project.id=r.project_id AND project.organization_id=i.organization_id AND project.lifecycle='ACTIVE'
        JOIN control_plane.agents agent ON agent.id=n.agent_id AND agent.organization_id=i.organization_id
          AND agent.project_id=r.project_id AND agent.enabled AND agent.state='READY' AND agent.ref=r.target_ref
        JOIN control_plane.catalog_access_targets target ON target.organization_id=i.organization_id AND target.kind='WORKFLOW' AND target.id=workflow.id
        JOIN control_plane.catalog_access_targets executor ON executor.organization_id=i.organization_id
          AND executor.kind='AGENT' AND executor.project_id=r.project_id AND executor.id=agent.id
        JOIN control_plane.run_nodes anchor ON anchor.id=COALESCE(n.workflow_step_origin_node_id,n.id)
          AND anchor.organization_id=i.organization_id AND anchor.root_run_id=root.id AND anchor.agent_id=n.agent_id
          AND anchor.workflow_step_key=n.workflow_step_key AND anchor.workflow_business_attempt=1
        JOIN control_plane.session_turns turn ON turn.id=n.turn_id AND turn.completed_at IS NOT NULL
          AND ((n.state='FAILED' AND turn.state='FAILED') OR (n.state='SUCCEEDED' AND turn.state='COMPLETED'))
          AND turn.organization_id=i.organization_id AND turn.session_id=r.session_id AND turn.run_id=r.id
        JOIN control_plane.runtime_revisions revision ON revision.organization_id=i.organization_id AND revision.project_id=r.project_id
          AND revision.node_id=n.id AND revision.run_id=r.id AND revision.root_run_id=root.id AND revision.agent_id=n.agent_id
          AND revision.session_id=r.session_id AND revision.turn_id=turn.id AND revision.attempt=n.attempt
        JOIN control_plane.runtime_leases lease ON lease.runtime_revision_id=revision.id AND lease.node_id=n.id
          AND lease.organization_id=i.organization_id AND lease.run_id=r.id AND lease.state='COMPLETED'
          AND lease.generation=revision.generation AND lease.input_digest=revision.input_digest
        CROSS JOIN LATERAL jsonb_array_elements(anchor.workflow_effect_intents) intent(value)
        WHERE version.organization_id=i.organization_id AND version.id=root.workflow_version_id
          AND version.id=r.workflow_version_id AND version.spec->>'ExecutionMode'='SERVER_DAG_V1'
          AND control_plane.catalog_resource_visible(i.organization_id,initiator.id,'workflow.launch','WORKFLOW',target.id,
            target.project_id,target.owner_id,target.related_ids,statement_timestamp(),false)
          AND control_plane.catalog_resource_visible(i.organization_id,initiator.id,'agent.launch','AGENT',executor.id,
            executor.project_id,executor.owner_id,executor.related_ids,statement_timestamp(),false)
          AND intent.value->>'definitionDigest'=i.definition_digest AND intent.value->>'approvalPolicy'=i.approval_policy
          AND intent.value->>'scopeDigest'=i.resource_scope_digest
          AND n.workflow_captured_artifacts->>'runtimeRevisionId'=revision.id::text
          AND n.workflow_captured_artifacts->>'leaseId'=lease.id::text
          AND (NOT $5::boolean OR (
            i.ssh_compose_snapshot->>'originRuntimeRevisionId'=revision.id::text
            AND i.ssh_compose_snapshot->>'originLeaseId'=lease.id::text
            AND i.ssh_compose_snapshot->>'originGeneration'=revision.generation::text
          ))
          AND NOT EXISTS (SELECT 1 FROM control_plane.runtime_revisions later WHERE later.node_id=n.id AND later.generation>revision.generation)
          AND intent.value->>'schema'='kodex.workflow-effect-intent.v1'
          AND intent.value->>'invocationRef'=i.ref AND intent.value->>'effectKey'=i.effect_key
          AND intent.value->>'inputDigest'=i.input_digest AND intent.value->>'operation'=i.operation
          AND intent.value->>'connectionRef'=c.ref AND intent.value->>'connectionVersion'=c.version::text
          AND intent.value->>'grantRef'=g.ref AND intent.value->>'grantVersion'=g.version::text
          AND intent.value->>'originNodeId'=n.id::text AND intent.value->>'originRunId'=r.id::text
          AND intent.value->>'originRevisionId'=revision.id::text AND intent.value->>'originLeaseId'=lease.id::text
          AND intent.value->>'originGeneration'=revision.generation::text AND intent.value->>'originAttempt'=n.attempt::text
          AND intent.value->>'originBusinessAttempt'=n.workflow_business_attempt::text
      )))
  ) OR (
    -- Прочие адаптеры и прежние процессы сохраняют собственный протокол выдачи.
    resumed.awaiting_result AND NOT resumed.ordinary_write
  ) OR (
    n.state='SUCCEEDED' AND n.finished_at IS NOT NULL AND n.owner_rework_gate_id IS NOT NULL
    AND i.risk='READ' AND i.approval_policy='NONE' AND NOT i.mailbox_gate_required
    AND r.state='RUNNING' AND r.id=n.run_id AND n.root_run_id=root.id
    AND n.organization_id=i.organization_id AND r.organization_id=i.organization_id AND root.organization_id=i.organization_id
    AND r.project_id=root.project_id AND initiator.active AND initiator.organization_id=i.organization_id
    AND c.organization_id=i.organization_id AND c.lifecycle_state='ACTIVE'
    AND g.organization_id=i.organization_id AND g.connection_id=c.id AND g.risk='READ'
    AND control_plane.legacy_rework_execution_assigned(i.organization_id,n.id)
    AND EXISTS (SELECT 1 FROM control_plane.agents agent
      JOIN control_plane.projects project ON project.id=r.project_id AND project.organization_id=i.organization_id AND project.lifecycle='ACTIVE'
      JOIN control_plane.workflow_versions version ON version.id=root.workflow_version_id AND version.organization_id=i.organization_id
      JOIN control_plane.workflows workflow ON workflow.id=version.workflow_id AND workflow.organization_id=i.organization_id
        AND workflow.project_id=project.id AND workflow.ref=root.target_ref
      JOIN control_plane.catalog_access_targets target ON target.organization_id=i.organization_id AND target.kind='WORKFLOW' AND target.id=workflow.id
      WHERE agent.id=n.agent_id AND agent.organization_id=i.organization_id AND agent.project_id=project.id
        AND agent.enabled AND agent.state='READY' AND r.target_type='AGENT' AND r.target_ref=agent.ref
        AND g.target_kind='AGENT' AND g.target_ref=agent.ref
        AND control_plane.catalog_resource_visible(i.organization_id,initiator.id,'workflow.launch','WORKFLOW',target.id,
          target.project_id,target.owner_id,target.related_ids,statement_timestamp(),false))
    AND NOT EXISTS (SELECT 1 FROM control_plane.owner_gates gate
      JOIN control_plane.run_nodes gate_node ON gate_node.id=gate.node_id AND gate_node.organization_id=i.organization_id
      WHERE gate.organization_id=i.organization_id AND gate.root_run_id=root.id AND gate.state='OPEN'
        AND gate_node.root_run_id=root.id AND gate_node.run_id=r.id)
    AND NOT EXISTS (SELECT 1 FROM control_plane.runtime_leases active WHERE active.node_id=n.id AND active.state='CLAIMED')
    AND EXISTS (SELECT 1 FROM control_plane.runtime_revisions frozen
      JOIN control_plane.runtime_leases completed ON completed.runtime_revision_id=frozen.id AND completed.node_id=n.id
        AND completed.organization_id=i.organization_id AND completed.run_id=r.id AND completed.state='COMPLETED'
        AND completed.generation=frozen.generation AND completed.input_digest=frozen.input_digest
      WHERE frozen.organization_id=i.organization_id AND frozen.node_id=n.id AND frozen.run_id=r.id AND frozen.root_run_id=root.id
        AND frozen.project_id=r.project_id AND frozen.session_id=r.session_id AND frozen.turn_id=n.turn_id
        AND frozen.agent_id=n.agent_id AND frozen.attempt=n.attempt
        AND frozen.generation=(SELECT max(latest.generation) FROM control_plane.runtime_revisions latest
          WHERE latest.node_id=n.id AND latest.organization_id=i.organization_id))
  ))
  AND (($6='' AND (i.state='READY' OR (
    i.state='UNKNOWN_OUTCOME'
    AND ((c.definition_key='synthetic' AND i.operation='synthetic.journal.write')
      OR (c.definition_key='ssh-compose' AND i.operation='ssh.compose.deploy')
      -- Восстановление регистрации читает только уже сохранённую квитанцию.
      OR ($5::boolean AND c.definition_key='ssh-compose' AND i.operation='application.build'
          AND i.capability_key=i.operation AND i.generation<4 AND i.application_state='BUILD_PENDING'
          AND i.application_version=1 AND i.application_generation=0)
      OR (c.definition_key='gitlab' AND i.operation=i.capability_key AND i.generation<4
        AND i.operation IN ('gitlab.issue.create','gitlab.merge_request.create','gitlab.git.push','gitlab.git.propose'))
      OR (c.definition_key='github' AND i.operation=i.capability_key AND i.generation<4
        AND i.operation IN ('github.git.push','github.git.propose'))
      OR (i.generation<4 AND i.operation=i.capability_key AND
        ((c.definition_key='jira-server-dc' AND i.operation IN ('jira.issue.create','jira.issue.comment.write','jira.issue.description.update'))
         OR (c.definition_key='confluence-server-dc' AND i.operation IN ('confluence.page.create','confluence.page.update')))))
  ))) OR ($6<>'' AND i.ref=$6 AND ((NOT $8::boolean AND i.state='RUNNING') OR ($8::boolean AND i.state='READY' AND i.generation=0))))
  AND i.operation NOT IN ('mattermost.inbound','mattermost.gate_decisions','github.repository.bundle.publish')
  AND (c.definition_key<>'email' OR (c.credential_revision_id IS NULL AND c.broker_identity_revision_id IS NULL
    AND control_plane.email_invocation_mailbox_current(i.id)))
  AND c.enabled AND (
    (c.credential_policy='PROJECT_SHARED' AND c.state='CONNECTED') OR
    (c.credential_policy='INITIATOR_REQUIRED'
      AND control_plane.integration_connection_configuration_ready(c.id)
      AND (EXISTS (SELECT 1 FROM control_plane.integration_personal_invocation_credentials pin
        WHERE pin.invocation_id=i.id AND pin.organization_id=i.organization_id
          AND pin.connection_id=c.id AND pin.root_run_id=root.id AND pin.subject_id=root.initiated_by)
       OR ($7::boolean AND EXISTS(SELECT 1 FROM control_plane.kubernetes_invocation_identity_bindings pin
        WHERE pin.invocation_id=i.id AND pin.organization_id=i.organization_id AND pin.connection_id=c.id
          AND pin.root_run_id=root.id AND pin.root_actor_id=root.initiated_by AND pin.subject_id=root.initiated_by
          AND pin.credential_policy='INITIATOR_REQUIRED'))
       OR ($9::boolean AND EXISTS(SELECT 1 FROM control_plane.ssh_invocation_identity_bindings pin
        WHERE pin.invocation_id=i.id AND pin.organization_id=i.organization_id AND pin.connection_id=c.id
          AND pin.root_run_id=root.id AND pin.root_actor_id=root.initiated_by AND pin.subject_id=root.initiated_by
          AND pin.binding_id IS NOT NULL))
        OR (c.definition_key='email' AND c.mailbox_owner_state='ACTIVE' AND EXISTS (
          SELECT 1 FROM control_plane.email_invocation_mailbox_bindings mailbox_pin
          WHERE mailbox_pin.invocation_id=i.id AND mailbox_pin.organization_id=i.organization_id
            AND mailbox_pin.connection_id=c.id AND mailbox_pin.root_run_id=root.id
            AND mailbox_pin.initiator_id=root.initiated_by AND mailbox_pin.owner_subject_id=c.mailbox_owner_subject_id
            AND mailbox_pin.owner_generation=c.mailbox_owner_generation))))
  )
  AND d.enabled AND d.adapter_owner=$3 AND d.execution_route=$4 AND d.adapter_readiness='READY'
  AND c.definition_version=i.definition_version AND c.definition_digest=i.definition_digest
  AND g.definition_version=i.definition_version AND g.definition_digest=i.definition_digest
  AND g.resource_scope_digest=i.resource_scope_digest AND g.capability_key=i.capability_key
  AND EXISTS (
    SELECT 1 FROM control_plane.runtime_revisions revision,
      jsonb_array_elements(COALESCE(revision.safe_snapshot->'integrationGrants','[]'::jsonb)) binding
    WHERE revision.node_id=n.id AND revision.organization_id=i.organization_id
      AND revision.generation=(SELECT max(latest.generation) FROM control_plane.runtime_revisions latest WHERE latest.node_id=n.id)
      AND binding->>'ref'=g.ref AND binding->>'capabilityKey'=g.capability_key
      AND ((n.state<>'QUEUED' AND (n.state<>'SUCCEEDED' OR r.id<>root.id)) OR (binding->>'connectionRef'=c.ref AND binding->>'connectionVersion'=c.version::text
        AND binding->>'operation'=i.operation AND binding->>'definitionDigest'=i.definition_digest))
	  AND binding->>'grantVersion'=g.version::text
      AND binding->>'approvalPolicy'=g.approval_policy
  )
  AND control_plane.integration_declared_policy_allowed(c.id,i.capability_key,i.operation,i.risk,i.resource_kind,i.approval_policy,i.bounded_input)
  AND ((i.approval_policy='NONE' AND NOT i.mailbox_gate_required) OR
    (i.approval_policy='HUMAN_SCOPED' AND approval.id IS NOT NULL
      AND i.grant_version=g.version AND i.approval_scope_paths=g.approval_scope_paths
      AND approval.organization_id=i.organization_id AND approval.project_id IS NOT DISTINCT FROM r.project_id
      AND (approval.root_run_id=r.root_run_id OR (approval.scope_lifetime='INITIATOR_RESOURCE'
        AND approval.initiator_id=root.initiated_by AND initiator.kind='USER' AND initiator.active))
      AND approval.agent_id=n.agent_id
      AND approval.connection_id=c.id AND approval.grant_id=g.id
      AND approval.grant_version=g.version AND approval.capability_key=i.capability_key
      AND approval.definition_digest=i.definition_digest
      AND approval.scope_paths=g.approval_scope_paths
      AND ((approval.revoked_at IS NULL AND approval.expires_at>clock_timestamp())
        OR i.state='UNKNOWN_OUTCOME' OR (i.state='RUNNING' AND i.claimed_recovery_read_only))
      AND root.state IN ('RUNNING','WAITING_HUMAN')) OR
    (i.approval_policy='NONE' AND c.definition_key='email' AND i.mailbox_gate_required AND EXISTS(
      SELECT 1 FROM control_plane.owner_gates gate
      WHERE gate.integration_invocation_id=i.id
        AND gate.organization_id=i.organization_id
        AND gate.root_run_id=r.root_run_id
        AND gate.project_id IS NOT DISTINCT FROM r.project_id
        AND gate.state='APPROVED'
    )) OR
    (i.approval_policy='HUMAN_EACH_EFFECT' AND (($7::boolean AND c.definition_key='kubernetes-managed'
      AND i.resource_kind='KUBERNETES_TARGET' AND EXISTS(SELECT 1 FROM control_plane.kubernetes_invocation_identity_bindings kube_effect_pin
        WHERE kube_effect_pin.invocation_id=i.id AND kube_effect_pin.organization_id=i.organization_id
          AND kube_effect_pin.connection_id=c.id AND kube_effect_pin.root_run_id=root.id AND kube_effect_pin.root_actor_id=root.initiated_by)) OR EXISTS(
      SELECT 1 FROM control_plane.owner_gates gate
      WHERE gate.integration_invocation_id=i.id AND gate.state='APPROVED'
  ))))
  AND i.effect_receipt_id IS NULL
ORDER BY i.created_at
FOR UPDATE OF i SKIP LOCKED
LIMIT $2
