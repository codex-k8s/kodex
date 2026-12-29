-- name: workspace_observation__lease :one
SELECT workspace.id::text,workspace.ref,workspace.generation,workspace.state,workspace.version,
       COALESCE(workspace.writer_lease_id::text,''),COALESCE(workspace.writer_acknowledgement,''),COALESCE(workspace.quiescence_record,''),workspace.block_reason,workspace.writer_released,
       lease.id::text,lease.fence_digest,lease.generation,lease.state,lease.expires_at,
       revision.ref,revision.generation,revision.revision_digest,revision.attempt,revision.safe_snapshot,
       owner.organization_ref,owner.project_ref,owner.session_ref,owner.agent_ref,run.ref,execution.node_ref,execution.turn_ref,lease.input_digest,
       run.project_id::text,
       (execution.active AND run.state IN ('QUEUED','RUNNING') AND owner.active) AS active
FROM control_plane.runtime_leases lease
JOIN control_plane.runtime_revisions revision ON revision.id=lease.runtime_revision_id
    AND revision.organization_id=lease.organization_id AND revision.run_id=lease.run_id AND revision.node_id=lease.node_id
    AND revision.generation=lease.generation AND revision.input_digest=lease.input_digest
JOIN control_plane.runs run ON run.id=lease.run_id AND run.organization_id=lease.organization_id
    AND run.session_id=revision.session_id AND run.project_id=revision.project_id AND run.root_run_id=revision.root_run_id
-- Сначала выбираем конкретную аренду и ревизию. Два зависимых блока
-- ограничивают перебор перестановок при планировании. OFFSET 0 сохраняет
-- границы блоков без ограничения числа строк. Обе блокировки остаются снаружи.
CROSS JOIN LATERAL (
    SELECT node.ref AS node_ref,turn.ref AS turn_ref,
           (root.state IN ('QUEUED','RUNNING','WAITING_HUMAN') AND initiator.active
               AND node.state IN ('QUEUED','RUNNING')
               AND node.turn_id=revision.turn_id AND node.attempt=revision.attempt) AS active
    FROM control_plane.runs root
    JOIN control_plane.subjects initiator ON initiator.id=root.initiated_by AND initiator.organization_id=root.organization_id
    JOIN control_plane.run_nodes node ON node.id=lease.node_id AND node.organization_id=lease.organization_id
        AND node.run_id=run.id AND node.root_run_id=root.id AND node.agent_id=revision.agent_id
    JOIN control_plane.session_turns turn ON turn.id=revision.turn_id AND turn.organization_id=lease.organization_id
        AND turn.run_id=run.id AND turn.session_id=run.session_id
    WHERE root.id=run.root_run_id AND root.organization_id=lease.organization_id
        AND root.root_run_id=root.id AND root.project_id=run.project_id AND root.initiated_by=run.initiated_by
        -- Решение уже могло назначить узлу следующий ход. Завершившаяся
        -- попытка подтверждает остановку только своего писателя. Для BIND
        -- по-прежнему требуется текущий ход и попытка в признаке active.
        AND ((node.turn_id=revision.turn_id AND node.attempt=revision.attempt)
            OR (node.attempt>revision.attempt AND node.turn_id<>revision.turn_id
                AND lease.state IN ('COMPLETED','EXPIRED','CANCELLED')
                AND turn.state IN ('COMPLETED','FAILED','CANCELLED')))
    OFFSET 0
) execution
CROSS JOIN LATERAL (
    SELECT organization.ref AS organization_ref,project.ref AS project_ref,session.ref AS session_ref,
           agent.ref AS agent_ref,session.target_type,
           (project.lifecycle='ACTIVE' AND agent.enabled AND agent.state IN ('READY','RUNNING')) AS active
    FROM control_plane.sessions session
    JOIN control_plane.agents agent ON agent.id=revision.agent_id AND agent.organization_id=lease.organization_id
        AND agent.project_id=run.project_id
    JOIN control_plane.projects project ON project.id=run.project_id AND project.organization_id=lease.organization_id
    JOIN control_plane.organizations organization ON organization.id=lease.organization_id
    WHERE session.id=run.session_id AND session.organization_id=lease.organization_id AND session.project_id=run.project_id
    OFFSET 0
) owner
JOIN control_plane.session_workspace_storage workspace ON workspace.session_id=run.session_id
    AND workspace.organization_id=lease.organization_id AND workspace.project_id=run.project_id AND workspace.agent_id=revision.agent_id
    AND workspace.workflow_version_id IS NOT DISTINCT FROM
        CASE WHEN owner.target_type='WORKFLOW' THEN run.workflow_version_id END
WHERE lease.organization_id=@organization_id::uuid AND lease.ref=@lease_ref
    AND control_plane.workspace_session_scope_matches(run.session_id,revision.agent_id,workspace.workflow_version_id)
FOR UPDATE OF lease,workspace NOWAIT;
