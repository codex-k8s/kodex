-- name: interaction_approval_pending :one
SELECT EXISTS (
    SELECT 1 FROM control_plane.interaction_deliveries d
    WHERE d.organization_id=@organization_id::uuid AND d.connection_id=@connection_id::uuid
      AND d.connection_version=@connection_version AND d.approval_gate_id IS NOT NULL
      AND d.capability_key IN ('mattermost.notifications','mattermost.result_mirror')
      AND (d.state IN ('WAITING_APPROVAL','DUE','CLAIMED')
           OR (d.state='FAILED' AND d.attempt<d.execution_max_attempts))
);
