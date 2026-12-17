-- Проверка уникальности новой сборки и отсутствия лишних запусков.
SELECT count(DISTINCT session.id),count(run.id),
  (SELECT count(*) FROM control_plane.audit_events
     WHERE action='role_image.launch_build' AND resource_kind='ROLE_IMAGE_RECIPE' AND resource_ref=$2),
  (SELECT count(*) FROM control_plane.outbox_events
     WHERE convert_from(payload, 'UTF8')::jsonb->>'eventName'='ROLE_IMAGE_RECIPE_CHANGED'
       AND convert_from(payload, 'UTF8')::jsonb->>'projectRef'=$1
       AND convert_from(payload, 'UTF8')::jsonb->>'aggregateRef'=$2
       AND (convert_from(payload, 'UTF8')::jsonb->>'aggregateVersion')::bigint=$3)
FROM control_plane.projects project
JOIN control_plane.sessions session ON session.project_id=project.id
LEFT JOIN control_plane.runs run ON run.session_id=session.id WHERE project.ref=$1;
