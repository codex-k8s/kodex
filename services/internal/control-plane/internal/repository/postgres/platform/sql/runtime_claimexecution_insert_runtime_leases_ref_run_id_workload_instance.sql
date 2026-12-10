-- name: runtime_claimexecution_insert_runtime_leases_ref_run_id_workload_instance :exec
INSERT INTO control_plane.runtime_leases(
    ref,
    organization_id,
    run_id,
    node_id,
    runtime_revision_id,
    workload_instance,
    fence_digest,
    generation,
    state,
    input_digest,
    expires_at,
    writer_admission
)
VALUES ($1, $2::uuid, $3::uuid, $4::uuid, $5::uuid, $6, $7, $8, 'CLAIMED', $9, $10, $11)
