-- name: chat_room_history :many
WITH timeline AS (
    SELECT ref,created_at,false AS is_agent FROM control_plane.chat_room_messages
    WHERE organization_id=@tenant::uuid AND room_ref=@room
    UNION ALL
    SELECT ref,created_at,true FROM control_plane.chat_room_dispatches
    WHERE organization_id=@tenant::uuid AND room_ref=@room
), windowed AS (
    SELECT * FROM timeline
    WHERE (@single::text='' OR ref=@single)
      AND (@cursor::text='' OR (created_at,ref)<(SELECT created_at,ref FROM timeline WHERE ref=@cursor))
    ORDER BY created_at DESC, ref DESC LIMIT 31
)
SELECT w.ref, s.ref AS author, s.display_name, w.is_agent, m.body, w.created_at, COALESCE(m.reply_ref,''), m.mentions,
       ARRAY(SELECT item.artifact_ref FROM control_plane.attachment_set_items item
             WHERE item.attachment_set_id=m.attachment_set_id ORDER BY item.position), 'SENT' AS status
FROM windowed w
JOIN control_plane.chat_room_messages m ON m.ref=w.ref AND m.room_ref=@room AND m.organization_id=@tenant AND NOT w.is_agent
JOIN control_plane.subjects s ON s.id=m.author_id AND s.organization_id=@tenant
UNION ALL
SELECT w.ref, a.ref, a.name, w.is_agent, COALESCE(answer.body,''), w.created_at, d.message_ref, '{}'::text[],
       -- Файлы завершённого ответа проходят ту же проверку прав, что и вложения людей.
       -- Служебные файлы зарезервированы только в корне выдачи исполнителя.
       ARRAY(SELECT output.ref FROM control_plane.artifacts output
             LEFT JOIN control_plane.vfs_result_files folder ON folder.artifact_id=output.id
             WHERE output.organization_id=r.organization_id AND output.project_id=r.project_id
               AND output.run_id=r.id AND output.node_id=answer.node_id AND output.source='AGENT_RESULT'
               AND output.lifecycle_state='ACTIVE' AND output.scan_state IN ('CLEAN','NOT_SCANNED')
               AND (folder.artifact_id IS NOT NULL OR (output.file_name,output.media_type) NOT IN (
                   ('result.md','text/markdown'),('workspace-write-result.json','application/json')))
             ORDER BY folder.folder_path, output.file_name, output.ref LIMIT 500), r.state::text
FROM windowed w
JOIN control_plane.chat_room_dispatches d ON d.ref=w.ref AND d.room_ref=@room AND d.organization_id=@tenant AND w.is_agent
JOIN control_plane.runs r ON r.id=d.run_id AND r.organization_id=d.organization_id AND r.root_run_id=r.id
  AND r.target_type='AGENT' AND r.project_id=@project::uuid AND r.target_ref=d.agent_ref AND r.source='CONTROL_CENTER'
JOIN control_plane.agents a ON a.organization_id=@tenant AND a.project_id=r.project_id AND a.ref=d.agent_ref
JOIN control_plane.sessions run_session ON run_session.id=r.session_id AND run_session.organization_id=@tenant
LEFT JOIN LATERAL (
    -- При смене аренды исполнитель может выпустить ещё один FINAL с другим ref.
    -- Публикуем только последний ответ успешно завершённого хода.
    SELECT event.safe_delta #>> '{Message,Text}' AS body, node.id AS node_id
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
ORDER BY 6 DESC,1 DESC
