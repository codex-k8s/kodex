-- name: run_file_activity_access :many
-- Квитанция чтения указывает точную запись. В ответах каталога остались
-- только имена и общее количество, поэтому проверяется всё назначение.
WITH checks AS (
    SELECT array_agg(idx) AS indices, root_ref, node_ref, catalog_ref, purpose, receipt
    FROM jsonb_to_recordset(@checks::jsonb) AS x(
        idx integer, root_ref text, node_ref text, catalog_ref text, purpose text, receipt jsonb)
    GROUP BY root_ref, node_ref, catalog_ref, purpose, receipt
)
SELECT unnest(x.indices)
FROM checks x
JOIN control_plane.runtime_file_catalogs c ON c.organization_id=@organization_id::uuid
   AND c.ref=x.catalog_ref AND c.frozen AND x.purpose=ANY(c.purposes)
JOIN control_plane.run_nodes node ON node.id=c.node_id AND node.ref=x.node_ref
   AND node.organization_id=c.organization_id AND node.run_id=c.run_id
JOIN control_plane.runs root ON root.id=node.root_run_id AND root.ref=x.root_ref
   AND root.organization_id=c.organization_id AND root.project_id=c.project_id
LEFT JOIN control_plane.runtime_file_catalog_entries e ON e.catalog_id=c.id AND e.purpose=x.purpose
LEFT JOIN control_plane.artifact_history a ON a.organization_id=c.organization_id
   AND a.id=e.artifact_id AND a.ref=e.artifact_ref AND a.revision=e.artifact_revision
   AND a.digest=e.artifact_digest AND a.size_bytes=e.size_bytes AND a.lifecycle_state='ACTIVE'
   AND a.scan_state IN ('CLEAN','NOT_SCANNED')
   AND (@authority_project='' OR a.project_id=NULLIF(@authority_project,'')::uuid)
LEFT JOIN control_plane.catalog_access_targets target ON target.organization_id=a.organization_id
   AND target.kind='ARTIFACT' AND target.id=a.id
WHERE x.receipt IS NULL OR (
    c.digest=x.receipt->>'catalog_digest' AND e.ref=x.receipt->>'entry_ref'
    AND e.artifact_ref=x.receipt->>'artifact_ref' AND e.artifact_digest=x.receipt->>'source_digest'
    AND e.artifact_revision=(x.receipt->>'file_revision')::bigint
    AND e.artifact_version=(x.receipt->>'file_version')::bigint
    AND e.size_bytes=(x.receipt->>'size_bytes')::bigint
)
GROUP BY x.indices
HAVING bool_and((e.id IS NULL AND x.receipt IS NULL) OR COALESCE(target.id IS NOT NULL AND e.entry_digest=control_plane.runtime_file_entry_digest(e)
    AND control_plane.catalog_resource_visible(a.organization_id,@actor_id::uuid,'artifact.view',
        target.kind,target.id,target.project_id,target.owner_id,target.related_ids,transaction_timestamp())
    AND (x.receipt IS NULL OR a.project_id=root.project_id OR
        (a.project_id IS NULL AND x.purpose='WORKSPACE_INPUT' AND root.target_type='SYSTEM_ASSISTANT'))
    AND (x.receipt IS NULL OR control_plane.catalog_resource_visible(a.organization_id,@actor_id::uuid,'artifact.download',
        target.kind,target.id,target.project_id,target.owner_id,target.related_ids,transaction_timestamp())), false));
