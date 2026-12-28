-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

-- И история, и проверка выдачи файла используют один ответ первого хода.
-- Права участника и доступ к самим объектам проверяются отдельно при чтении.
-- +goose StatementBegin
CREATE FUNCTION control_plane.chat_room_answer(tenant uuid, dispatch_ref text)
RETURNS TABLE (body text, files text[])
LANGUAGE sql STABLE SECURITY INVOKER SET search_path = pg_catalog, control_plane
AS $$
SELECT answer.body, ARRAY(
    SELECT output.ref FROM control_plane.artifacts output
    JOIN control_plane.artifact_bindings binding ON binding.artifact_id=output.id
      AND binding.target_kind='RUN_RESULT' AND binding.target_ref=r.ref
    LEFT JOIN control_plane.vfs_result_files folder ON folder.artifact_id=output.id
    WHERE output.organization_id=r.organization_id AND output.project_id=r.project_id
      AND output.run_id=r.id AND output.node_id=answer.node_id AND output.source='AGENT_RESULT'
      AND output.lifecycle_state='ACTIVE' AND output.scan_state IN ('CLEAN','NOT_SCANNED')
      AND (folder.artifact_id IS NOT NULL OR (output.file_name,output.media_type) NOT IN (
           ('result.md','text/markdown'),('workspace-write-result.json','application/json')))
      AND (SELECT count(*) FROM control_plane.artifact_revisions rev WHERE rev.artifact_id=output.id)=1
      AND EXISTS (
          SELECT FROM control_plane.run_events published
          WHERE published.organization_id=r.organization_id AND published.project_id=r.project_id
            AND published.root_run_id=r.id AND published.node_ref=answer.node_ref
            AND published.type='ARTIFACT_AVAILABLE' AND published.artifact_ref=output.ref
            AND published.sequence>answer.final_sequence
      )
    ORDER BY folder.folder_path, output.file_name, output.ref LIMIT 500
)
FROM control_plane.chat_room_dispatches d
JOIN control_plane.chat_rooms room ON room.ref=d.room_ref AND room.organization_id=tenant
JOIN control_plane.runs r ON r.id=d.run_id AND r.organization_id=tenant AND r.root_run_id=r.id
  AND r.target_type='AGENT' AND r.project_id=room.project_id AND r.target_ref=d.agent_ref AND r.source='CONTROL_CENTER'
JOIN control_plane.sessions run_session ON run_session.id=r.session_id AND run_session.organization_id=tenant
JOIN LATERAL (
    SELECT event.safe_delta #>> '{Message,Text}' AS body, node.id AS node_id, node.ref AS node_ref, event.sequence AS final_sequence
    FROM control_plane.session_turns initial
    JOIN control_plane.run_nodes node ON node.organization_id=r.organization_id AND node.run_id=r.id
      AND node.turn_id=initial.id AND node.type='AGENT_EXECUTION' AND node.state='SUCCEEDED'
    JOIN control_plane.run_events event ON event.organization_id=r.organization_id AND event.project_id=r.project_id
      AND event.root_run_id=r.id AND event.safe_delta #>> '{Execution,RunRef}'=r.ref
      AND event.safe_delta #>> '{Execution,SessionRef}'=run_session.ref
      AND event.safe_delta #>> '{Execution,TurnRef}'=initial.ref
      AND event.safe_delta #>> '{Execution,NodeRef}'=node.ref
      AND event.safe_delta #>> '{Execution,Attempt}'=node.attempt::text
    WHERE initial.session_id=r.session_id AND initial.run_id=r.id AND initial.turn_number=1
      AND r.state='SUCCEEDED'
      AND event.sequence > (
          SELECT MAX(started.sequence) FROM control_plane.run_events started
          WHERE started.organization_id=r.organization_id AND started.project_id=r.project_id
            AND started.root_run_id=r.id AND started.type='TURN_STARTED' AND started.node_ref=node.ref
            AND started.safe_delta #>> '{Execution,TurnRef}'=initial.ref
            AND started.safe_delta #>> '{Execution,Attempt}'=node.attempt::text
      )
      AND event.safe_delta #>> '{Message,Source,Origin}'='ORDINARY'
      AND event.safe_delta #>> '{Message,Phase}'='FINAL'
      AND event.safe_delta #>> '{Message,Text}'<>''
    ORDER BY event.sequence DESC LIMIT 1
) answer ON true
WHERE d.ref=dispatch_ref AND d.organization_id=tenant
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION control_plane.chat_room_answer(uuid,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION control_plane.chat_room_answer(uuid,text) TO control_plane_runtime;

-- Членство даёт доступ только к опубликованному файлу. Оно не меняет
-- private_file_origin_allowed и не даёт прав на запуск, сессию или запись.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION control_plane.private_file_allowed(tenant uuid, actor uuid, file_id uuid)
RETURNS boolean LANGUAGE sql STABLE SECURITY INVOKER SET search_path = pg_catalog, control_plane
AS $$
    SELECT control_plane.private_file_origin_allowed(tenant,actor,file_id) OR EXISTS (
        SELECT 1 FROM control_plane.artifact_heads h
        JOIN control_plane.artifact_revisions rev ON rev.artifact_id=h.id AND rev.id=h.current_revision_id
        JOIN control_plane.attachment_set_items i ON i.artifact_id=h.id AND i.artifact_revision=rev.revision
        JOIN control_plane.chat_room_messages m ON m.attachment_set_id=i.attachment_set_id AND m.author_id=h.created_by
        JOIN control_plane.chat_rooms room ON room.ref=m.room_ref AND room.organization_id=m.organization_id
        JOIN control_plane.subjects s ON s.id=actor AND s.organization_id=tenant AND s.ref=ANY(room.user_refs)
        WHERE h.organization_id=tenant AND h.id=file_id AND h.run_id IS NULL AND h.lifecycle_state='ACTIVE'
          AND room.organization_id=tenant AND room.project_id=h.project_id
          AND NOT EXISTS (SELECT FROM control_plane.artifact_revisions other WHERE other.artifact_id=h.id AND other.id<>rev.id)
          AND control_plane.chat_project_access(tenant,actor,h.project_id)
    ) OR EXISTS (
        SELECT FROM control_plane.artifact_heads h
        JOIN control_plane.chat_room_dispatches d ON d.run_id=h.run_id AND d.organization_id=tenant
        JOIN control_plane.chat_rooms room ON room.ref=d.room_ref AND room.organization_id=tenant AND room.project_id=h.project_id
        JOIN control_plane.subjects s ON s.id=actor AND s.organization_id=tenant AND s.active AND s.ref=ANY(room.user_refs)
        WHERE h.organization_id=tenant AND h.id=file_id AND h.lifecycle_state='ACTIVE'
          AND control_plane.chat_project_access(tenant,actor,h.project_id)
          AND EXISTS (SELECT FROM control_plane.chat_room_answer(tenant,d.ref) published WHERE h.ref=ANY(published.files))
    )
$$;
-- +goose StatementEnd
RESET ROLE;
