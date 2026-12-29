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
SELECT w.ref, s.ref AS author, s.display_name, w.is_agent, m.body, w.created_at, COALESCE(m.reply_ref,''), ARRAY(SELECT item.ref FROM unnest(m.mentions) WITH ORDINALITY AS item(ref,pos)
             WHERE item.ref=ANY(@visible_agents::text[]) ORDER BY item.pos),
       -- Доступ к новой редакции через проект не меняет вложение старого сообщения.
       ARRAY(SELECT item.artifact_ref FROM control_plane.attachment_set_items item
             JOIN control_plane.artifact_heads h ON h.id=item.artifact_id AND h.ref=item.artifact_ref
               AND h.organization_id=m.organization_id AND h.project_id=@project::uuid
               AND h.created_by=m.author_id AND h.run_id IS NULL AND h.lifecycle_state='ACTIVE'
             JOIN control_plane.artifact_revisions rev ON rev.artifact_id=h.id AND rev.id=h.current_revision_id
               AND rev.revision=item.artifact_revision
             WHERE item.attachment_set_id=m.attachment_set_id
               AND NOT EXISTS (SELECT FROM control_plane.artifact_revisions other WHERE other.artifact_id=h.id AND other.id<>rev.id)
             ORDER BY item.position), 'SENT' AS status
FROM windowed w
JOIN control_plane.chat_room_messages m ON m.ref=w.ref AND m.room_ref=@room AND m.organization_id=@tenant AND NOT w.is_agent
JOIN control_plane.subjects s ON s.id=m.author_id AND s.organization_id=@tenant
UNION ALL
SELECT w.ref, COALESCE(a.ref,''), COALESCE(a.name,''), w.is_agent, COALESCE(answer.body,''), w.created_at, d.message_ref, '{}'::text[],
       COALESCE(answer.files, '{}'::text[]), r.state::text
FROM windowed w
JOIN control_plane.chat_room_dispatches d ON d.ref=w.ref AND d.room_ref=@room AND d.organization_id=@tenant AND w.is_agent
JOIN control_plane.runs r ON r.id=d.run_id AND r.organization_id=d.organization_id AND r.root_run_id=r.id
  AND r.target_type='AGENT' AND r.project_id=@project::uuid AND r.target_ref=d.agent_ref AND r.source='CONTROL_CENTER'
LEFT JOIN control_plane.agents a ON a.organization_id=@tenant AND a.project_id=r.project_id AND a.ref=d.agent_ref
  AND a.ref=ANY(@visible_agents::text[])
LEFT JOIN LATERAL control_plane.chat_room_answer(@tenant::uuid,d.ref) answer ON true
ORDER BY 6 DESC,1 DESC
