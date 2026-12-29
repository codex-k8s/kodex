-- name: integration_invocation__stopped_unstarted :many
-- Утрата допуска закрывает лишь невыданные записи. Для остановленного OpenCode
-- дождаться контрольной точки, неизвестный исход и действующую аренду не трогать.
SELECT i.id::text, i.ref, root.id::text, root.project_id::text, n.ref
FROM control_plane.integration_invocations i
JOIN control_plane.integration_connections c ON c.id=i.connection_id AND c.organization_id=i.organization_id
JOIN control_plane.integration_definitions d ON d.stable_key=c.definition_key
JOIN control_plane.runs r ON r.id=i.run_id AND r.organization_id=i.organization_id
JOIN control_plane.runs root ON root.id=r.root_run_id AND root.organization_id=i.organization_id
    AND root.project_id=r.project_id AND root.id=root.root_run_id
JOIN control_plane.run_nodes n ON n.id=i.node_id AND n.organization_id=i.organization_id
    AND n.run_id=r.id AND n.root_run_id=root.id AND n.type='AGENT_EXECUTION'
WHERE i.organization_id=@organization_id::uuid AND i.state='READY' AND i.generation=0
    AND i.effect_receipt_id IS NULL AND i.lease_ref IS NULL AND i.effect_fence_digest IS NULL
    AND i.claimed_workload='' AND i.claimed_lease_ref='' AND i.claimed_fence_digest=''
    AND i.risk<>'READ' AND (i.approval_policy='HUMAN_EACH_EFFECT'
        OR (i.approval_policy='HUMAN_SCOPED' AND (r.id<>root.id OR n.state IN ('QUEUED','RUNNING','SUCCEEDED'))))
    AND d.adapter_owner=@workload AND d.execution_route=@route
    AND c.definition_key NOT IN ('ssh-compose','kubernetes-managed','ssh-managed','ssh-execute','email')
    AND i.operation NOT IN ('github.repository.bundle.publish','mattermost.inbound','mattermost.gate_decisions')
    AND root.state IN ('RUNNING','WAITING_HUMAN') AND r.target_type='AGENT'
    AND ((root.id=r.id AND root.workflow_version_id IS NULL) OR EXISTS (
        SELECT 1 FROM control_plane.workflow_versions version
        WHERE version.id=root.workflow_version_id AND version.id=r.workflow_version_id
            AND version.organization_id=i.organization_id AND version.spec->>'ExecutionMode'='SERVER_DAG_V1'
            AND root.target_type='WORKFLOW' AND n.workflow_business_attempt>0))
    AND EXISTS (SELECT 1 FROM control_plane.owner_gates gate
        WHERE gate.integration_invocation_id=i.id AND gate.organization_id=i.organization_id
            AND gate.root_run_id=root.id AND gate.project_id=r.project_id
            AND gate.scope_kind='PROJECT' AND gate.state='APPROVED' AND gate.decision='APPROVE')
    -- При раннем согласии аренда модели может оставаться активной.
    -- Повторный отбор проверит допуск ровно этого ещё не выданного действия.
    AND ((n.state='RUNNING' AND (r.id<>root.id OR r.source='CONTROL_CENTER'))
        OR (n.state IN ('FAILED','SUCCEEDED') AND n.finished_at IS NOT NULL)
        OR (n.state='QUEUED' AND (r.state='RUNNING' OR (r.id=root.id AND r.state='WAITING_HUMAN')) AND EXISTS (
            SELECT 1 FROM control_plane.session_storage storage
            WHERE storage.session_id=r.session_id AND storage.organization_id=i.organization_id
                AND storage.project_id=r.project_id AND storage.native_checkpoint IS NOT NULL
                AND storage.state='LIVE' AND storage.native_writer_lease_ref IS NULL
                AND storage.native_writer_revision_id IS NULL)))
    AND (n.state='RUNNING' OR NOT EXISTS (SELECT 1 FROM control_plane.runtime_leases active
        WHERE active.node_id=n.id AND active.state='CLAIMED'))
    AND control_plane.runtime_execution_before_deadline(i.organization_id,i.run_id)
ORDER BY i.created_at,i.id
FOR UPDATE OF i SKIP LOCKED
LIMIT 8;
