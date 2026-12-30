-- name: ordinary_gate__lock_source :one
-- Первая команда берёт общую с CompleteExecution блокировку. После ожидания
-- результаты и состояние узла читаются отдельным запросом с новым снимком.
SELECT node.id::text,invocation.id::text
FROM control_plane.integration_invocations invocation
JOIN control_plane.run_nodes node ON node.organization_id=invocation.organization_id
 AND node.id=invocation.node_id AND node.run_id=invocation.run_id AND node.type='AGENT_EXECUTION'
JOIN control_plane.runs root ON root.id=node.run_id AND root.root_run_id=root.id AND root.id=node.root_run_id
 AND root.organization_id=node.organization_id AND root.workflow_version_id IS NULL
 AND root.project_id IS NOT NULL AND root.target_type='AGENT' AND root.state IN ('RUNNING','WAITING_HUMAN')
JOIN control_plane.agents agent ON agent.organization_id=root.organization_id AND agent.project_id=root.project_id
 AND agent.id=node.agent_id AND agent.system_key IS NULL
JOIN control_plane.owner_gates gate ON gate.organization_id=root.organization_id AND gate.project_id=root.project_id
 AND gate.root_run_id=root.id AND gate.integration_invocation_id=invocation.id AND gate.scope_kind='PROJECT'
 AND gate.kubernetes_child_id IS NULL
WHERE invocation.organization_id=@organization_id::uuid
 AND (@invocation_id='' OR invocation.id=NULLIF(@invocation_id,'')::uuid)
 AND (@node_id='' OR node.id=NULLIF(@node_id,'')::uuid)
 AND (@invocation_ref='' OR invocation.ref=@invocation_ref)
 AND (@node_id<>'' OR @invocation_id<>'' OR @invocation_ref<>'')
 AND node.owner_rework_gate_id IS NULL AND invocation.operation<>'github.repository.bundle.publish'
 AND (@node_id='' OR EXISTS (
   SELECT 1 FROM control_plane.subjects initiator
   JOIN control_plane.catalog_access_targets target ON target.organization_id=initiator.organization_id
     AND target.kind='AGENT' AND target.id=agent.id
   WHERE initiator.id=root.initiated_by AND initiator.organization_id=root.organization_id AND initiator.active
     AND control_plane.catalog_resource_visible(root.organization_id,initiator.id,'agent.launch','AGENT',
       target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp(),false)))
ORDER BY invocation.ref COLLATE "C" LIMIT 1
FOR UPDATE OF root;
