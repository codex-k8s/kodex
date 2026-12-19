-- name: workspace_archive__task_session :one
-- Ожидание ограничено сроком RPC. Строки рабочей области и попытки
-- читаются отдельными запросами уже после получения блокировки.
SELECT (
 SELECT s.id::text FROM control_plane.sessions s
 WHERE s.id=t.session_id AND s.organization_id=t.organization_id
 FOR UPDATE OF s
)
FROM control_plane.session_archive_tasks t
WHERE t.organization_id=@organization_id::uuid AND t.ref=@task_ref AND t.workspace_id IS NOT NULL;
