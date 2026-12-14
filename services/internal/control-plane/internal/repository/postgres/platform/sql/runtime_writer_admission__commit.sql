-- name: runtime_writer_admission__commit :exec
UPDATE control_plane.runtime_leases lease SET writer_admission='ADMITTED'
WHERE lease.organization_id=@organization_id::uuid AND lease.ref=@lease_ref
    AND lease.generation=@generation AND lease.runtime_revision_id=@revision_id::uuid
    AND lease.state='CLAIMED' AND lease.expires_at>clock_timestamp() AND lease.writer_admission='PENDING'
    AND control_plane.runtime_execution_before_deadline(lease.organization_id,lease.run_id);
