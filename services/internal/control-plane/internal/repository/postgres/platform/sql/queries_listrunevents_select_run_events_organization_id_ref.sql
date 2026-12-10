-- name: queries_listrunevents_select_run_events_organization_id_ref :many
SELECT event.ref,
       root.ref,
       event.sequence,
       event.type,
       COALESCE(event.node_ref, ''),
       COALESCE(event.edge_ref, ''),
       COALESCE(event.gate_ref, ''),
       COALESCE(event.artifact_ref, ''),
       event.safe_summary,
       event.safe_progress,
       COALESCE(event.run_state, ''),
       COALESCE(event.node_state, ''),
       event.safe_delta,
       event.actor_kind,
       event.actor_ref,
       event.actor_name,
       event.message_kind,
       event.tool_call,
       event.occurred_at,
       event.aggregate_ref,
       COALESCE(pump_turn.ref, '')
FROM control_plane.run_events event
JOIN control_plane.runs root ON root.id = event.root_run_id
LEFT JOIN LATERAL (
    SELECT turn.ref
    FROM control_plane.run_nodes node
    JOIN control_plane.session_turns turn ON turn.id = node.turn_id
      AND turn.organization_id = root.organization_id
      AND turn.run_id = root.id AND turn.session_id = root.session_id
    WHERE root.work_message_pump AND node.organization_id = root.organization_id
      AND node.root_run_id = root.id AND node.run_id = root.id
      AND node.type = 'ROOT_PROCESS' AND node.parent_node_id IS NULL
    ORDER BY turn.turn_number
    LIMIT 1
) pump_turn ON TRUE
WHERE event.organization_id = $1::uuid
  AND root.ref = $2
  AND event.sequence > $3
ORDER BY event.sequence
LIMIT $4
