-- name: run_history_pump_turn :one
SELECT COALESCE((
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
), '')
FROM control_plane.runs root
WHERE root.organization_id = @organization_id::uuid
  AND root.ref = @root_run_ref AND root.id = root.root_run_id
