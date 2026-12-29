-- name: chat_text_review__answer :many
-- Номера ходов определяет сервер. Для предыдущего хода дополнительно проверяем
-- закрытие, автора, сотрудника и доступ к запуску в той же сессии.
SELECT source.ref,e.safe_delta->'Message'
FROM control_plane.runtime_revisions rev
JOIN control_plane.session_turns current_turn ON current_turn.id=rev.turn_id AND current_turn.session_id=rev.session_id
JOIN control_plane.runs root ON root.id=rev.run_id AND root.organization_id=rev.organization_id
JOIN control_plane.session_turns source ON source.session_id=rev.session_id AND source.organization_id=rev.organization_id
    AND source.turn_number=current_turn.turn_number-@offset_turns::integer
JOIN control_plane.runs original ON original.id=source.run_id AND original.organization_id=rev.organization_id
    AND original.root_run_id=original.id AND original.session_id=rev.session_id AND original.project_id=rev.project_id
    AND original.initiated_by=root.initiated_by AND original.target_type='AGENT' AND original.target_ref=root.target_ref
    AND original.source='CONTROL_CENTER'
JOIN control_plane.catalog_access_targets target ON target.organization_id=rev.organization_id AND target.kind='RUN' AND target.id=original.id
JOIN control_plane.run_events e ON e.root_run_id=original.id AND e.organization_id=rev.organization_id
    AND e.type='TURN_PROGRESS' AND e.safe_delta#>>'{Execution,TurnRef}'=source.ref
    AND e.safe_delta#>>'{Message,Phase}'='FINAL'
WHERE rev.id=@revision_id::uuid AND rev.organization_id=@organization_id::uuid
    AND control_plane.catalog_resource_visible(rev.organization_id,root.initiated_by,'run.view','RUN',
        original.id,original.project_id,target.owner_id,target.related_ids,statement_timestamp())
    AND ((source.id=rev.turn_id AND e.node_ref=@node_ref AND e.occurred_at>=(
        SELECT l.created_at FROM control_plane.runtime_leases l WHERE l.id=@lease_id::uuid))
        OR (source.id<>rev.turn_id AND source.state='COMPLETED' AND EXISTS (
            SELECT 1 FROM control_plane.run_events done WHERE done.organization_id=e.organization_id
                AND done.root_run_id=original.id AND done.node_ref=e.node_ref AND done.sequence>e.sequence
                AND done.type='TURN_COMPLETED' AND done.safe_delta#>>'{Execution,TurnRef}'=source.ref
                AND done.safe_delta#>>'{Node,State}'='SUCCEEDED')))
LIMIT 2;
