-- name: coordinator_retry__record :exec
INSERT INTO control_plane.coordinator_failures(node_id,lease_id,failure_phase,effect_state,retry_disposition,retry_not_before)
VALUES (@node_id::uuid,@lease_id::uuid,@phase,@effect,@disposition,
        CASE WHEN @delay_seconds::integer>0 THEN clock_timestamp()+make_interval(secs=>@delay_seconds::integer) END);
