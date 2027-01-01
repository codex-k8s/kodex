-- name: automation_files__sibling_status :one
SELECT d.state,d.lease_ref IS NULL AND d.completed_at IS NOT NULL,
       i.state,i.lease_ref IS NULL,
       (SELECT count(*) FROM control_plane.run_events e
        WHERE e.root_run_id=d.root_run_id AND e.aggregate_ref=i.ref AND e.type='TURN_PROGRESS'
          AND e.run_state=r.state AND e.safe_summary='i18n:INTEGRATION_ACTION_OUTCOME_UNKNOWN'
          AND e.safe_delta->>'IntegrationInvocationRef'=i.ref)
FROM control_plane.runs r
JOIN control_plane.interaction_deliveries d ON d.root_run_id=r.id AND d.ref='int_sibling'
JOIN control_plane.integration_invocations i ON i.run_id=r.id AND i.ref='inv_sibling'
WHERE r.ref=$1;
