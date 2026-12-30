-- name: coordinator_retry__release :one
-- Только сеанс без управляемой рабочей области. При наличии рабочей области право
-- записи сохраняется до штатного подтверждения UNBOUND_STOP контроллером.
WITH released AS (
 UPDATE control_plane.session_storage storage
 SET native_writer_lease_ref=NULL,native_writer_revision_id=NULL,version=storage.version+1,updated_at=clock_timestamp()
 FROM control_plane.runtime_leases lease,control_plane.coordinator_failures failure,control_plane.runtime_revisions revision
 WHERE storage.organization_id=@organization_id::uuid AND storage.session_id=@session_id::uuid
   AND storage.state='LIVE' AND storage.native_checkpoint IS NOT NULL AND storage.content_generation>0
   AND lease.id=@lease_id::uuid AND lease.organization_id=storage.organization_id AND lease.state='COMPLETED'
   AND failure.lease_id=lease.id AND failure.node_id=lease.node_id AND failure.failure_phase='BEFORE_TURN_SUBMISSION'
   AND failure.effect_state='NONE' AND lease.generation=1 AND revision.id=lease.runtime_revision_id
   AND revision.node_id=lease.node_id AND revision.session_id=storage.session_id
   AND storage.native_writer_lease_ref=lease.ref AND storage.native_writer_revision_id=revision.id
   AND NOT EXISTS (SELECT 1 FROM control_plane.session_workspace_storage ws WHERE ws.session_id=storage.session_id)
 RETURNING storage.session_id
)
SELECT EXISTS(SELECT 1 FROM released) OR EXISTS(
 SELECT 1 FROM control_plane.session_workspace_storage ws WHERE ws.session_id=@session_id::uuid
  AND ws.organization_id=@organization_id::uuid AND ws.state='WRITER_PENDING' AND ws.writer_lease_id=@lease_id::uuid
  AND ws.writer_acknowledgement IS NULL AND ws.quiescence_record IS NULL);
