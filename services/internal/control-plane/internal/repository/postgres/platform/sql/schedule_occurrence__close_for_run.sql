-- name: schedule_occurrence__close_for_run :many
WITH closed AS (
    UPDATE control_plane.schedule_occurrences
    SET state = @state::text,
        lease_ref = NULL,
        fence_digest = NULL,
        workload_instance = NULL,
        lease_expires_at = NULL,
        completed_at = clock_timestamp(),
        version = version + 1,
        updated_at = clock_timestamp()
    WHERE organization_id = @organization_id::uuid
      AND run_id = @run_id::uuid
      AND state = 'MATERIALIZED'
      AND @state::text IN ('COMPLETED', 'FAILED', 'CANCELLED')
    RETURNING id, schedule_id
), recorded AS (
    UPDATE control_plane.schedules schedule
    SET last_run_at = clock_timestamp(), updated_at = clock_timestamp()
    WHERE schedule.organization_id = @organization_id::uuid
      AND @state::text IN ('COMPLETED', 'FAILED')
      AND schedule.id IN (SELECT schedule_id FROM closed)
)
SELECT id::text FROM closed ORDER BY id;
