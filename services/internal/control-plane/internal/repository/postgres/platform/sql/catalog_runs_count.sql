-- name: catalog_runs_count :one
-- Проверяем права один раз для общего числа и ограниченного набора ключей страницы.
WITH visible AS MATERIALIZED (
SELECT r.id, r.created_at, r.ref
FROM control_plane.runs r
LEFT JOIN control_plane.projects p ON p.id=r.project_id AND p.organization_id=r.organization_id
JOIN control_plane.sessions s ON s.id=r.session_id AND s.organization_id=r.organization_id
JOIN control_plane.runs root ON root.id=r.root_run_id AND root.organization_id=r.organization_id
JOIN control_plane.subjects sub ON sub.id=r.initiated_by
LEFT JOIN control_plane.agents a ON r.target_type IN ('AGENT','SYSTEM_ASSISTANT') AND a.ref=r.target_ref AND a.organization_id=r.organization_id
LEFT JOIN control_plane.workflows w ON r.target_type='WORKFLOW' AND w.ref=r.target_ref AND w.organization_id=r.organization_id
LEFT JOIN control_plane.agents sa ON r.target_type='SYSTEM_ASSISTANT' AND sa.system_key='system-assistant' AND sa.organization_id=r.organization_id
WHERE r.organization_id=$1::uuid
  AND (r.project_id IS NULL OR p.lifecycle = 'ACTIVE')
  AND ($2='' OR p.ref=$2)
  AND ($4='' OR
       strpos(lower(r.title),lower($4)) > 0 OR
       strpos(lower(r.task),lower($4)) > 0 OR
       strpos(lower(COALESCE(r.presentation_metadata->>'activitySummary','')),lower($4)) > 0 OR
       strpos(lower(r.result_summary),lower($4)) > 0 OR
       strpos(lower(sub.display_name),lower($4)) > 0 OR
       strpos(lower(COALESCE(a.name,w.name,sa.name,r.target_ref)),lower($4)) > 0)
  AND (cardinality($5::text[]) = 0 OR r.state = ANY($5::text[]))
  AND ($6='' OR r.project_id = NULLIF($6,'')::uuid)
  AND EXISTS (SELECT 1 FROM control_plane.catalog_access_targets target
      WHERE target.organization_id=r.organization_id AND target.kind='RUN' AND target.id=r.id
        AND control_plane.catalog_resource_visible(r.organization_id, $3::uuid, 'run.view', target.kind,
            target.id, target.project_id, target.owner_id, target.related_ids, transaction_timestamp()))
)
SELECT count(*), ARRAY(
    SELECT page.id::text FROM visible page
    WHERE $7::timestamptz IS NULL OR (page.created_at, page.ref) < ($7::timestamptz, $8::text)
    ORDER BY page.created_at DESC, page.ref DESC
    LIMIT $9
)
FROM visible
