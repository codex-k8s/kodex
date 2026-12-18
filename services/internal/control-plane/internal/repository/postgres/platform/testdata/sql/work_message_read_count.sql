SELECT count(*)
FROM control_plane.audit_events
WHERE resource_ref = $1 AND resource_kind = 'ARTIFACT'
  AND action = 'runtime.execution.work-message.attachments.read' AND outcome = 'SUCCEEDED';
