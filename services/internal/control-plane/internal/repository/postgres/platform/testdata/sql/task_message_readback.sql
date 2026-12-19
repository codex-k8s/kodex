-- name: task_message_readback :one
SELECT agent.version, binding.version, active.content, original.content,
       active.parent_ref IS NOT DISTINCT FROM original.ref,
       (SELECT count(*) FROM control_plane.instruction_versions v WHERE v.agent_id = agent.id),
       (SELECT count(*) FROM control_plane.audit_events audit
        JOIN control_plane.subjects actor ON actor.id = audit.actor_id
        WHERE actor.ref = 'sys_platform' AND actor.issuer = 'kodex-system'
          AND audit.organization_id = agent.organization_id AND audit.project_id = agent.project_id
          AND audit.action = 'instructions.initial_task_message_upgraded' AND audit.outcome = 'SUCCEEDED'
          AND audit.resource_ref = agent.ref AND audit.correlation_ref = active.ref
          AND audit.actor_id = active.created_by)
FROM control_plane.agents agent
JOIN control_plane.agent_instruction_bindings binding ON binding.agent_id = agent.id
JOIN control_plane.instruction_versions active ON active.id = binding.instruction_id
JOIN control_plane.instruction_versions original ON original.agent_id = agent.id AND original.version_number = 1
WHERE agent.ref = $1;
