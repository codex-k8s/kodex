-- name: support__audit :exec
WITH logged AS (
    INSERT INTO control_plane.audit_events
        (ref,organization_id,actor_id,action,resource_kind,resource_ref,outcome,safe_summary,correlation_ref)
    VALUES ($1,$2::uuid,$3::uuid,$4,'SUPPORT_VIEW',COALESCE(NULLIF($5,''),'support_view'),
            CASE WHEN $6='DENIED' THEN 'REJECTED' ELSE 'SUCCEEDED' END,$7,$8)
    RETURNING ref
)
INSERT INTO control_plane.support_view_events
    (audit_ref,organization_id,actor_id,subject_id,view_ref,operation,event_kind)
SELECT ref,$2::uuid,$3::uuid,COALESCE(NULLIF($9,'')::uuid, (
    SELECT s.id FROM control_plane.subjects s
    WHERE s.organization_id=$2::uuid AND s.kind='USER' AND s.ref=NULLIF($11,'')
)),NULLIF($5,''),$10,$6 FROM logged;
