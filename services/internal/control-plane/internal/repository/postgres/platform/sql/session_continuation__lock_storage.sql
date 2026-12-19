-- name: session_continuation__lock_storage :one
-- Сессия уже заблокирована. Наблюдение остановки использует собственную
-- блокировку рабочего каталога, поэтому перед новой командой удерживаем и её.
WITH workspace AS MATERIALIZED (
    SELECT id FROM control_plane.session_workspace_storage
    WHERE organization_id=@organization_id::uuid AND session_id=@session_id::uuid
    ORDER BY id FOR SHARE NOWAIT
), native AS MATERIALIZED (
    SELECT session_id FROM control_plane.session_storage
    WHERE organization_id=@organization_id::uuid AND session_id=@session_id::uuid
    FOR SHARE NOWAIT
)
SELECT (SELECT count(*) FROM workspace), (SELECT count(*) FROM native);
