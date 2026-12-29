-- name: integration_gate_feedback_notices :one
SELECT count(*)=$4::integer AND count(DISTINCT revision.id)=$4::integer
    AND bool_and(previous.ref=CASE WHEN revision.id=first.id THEN $1 ELSE first.ref END
        AND lease.writer_admission='ADMITTED'
        AND lease.state=CASE WHEN revision.ref=$3 THEN 'CLAIMED' ELSE 'EXPIRED' END
        AND (revision.id=first.id OR (revision.ref=$3 AND revision.generation>first.generation))
        AND notice.materialization_digest=revision.safe_snapshot->>'continuationNoticeDigest'
        AND notice.content=revision.safe_snapshot->'sessionContext'->-1->>'content')
FROM control_plane.runtime_revisions first
JOIN control_plane.session_continuation_notices notice ON notice.organization_id=first.organization_id
    AND notice.session_id=first.session_id AND notice.turn_id=first.turn_id
    AND notice.node_id=first.node_id AND notice.attempt=first.attempt
JOIN control_plane.runtime_revisions revision ON revision.id=notice.current_runtime_revision_id
    AND revision.organization_id=first.organization_id AND revision.session_id=first.session_id
    AND revision.turn_id=first.turn_id AND revision.node_id=first.node_id AND revision.attempt=first.attempt
JOIN control_plane.runtime_revisions previous ON previous.id=notice.previous_runtime_revision_id
JOIN control_plane.runtime_leases lease ON lease.runtime_revision_id=revision.id
WHERE first.ref=$2;
