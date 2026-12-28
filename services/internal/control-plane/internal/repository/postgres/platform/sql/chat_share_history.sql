-- name: chat_share_history :many
WITH replies AS (
    SELECT DISTINCT ON (turn.id, event.safe_delta #>> '{Message,Ref}')
           event.ref, CASE WHEN @agent_visible::boolean AND event.actor_kind='AGENT' AND event.actor_ref=r.target_ref
                           THEN event.actor_name ELSE '' END AS actor_name,
           false AS from_user,
           event.safe_delta #>> '{Message,Text}' AS body, event.occurred_at, turn.turn_number, event.sequence
    FROM control_plane.runs r
    JOIN control_plane.session_turns turn ON turn.organization_id=r.organization_id AND turn.run_id=r.id AND turn.session_id=r.session_id
    JOIN control_plane.run_events event ON event.organization_id=r.organization_id AND event.project_id=r.project_id
      AND event.root_run_id=r.id AND event.safe_delta #>> '{Execution,RunRef}'=r.ref
      AND event.safe_delta #>> '{Execution,SessionRef}'=@session_ref
      AND event.safe_delta #>> '{Execution,TurnRef}'=turn.ref
    WHERE r.organization_id=@organization_id::uuid AND r.session_id=@session_id::uuid
      AND r.project_id=@project_id::uuid AND r.root_run_id=r.id AND r.initiated_by=@author_id::uuid
      AND r.target_type='AGENT' AND r.source='CONTROL_CENTER'
      AND event.safe_delta #>> '{Message,Source,Origin}'='ORDINARY'
      AND event.safe_delta #>> '{Message,Phase}' IN ('FINAL','COMMENTARY')
      AND event.safe_delta #>> '{Message,Text}'<>''
    ORDER BY turn.id,event.safe_delta #>> '{Message,Ref}',event.sequence DESC
), messages AS (
    SELECT * FROM replies
    UNION ALL
    SELECT turn.ref, author.display_name, true,
           CASE WHEN turn.turn_number=1 THEN r.task ELSE turn.content END, turn.created_at, turn.turn_number, 0
    FROM control_plane.runs r
    JOIN control_plane.session_turns turn ON turn.organization_id=r.organization_id AND turn.run_id=r.id AND turn.session_id=r.session_id
    JOIN control_plane.subjects author ON author.organization_id=r.organization_id AND author.id=r.initiated_by
    WHERE r.organization_id=@organization_id::uuid AND r.session_id=@session_id::uuid
      AND r.project_id=@project_id::uuid AND r.root_run_id=r.id AND r.initiated_by=@author_id::uuid
      AND r.target_type='AGENT' AND r.source='CONTROL_CENTER'
      AND turn.actor_kind='USER' AND turn.actor_ref=author.ref
      AND (CASE WHEN turn.turn_number=1 THEN r.task ELSE turn.content END)<>''
)
SELECT ref, actor_name, from_user, body, occurred_at FROM messages
WHERE @cursor::text='' OR (turn_number,sequence)<(SELECT turn_number,sequence FROM messages WHERE ref=@cursor)
ORDER BY turn_number DESC,sequence DESC
LIMIT 31
