-- name: session_archive_select_claimable_tasks :many
SELECT task.id::text, task.ref, task.kind, task.content_generation, task.input_digest,
       COALESCE(task.object_key, ''), COALESCE(task.object_version, ''), task.attempt,
       organization.ref, COALESCE(project.ref, ''), session.ref, provider.ref,
       revision.ref, revision.generation, revision.revision_digest,
       CASE WHEN binding.archived_deletion THEN archive.native_session_id ELSE storage.native_session_id END,
       CASE WHEN binding.archived_deletion THEN archive.source_relative_path ELSE storage.source_relative_path END,
       CASE WHEN binding.archived_deletion THEN archive.source_sha256 ELSE storage.source_sha256 END,
       CASE WHEN binding.archived_deletion THEN archive.source_size_bytes ELSE storage.source_size_bytes END,
       COALESCE(archive.ref, ''), COALESCE(archive.format_version, 0),
       COALESCE(archive.object_key, ''), COALESCE(archive.object_version, ''),
       COALESCE(archive.object_etag, ''), COALESCE(archive.object_digest, ''),
       COALESCE(archive.object_size_bytes, 0), COALESCE(archive.source_relative_path, ''),
       COALESCE(archive.source_sha256, ''), COALESCE(archive.source_size_bytes, 0)
FROM control_plane.session_archive_tasks task
JOIN control_plane.organizations organization ON organization.id = task.organization_id
LEFT JOIN control_plane.projects project ON project.id = task.project_id
JOIN control_plane.sessions session ON session.id = task.session_id
JOIN control_plane.session_storage storage ON storage.session_id = task.session_id
LEFT JOIN control_plane.session_archives archive ON archive.id = task.archive_id
CROSS JOIN LATERAL (SELECT task.kind = 'DELETE_OBJECT' AND task.archive_id IS NOT NULL AS archived_deletion) binding
JOIN control_plane.provider_accounts provider ON provider.id = CASE WHEN binding.archived_deletion
    THEN archive.provider_account_id ELSE session.provider_account_id END
JOIN control_plane.runtime_revisions revision ON revision.id = CASE WHEN binding.archived_deletion
    THEN archive.runtime_revision_id ELSE storage.runtime_revision_id END
WHERE task.organization_id = @organization_id::uuid
  AND task.state = 'READY'
  AND (task.project_id IS NULL OR project.lifecycle <> 'PURGE_PENDING')
  AND task.available_at <= clock_timestamp()
  AND NOT EXISTS (SELECT 1 FROM control_plane.session_workspace_storage workspace
                  WHERE workspace.session_id=task.session_id)
  -- Удаление сохранённого объекта использует собственную квитанцию, а не новый checkpoint сессии.
  AND (NOT binding.archived_deletion OR (
      archive.format_version = 3
      AND archive.organization_id = task.organization_id
      AND archive.project_id IS NOT DISTINCT FROM task.project_id
      AND archive.session_id = task.session_id
      AND archive.content_generation = task.content_generation
      AND archive.object_key = task.object_key AND archive.object_version = task.object_version
      AND octet_length(archive.object_version) BETWEEN 1 AND 1024 AND lower(archive.object_version) <> 'null'
      AND position(chr(10) IN archive.object_version) = 0 AND position(chr(13) IN archive.object_version) = 0
      AND session.organization_id = task.organization_id
      AND (task.project_id IS NULL OR project.organization_id = task.organization_id)
      AND regexp_match(archive.object_key,
          '^session-archive/v3/([^/]+)/([^/]+)/([^/]+)/g([1-9][0-9]*)/sat_[A-Za-z0-9_-]{8,89}-a(?:[1-9]|10)[.]tar$') IN (
          ARRAY[organization.ref, COALESCE(project.ref, '_system'), session.ref, archive.content_generation::text],
          ARRAY[organization.ref, '_system', session.ref, archive.content_generation::text])
      AND archive.retention_until <= clock_timestamp()
      AND ((archive.lifecycle_state = 'SUPERSEDED'
              AND (storage.current_archive_id IS DISTINCT FROM archive.id OR session.state = 'CLOSED'))
           OR (archive.lifecycle_state = 'AVAILABLE' AND session.state = 'CLOSED'))
  ))
ORDER BY CASE task.kind WHEN 'RESTORE' THEN 0 WHEN 'DELETE_PVC' THEN 1 WHEN 'SNAPSHOT' THEN 2 ELSE 3 END,
         task.created_at
FOR UPDATE OF task, session SKIP LOCKED
LIMIT @limit;
