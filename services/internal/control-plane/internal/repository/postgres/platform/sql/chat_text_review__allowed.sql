-- name: chat_text_review__allowed :one
-- Личный чат может запросить решение лишь у автора с текущим правом его принять.
SELECT EXISTS (
    SELECT 1 FROM control_plane.runtime_revisions rev
    JOIN control_plane.runtime_leases lease ON lease.runtime_revision_id=rev.id AND lease.organization_id=rev.organization_id
        AND lease.generation=rev.generation AND lease.run_id=rev.run_id AND lease.node_id=rev.node_id
    JOIN control_plane.run_nodes node ON node.id=rev.node_id AND node.organization_id=rev.organization_id
        AND node.run_id=rev.run_id AND node.root_run_id=rev.run_id AND node.turn_id=rev.turn_id
        AND node.agent_id=rev.agent_id AND node.attempt=rev.attempt AND node.type='AGENT_EXECUTION'
    JOIN control_plane.runs root ON root.id=rev.run_id AND root.root_run_id=root.id AND root.organization_id=rev.organization_id
        AND root.project_id=rev.project_id AND root.session_id=rev.session_id
    JOIN control_plane.session_turns turn ON turn.id=rev.turn_id AND turn.organization_id=root.organization_id
        AND turn.session_id=root.session_id AND turn.run_id=root.id AND turn.state='RUNNING'
    JOIN control_plane.agents agent ON agent.id=node.agent_id AND agent.organization_id=root.organization_id
        AND agent.project_id=root.project_id AND agent.ref=root.target_ref
    JOIN control_plane.projects project ON project.id=root.project_id AND project.organization_id=root.organization_id AND project.lifecycle='ACTIVE'
    JOIN control_plane.subjects actor ON actor.id=root.initiated_by AND actor.organization_id=root.organization_id AND actor.active AND actor.kind='USER'
    JOIN control_plane.catalog_access_targets target ON target.organization_id=root.organization_id AND target.id=root.id AND target.kind='RUN'
    WHERE rev.organization_id=@organization_id::uuid AND rev.id=@revision_id::uuid AND lease.id=@lease_id::uuid
        AND lease.state='CLAIMED' AND lease.expires_at>clock_timestamp() AND node.state='RUNNING'
        AND root.target_type='AGENT' AND root.source='CONTROL_CENTER' AND root.workflow_version_id IS NULL
        AND root.state='RUNNING' AND rev.root_run_id=root.id AND rev.safe_snapshot->>'assistantScope'='NONE'
        AND agent.enabled AND agent.system_key IS NULL AND agent.state IN ('READY','RUNNING')
        AND 'platform.gate.request'=ANY(agent.capabilities) AND 'platform.gate.request'=ANY(rev.capabilities)
        AND control_plane.catalog_resource_visible(root.organization_id,actor.id,'run.view','RUN',
            root.id,root.project_id,target.owner_id,target.related_ids,statement_timestamp())
        AND control_plane.catalog_resource_visible(root.organization_id,actor.id,'gate.resolve','OWNER_GATE',
            NULL,root.project_id,actor.id,jsonb_build_object('PROJECT',root.project_id::text,'RUN',root.id::text),statement_timestamp())
        AND NOT EXISTS (SELECT 1 FROM control_plane.run_nodes other WHERE other.root_run_id=root.id
            AND other.id<>node.id AND other.state IN ('QUEUED','RUNNING','WAITING') AND other.type='AGENT_EXECUTION')
        AND NOT EXISTS (SELECT 1 FROM control_plane.owner_gates other WHERE other.root_run_id=root.id AND other.state='OPEN')
        AND NOT EXISTS (SELECT 1 FROM control_plane.integration_invocations i WHERE i.node_id=node.id
            AND i.state IN ('READY','WAITING_APPROVAL','RUNNING','UNKNOWN_OUTCOME'))
        AND NOT EXISTS (SELECT 1 FROM control_plane.required_workflow_launches w WHERE w.origin_run_id=root.id AND w.state='OPEN')
);
