-- name: interaction_cancel_pending_gate_deliveries :exec
UPDATE control_plane.interaction_deliveries
SET state = CASE WHEN state = 'CLAIMED' AND (gate_id IS NOT NULL OR mattermost_effect_started_at IS NOT NULL)
                 THEN 'UNKNOWN_OUTCOME' ELSE 'CANCELLED' END,
    safe_error_code = CASE WHEN state = 'CLAIMED' AND (gate_id IS NOT NULL OR mattermost_effect_started_at IS NOT NULL)
                           THEN 'INTERACTION_OUTCOME_UNKNOWN' ELSE safe_error_code END,
    lease_ref = NULL,
    fence_digest = NULL,
    workload_instance = NULL,
    lease_expires_at = NULL,
    version = version + 1,
    updated_at = clock_timestamp(),
    completed_at = clock_timestamp()
WHERE state IN ('DUE', 'FAILED', 'CLAIMED')
  AND (gate_id = @gate_id::uuid OR (
    capability_key = 'mattermost.subscription_notifications' AND mattermost_event_type = 'HUMAN_GATE'
    AND completed_at IS NULL AND EXISTS (
      SELECT 1 FROM control_plane.owner_gates gate
      WHERE gate.id = @gate_id::uuid AND gate.organization_id = interaction_deliveries.organization_id
        AND gate.project_id = interaction_deliveries.project_id AND gate.root_run_id = interaction_deliveries.root_run_id
        AND gate.ref = interaction_deliveries.mattermost_snapshot->>'gateRef')))
