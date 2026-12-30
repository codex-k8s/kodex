-- Только изолированная база. Используется настоящее событие завершения.
SELECT e.id::text FROM control_plane.automation_events e
JOIN control_plane.runs r ON r.id=e.source_run_id
WHERE r.ref=$1 AND e.state='PENDING' AND r.state='SUCCEEDED';
