-- name: runtime_claim__fail_graph :many
WITH graph AS MATERIALIZED (
    SELECT id FROM control_plane.runs
    WHERE organization_id = @organization_id::uuid AND root_run_id = @root_run_id::uuid
    ORDER BY id FOR UPDATE
), failed_runs AS (
    UPDATE control_plane.runs SET state = 'FAILED', safe_error_code = @safe_error_code,
        safe_error_message = '', finished_at = clock_timestamp(), updated_at = clock_timestamp(), version = version + 1
    WHERE id IN (SELECT id FROM graph) AND state IN ('QUEUED', 'RUNNING', 'WAITING_HUMAN', 'CANCELLING')
    RETURNING ref
), closed_nodes AS (
    UPDATE control_plane.run_nodes
    SET state = CASE WHEN materialization_state='PLANNED' THEN 'CANCELLED'
                     WHEN id = @failed_node_id::uuid OR type = 'ROOT_PROCESS' THEN 'FAILED'
                     ELSE 'CANCELLED' END,
        safe_error_code = @safe_error_code, safe_error_message = '', progress_summary = '', next_actions = '{}',
        finished_at = clock_timestamp(), version = version + 1
    WHERE run_id IN (SELECT id FROM graph) AND state IN ('PLANNED', 'QUEUED', 'RUNNING', 'WAITING')
    RETURNING ref, state
), closed_leases AS (
    UPDATE control_plane.runtime_leases SET state = 'CANCELLED', updated_at = clock_timestamp()
    WHERE run_id IN (SELECT id FROM graph) AND state = 'CLAIMED'
), closed_turns AS (
    UPDATE control_plane.session_turns SET state = 'FAILED', completed_at = clock_timestamp()
    WHERE run_id IN (SELECT id FROM graph) AND state IN ('QUEUED', 'RUNNING')
), closed_occurrences AS (
    UPDATE control_plane.schedule_occurrences SET state = 'FAILED', lease_ref = NULL,
        fence_digest = NULL, workload_instance = NULL, lease_expires_at = NULL,
        completed_at = clock_timestamp(), version = version + 1, updated_at = clock_timestamp()
    WHERE organization_id = @organization_id::uuid
      AND run_id IN (SELECT id FROM graph) AND state IN ('DUE', 'CLAIMED', 'MATERIALIZED')
    RETURNING id
), closed_repository_bundles AS (
    UPDATE control_plane.repository_bundle_publications
    SET state=CASE WHEN continuation_state='BLOCKED' THEN state WHEN effect_started_at IS NULL THEN 'CANCELLED' ELSE 'UNKNOWN_OUTCOME' END,
        failure_code=CASE WHEN continuation_state='BLOCKED' THEN failure_code ELSE 'AUTHORITY_CHANGED' END,
        continuation_state=CASE WHEN continuation_state='BLOCKED' THEN 'CANCELLED' ELSE continuation_state END,
        continuation_code=CASE WHEN continuation_state='BLOCKED' THEN '' ELSE continuation_code END,
        claimant='',fence='',lease_expires_at=NULL,invocation_lease_ref='',version=version+1,
        completed_at=CASE WHEN continuation_state='BLOCKED' THEN completed_at WHEN effect_started_at IS NULL THEN clock_timestamp() ELSE NULL END,
        updated_at=clock_timestamp()
    WHERE organization_id = @organization_id::uuid AND origin_run_id IN (SELECT id FROM graph)
      AND (state IN ('WAITING_APPROVAL','QUEUED','CLAIMED','EFFECT_STARTED','UNKNOWN_OUTCOME') OR continuation_state='BLOCKED')
), closed_invocations AS (
    UPDATE control_plane.integration_invocations
    SET state = CASE WHEN operation='github.repository.bundle.publish' AND EXISTS (SELECT 1 FROM control_plane.repository_bundle_publications publication WHERE publication.integration_invocation_id=integration_invocations.id AND publication.effect_started_at IS NULL) THEN 'CANCELLED' WHEN state = 'RUNNING' AND risk <> 'READ' THEN 'UNKNOWN_OUTCOME' ELSE 'CANCELLED' END, lease_ref = NULL,
        effect_fence_digest = NULL, workload_instance = NULL, lease_expires_at = NULL,
        safe_error_code = CASE WHEN operation='github.repository.bundle.publish' AND EXISTS (SELECT 1 FROM control_plane.repository_bundle_publications publication WHERE publication.integration_invocation_id=integration_invocations.id AND publication.effect_started_at IS NULL) THEN @safe_error_code WHEN state = 'RUNNING' AND risk <> 'READ' THEN 'INTEGRATION_OUTCOME_UNKNOWN' ELSE @safe_error_code END,
        version = version + 1, updated_at = clock_timestamp()
    WHERE organization_id = @organization_id::uuid AND run_id IN (SELECT id FROM graph)
      AND state IN ('WAITING_APPROVAL', 'READY', 'RUNNING')
    RETURNING ref, node_id, state
), closed_gates AS (
    UPDATE control_plane.owner_gates gate
    SET state = CASE WHEN gate.id=NULLIF(@expired_gate_id,'')::uuid THEN 'EXPIRED' ELSE 'CANCELLED' END,
        decision = CASE WHEN gate.id=NULLIF(@expired_gate_id,'')::uuid THEN NULL ELSE 'CANCEL' END,
        decision_comment = @summary::text,
        resolved_by = CASE WHEN gate.id=NULLIF(@expired_gate_id,'')::uuid THEN NULL ELSE @actor_id::uuid END,
        resolved_at = clock_timestamp(), version = version + 1
    WHERE organization_id = @organization_id::uuid AND root_run_id = @root_run_id::uuid AND state = 'OPEN'
    RETURNING gate.id, gate.ref, gate.node_id, gate.state, gate.organization_id, gate.project_id, gate.root_run_id
), closed_gate_deliveries AS (
    UPDATE control_plane.interaction_deliveries delivery
    SET state = CASE WHEN delivery.state = 'CLAIMED' AND (delivery.gate_id IS NOT NULL OR delivery.mattermost_effect_started_at IS NOT NULL)
                     THEN 'UNKNOWN_OUTCOME' ELSE 'CANCELLED' END,
        safe_error_code = CASE WHEN delivery.state = 'CLAIMED' AND (delivery.gate_id IS NOT NULL OR delivery.mattermost_effect_started_at IS NOT NULL)
                               THEN 'INTERACTION_OUTCOME_UNKNOWN' ELSE delivery.safe_error_code END,
        lease_ref = NULL, fence_digest = NULL, workload_instance = NULL, lease_expires_at = NULL,
        version = version + 1, updated_at = clock_timestamp(), completed_at = clock_timestamp()
    WHERE delivery.state IN ('WAITING_APPROVAL', 'DUE', 'FAILED', 'CLAIMED')
      AND EXISTS (
        SELECT 1 FROM closed_gates gate
        WHERE (delivery.gate_id = gate.id OR (
            delivery.capability_key = 'mattermost.subscription_notifications' AND delivery.mattermost_event_type = 'HUMAN_GATE'
            AND delivery.completed_at IS NULL AND gate.organization_id = delivery.organization_id
            AND gate.project_id = delivery.project_id AND gate.root_run_id = delivery.root_run_id
            AND gate.ref = delivery.mattermost_snapshot->>'gateRef'))
    )
)
SELECT 'RUN'::text AS kind, ref, ''::text AS node_ref, 'FAILED'::text AS state FROM failed_runs
UNION ALL
SELECT 'NODE', ref, ref, state FROM closed_nodes
UNION ALL
SELECT 'GATE', gate.ref, node.ref, gate.state FROM closed_gates gate
JOIN control_plane.run_nodes node ON node.id = gate.node_id
UNION ALL
SELECT 'SCHEDULE_OCCURRENCE', id::text, '', 'FAILED' FROM closed_occurrences
UNION ALL
SELECT 'INVOCATION', invocation.ref, node.ref, invocation.state
FROM closed_invocations invocation
JOIN control_plane.run_nodes node ON node.id = invocation.node_id
WHERE invocation.state = 'UNKNOWN_OUTCOME'
ORDER BY kind, ref
