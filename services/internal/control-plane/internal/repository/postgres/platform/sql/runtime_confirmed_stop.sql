-- name: runtime_confirmed_stop :execrows
UPDATE control_plane.runs root
SET state = 'CANCELLED', result_summary = 'i18n:RUNTIME_INTERRUPTED', safe_error_code = '', safe_error_message = '',
    finished_at = clock_timestamp(), updated_at = clock_timestamp(), version = version + 1
WHERE root.organization_id = @organization_id::uuid AND root.id = @root_run_id::uuid
  AND root.id = root.root_run_id AND root.target_type = 'AGENT' AND root.state = 'RUNNING'
  AND EXISTS (
    SELECT 1 FROM control_plane.runtime_leases lease
    JOIN control_plane.run_nodes node ON node.id = lease.node_id AND node.run_id = root.id
    JOIN control_plane.session_turns turn ON turn.id = node.turn_id AND turn.session_id = root.session_id
    JOIN control_plane.work_message_deliveries delivery ON delivery.session_id = turn.session_id
      AND delivery.claim_lease_id = lease.id AND delivery.claim_generation = lease.generation
    JOIN control_plane.work_messages message ON message.id = delivery.message_id
      AND message.organization_id = root.organization_id AND message.root_run_id = root.id
    WHERE lease.id = @lease_id::uuid AND lease.run_id = root.id AND lease.state = 'CLAIMED'
      AND lease.organization_id = root.organization_id AND node.type = 'AGENT_EXECUTION'
      AND message.mode = 'STOP' AND delivery.state = 'STOPPED'
  )
  AND NOT EXISTS (
    SELECT 1 FROM control_plane.run_nodes sibling
    WHERE sibling.root_run_id = root.id AND sibling.id <> @node_id::uuid AND sibling.type <> 'ROOT_PROCESS'
      AND sibling.state IN ('PLANNED', 'QUEUED', 'RUNNING', 'WAITING')
  )
