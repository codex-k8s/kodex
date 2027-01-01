-- name: workflow_rework_names :many
-- Имена берутся из закреплённой версии процесса и узла исходной попытки.
-- Права проверяются при каждом чтении. В историю согласия имена не попадают.
SELECT target.value->>'stepKey', step.value->>'Name', node.display_name
FROM control_plane.owner_gates gate
JOIN control_plane.runs root ON root.id=gate.root_run_id AND root.organization_id=gate.organization_id
    AND root.project_id=gate.project_id AND root.target_type='WORKFLOW'
JOIN control_plane.workflow_versions version ON version.id=root.workflow_version_id
    AND version.organization_id=root.organization_id
JOIN control_plane.workflows workflow ON workflow.id=version.workflow_id
    AND workflow.organization_id=root.organization_id AND workflow.project_id=root.project_id
CROSS JOIN LATERAL jsonb_array_elements(root.workflow_exception_history) episode(value)
CROSS JOIN LATERAL jsonb_array_elements(
     (episode.value->'reworkPlan'->'targets') || (episode.value->'reworkPlan'->'rechecks')
) WITH ORDINALITY AS target(value, position)
JOIN control_plane.run_nodes node ON node.organization_id=root.organization_id
    AND node.root_run_id=root.id AND node.id::text=target.value->>'originNodeId'
    AND node.workflow_step_key=target.value->>'stepKey' AND node.type='AGENT_EXECUTION'
CROSS JOIN LATERAL jsonb_array_elements(version.spec->'Steps') step(value)
JOIN control_plane.agents agent ON agent.organization_id=root.organization_id
    AND agent.project_id=root.project_id AND agent.id=node.agent_id
    AND agent.ref=step.value->>'AgentRef'
WHERE gate.organization_id=$1::uuid AND gate.ref=$2 AND gate.scope_kind='PROJECT'
    AND root.ref=$3 AND ($5='' OR gate.project_id::text=$5)
    AND episode.value->>'gateId'=gate.id::text AND episode.value->>'gateRef'=gate.ref
    AND episode.value->>'kind'='UPSTREAM_REWORK'
    AND episode.value->'reworkPlan'->>'schema'='kodex.workflow-upstream-rework.v1'
    AND step.value->>'Key'=node.workflow_step_key
    AND control_plane.catalog_resource_visible(workflow.organization_id,$4::uuid,'workflow.view','WORKFLOW',
        workflow.id,workflow.project_id,workflow.created_by,jsonb_build_object('PROJECT',workflow.project_id::text),transaction_timestamp())
    AND control_plane.catalog_resource_visible(agent.organization_id,$4::uuid,'agent.view','AGENT',
        agent.id,agent.project_id,agent.created_by,jsonb_build_object('PROJECT',agent.project_id::text),transaction_timestamp())
ORDER BY target.position
