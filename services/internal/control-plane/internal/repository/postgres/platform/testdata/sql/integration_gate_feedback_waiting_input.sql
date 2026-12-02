-- name: integration_gate_feedback_waiting_input :exec
UPDATE control_plane.integration_invocations
SET bounded_input=$2::jsonb,input_digest=$3
WHERE ref=$1 AND state='WAITING_APPROVAL';
