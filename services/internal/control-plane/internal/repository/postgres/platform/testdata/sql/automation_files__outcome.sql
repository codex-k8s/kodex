-- Сверка единственного исхода с зафиксированной версией корня.
SELECT count(*), coalesce(bool_and(e.event_type=r.state AND e.source_run_version=r.version AND e.state='PENDING'),false)
FROM control_plane.runs r JOIN control_plane.automation_events e ON e.source_run_id=r.id AND e.organization_id=r.organization_id
WHERE r.ref=$1;
