-- name: session_archive_materialize_tasks :many
WITH versioned_gc_receipts AS NOT MATERIALIZED (
    SELECT archive.id, archive.organization_id, archive.project_id, archive.session_id,
           archive.content_generation, archive.object_key, archive.object_version
    FROM control_plane.session_archives archive
    JOIN control_plane.organizations organization ON organization.id = archive.organization_id
    JOIN control_plane.sessions session ON session.id = archive.session_id AND session.organization_id = archive.organization_id
    LEFT JOIN control_plane.projects project ON project.id = archive.project_id AND project.organization_id = archive.organization_id
    WHERE archive.format_version = 3
      AND (archive.project_id IS NULL OR project.id IS NOT NULL)
      AND octet_length(archive.object_version) BETWEEN 1 AND 1024 AND lower(archive.object_version) <> 'null'
      AND position(chr(10) IN archive.object_version) = 0 AND position(chr(13) IN archive.object_version) = 0
      -- При переносе системной сессии в проект исходный ключ /_system/ остаётся неизменным.
      AND regexp_match(archive.object_key,
          '^session-archive/v3/([^/]+)/([^/]+)/([^/]+)/g([1-9][0-9]*)/sat_[A-Za-z0-9_-]{8,89}-a(?:[1-9]|10)[.]tar$') IN (
          ARRAY[organization.ref, COALESCE(project.ref, '_system'), session.ref, archive.content_generation::text],
          ARRAY[organization.ref, '_system', session.ref, archive.content_generation::text])
), expired_locked AS MATERIALIZED (
    SELECT task.id, task.session_id, task.kind, task.object_key, task.object_version,
           task.content_generation, task.attempt, task.maximum_attempts, task.organization_id,
           task.project_id, task.archive_id
    FROM control_plane.session_archive_tasks task
    WHERE task.state = 'CLAIMED'
      AND task.lease_expires_at <= clock_timestamp()
      AND NOT EXISTS (SELECT 1 FROM control_plane.session_workspace_storage workspace WHERE workspace.session_id=task.session_id)
    FOR UPDATE SKIP LOCKED
), cleanup_prepared AS (
    SELECT gen_random_uuid() AS cleanup_task_id, expired.*
    FROM expired_locked expired
    WHERE expired.kind = 'SNAPSHOT' AND expired.object_key IS NOT NULL
), cleanup_inserted AS (
    INSERT INTO control_plane.session_archive_tasks (
        id, ref, organization_id, project_id, session_id, archive_id, kind, state,
        content_generation, input_digest, object_key, object_version, maximum_attempts
    )
    SELECT prepared.cleanup_task_id, 'sat_' || prepared.cleanup_task_id::text, prepared.organization_id,
           prepared.project_id, prepared.session_id, prepared.archive_id,
           'DELETE_OBJECT', 'READY', prepared.content_generation,
           encode(digest(prepared.object_key || chr(31) || COALESCE(prepared.object_version, ''), 'sha256'), 'hex'),
           prepared.object_key, prepared.object_version, @maximum_attempts
    FROM cleanup_prepared prepared
    LEFT JOIN control_plane.projects cleanup_project ON cleanup_project.id = prepared.project_id
    WHERE prepared.project_id IS NULL OR cleanup_project.lifecycle <> 'PURGE_PENDING'
    ON CONFLICT DO NOTHING
    RETURNING id
), expired_updated AS (
    UPDATE control_plane.session_archive_tasks task
       SET state = CASE WHEN project.lifecycle = 'PURGE_PENDING' THEN 'CANCELLED'
                        WHEN task.attempt >= task.maximum_attempts THEN 'DEAD_LETTER' ELSE 'READY' END,
           available_at = CASE WHEN task.attempt >= task.maximum_attempts THEN task.available_at
                               ELSE clock_timestamp() + LEAST(300, 5 * power(2, task.attempt)) * interval '1 second' END,
           workload_instance = NULL, lease_ref = NULL, fence_digest = NULL,
           lease_expires_at = NULL, safe_error_code = 'SESSION_ARCHIVE_LEASE_EXPIRED',
           completed_at = CASE WHEN project.lifecycle = 'PURGE_PENDING' OR task.attempt >= task.maximum_attempts
                               THEN clock_timestamp() ELSE NULL END,
           updated_at = clock_timestamp()
      FROM expired_locked expired
      LEFT JOIN control_plane.projects project ON project.id = expired.project_id
     WHERE task.id = expired.id
    RETURNING task.session_id, task.kind, task.state
), expired_storage AS (
    UPDATE control_plane.session_storage storage
       SET state = CASE
             WHEN expired.state = 'DEAD_LETTER' AND expired.kind = 'SNAPSHOT' THEN 'LIVE'
             WHEN expired.state = 'DEAD_LETTER' THEN 'ERROR'
             WHEN expired.kind = 'SNAPSHOT' THEN 'SNAPSHOT_READY'
             WHEN expired.kind = 'RESTORE' THEN 'RESTORE_READY'
             WHEN expired.kind = 'DELETE_PVC' THEN 'DELETE_PVC_READY'
             ELSE storage.state
           END,
           version = storage.version + 1,
           updated_at = clock_timestamp()
      FROM expired_updated expired
     WHERE storage.session_id = expired.session_id
       AND expired.kind <> 'DELETE_OBJECT'
    RETURNING storage.session_id
), cancelled_deletes AS (
    UPDATE control_plane.session_archive_tasks task
       SET state = 'CANCELLED', safe_error_code = 'SESSION_BECAME_ACTIVE',
           completed_at = clock_timestamp(), updated_at = clock_timestamp()
      FROM control_plane.session_storage storage
     WHERE task.session_id = storage.session_id
       AND task.kind = 'DELETE_PVC' AND task.state = 'READY'
       AND storage.state = 'DELETE_PVC_READY'
       AND NOT EXISTS (SELECT 1 FROM control_plane.session_workspace_storage workspace WHERE workspace.session_id=task.session_id)
       AND control_plane.session_archive_pending_execution(storage.organization_id, storage.session_id)
    RETURNING storage.session_id, storage.current_archive_id
), cancelled_archives AS (
    UPDATE control_plane.session_archives archive
       SET lifecycle_state = 'SUPERSEDED',
           retention_until = GREATEST(archive.retention_until, clock_timestamp() + @retention_seconds * interval '1 second')
      FROM cancelled_deletes cancelled
     WHERE archive.id = cancelled.current_archive_id
    RETURNING archive.id
), cancelled_storage AS (
    UPDATE control_plane.session_storage storage
       SET state = 'LIVE', current_archive_id = NULL,
           version = storage.version + 1, updated_at = clock_timestamp()
      FROM cancelled_deletes cancelled
     WHERE storage.session_id = cancelled.session_id
    RETURNING storage.session_id
), snapshot_candidates AS MATERIALIZED (
    SELECT storage.session_id, storage.organization_id, storage.project_id,
           storage.content_generation, organization.ref AS organization_ref,
           COALESCE(project.ref, '_system') AS project_ref, session.ref AS session_ref
    FROM control_plane.session_storage storage
    JOIN control_plane.sessions session ON session.id = storage.session_id
    JOIN control_plane.organizations organization ON organization.id = storage.organization_id
    LEFT JOIN control_plane.projects project ON project.id = storage.project_id
    WHERE storage.state = 'LIVE'
      AND NOT EXISTS (SELECT 1 FROM control_plane.session_workspace_storage workspace WHERE workspace.session_id=storage.session_id)
      AND (storage.project_id IS NULL OR project.lifecycle <> 'PURGE_PENDING')
      AND session.state IN ('ACTIVE', 'CLOSED')
      AND (
          session.state = 'CLOSED'
          OR storage.idle_since <= clock_timestamp() - @idle_seconds * interval '1 second'
      )
      AND NOT control_plane.session_archive_pending_execution(storage.organization_id, storage.session_id)
      AND NOT EXISTS (
          SELECT 1 FROM control_plane.runtime_leases lease
          JOIN control_plane.runtime_revisions revision ON revision.id = lease.runtime_revision_id
          WHERE revision.session_id = storage.session_id AND lease.state = 'CLAIMED'
            AND lease.expires_at > clock_timestamp()
      )
    FOR UPDATE OF storage SKIP LOCKED
), snapshot_prepared AS (
    SELECT gen_random_uuid() AS id, candidate.* FROM snapshot_candidates candidate
), snapshots_inserted AS (
    INSERT INTO control_plane.session_archive_tasks (
        id, ref, organization_id, project_id, session_id, kind, state,
        content_generation, input_digest, object_key, maximum_attempts
    )
    SELECT prepared.id, 'sat_' || prepared.id::text, prepared.organization_id,
           prepared.project_id, prepared.session_id, 'SNAPSHOT', 'READY',
           prepared.content_generation,
           encode(digest(prepared.session_ref || chr(31) || prepared.content_generation::text, 'sha256'), 'hex'),
           'session-archive/v3/' || prepared.organization_ref || '/' || prepared.project_ref || '/' ||
           prepared.session_ref || '/g' || prepared.content_generation::text || '/sat_' || prepared.id::text || '-a0.tar',
           @maximum_attempts
    FROM snapshot_prepared prepared
    ON CONFLICT DO NOTHING
    RETURNING session_id
), snapshots_marked AS (
    UPDATE control_plane.session_storage storage
       SET state = 'SNAPSHOT_READY', version = storage.version + 1, updated_at = clock_timestamp()
      FROM snapshots_inserted inserted
     WHERE storage.session_id = inserted.session_id
    RETURNING storage.session_id
), restore_candidates AS MATERIALIZED (
    SELECT storage.session_id, storage.organization_id, storage.project_id,
           storage.current_archive_id, storage.content_generation, archive.object_key,
           archive.object_version
    FROM control_plane.session_storage storage
    JOIN control_plane.session_archives archive ON archive.id = storage.current_archive_id
    LEFT JOIN control_plane.projects restore_project ON restore_project.id=storage.project_id
    WHERE storage.state = 'ARCHIVED'
      AND NOT EXISTS (SELECT 1 FROM control_plane.session_workspace_storage workspace WHERE workspace.session_id=storage.session_id)
      AND (storage.project_id IS NULL OR restore_project.lifecycle <> 'PURGE_PENDING')
      AND archive.lifecycle_state = 'AVAILABLE'
      AND control_plane.session_archive_pending_execution(storage.organization_id, storage.session_id)
    FOR UPDATE OF storage SKIP LOCKED
), restore_prepared AS (
    SELECT gen_random_uuid() AS id, candidate.* FROM restore_candidates candidate
), restores_inserted AS (
    INSERT INTO control_plane.session_archive_tasks (
        id, ref, organization_id, project_id, session_id, archive_id, kind, state,
        content_generation, input_digest, maximum_attempts
    )
    SELECT prepared.id, 'sat_' || prepared.id::text, prepared.organization_id,
           prepared.project_id, prepared.session_id, prepared.current_archive_id,
           'RESTORE', 'READY', prepared.content_generation,
           encode(digest(prepared.object_key || chr(31) || prepared.object_version, 'sha256'), 'hex'),
           @maximum_attempts
    FROM restore_prepared prepared
    ON CONFLICT DO NOTHING
    RETURNING session_id
), restores_marked AS (
    UPDATE control_plane.session_storage storage
       SET state = 'RESTORE_READY', version = storage.version + 1, updated_at = clock_timestamp()
      FROM restores_inserted inserted
     WHERE storage.session_id = inserted.session_id
    RETURNING storage.session_id
), invalid_gc_tasks AS MATERIALIZED (
    SELECT task.id
    FROM control_plane.session_archive_tasks task
    WHERE task.kind = 'DELETE_OBJECT' AND task.state = 'READY' AND task.archive_id IS NOT NULL
      AND NOT EXISTS (
          SELECT 1 FROM versioned_gc_receipts receipt
          WHERE receipt.id = task.archive_id AND receipt.organization_id = task.organization_id
            AND receipt.project_id IS NOT DISTINCT FROM task.project_id AND receipt.session_id = task.session_id
            AND receipt.content_generation = task.content_generation
            AND receipt.object_key = task.object_key AND receipt.object_version = task.object_version
      )
    FOR UPDATE OF task SKIP LOCKED
), cancelled_invalid_gc_tasks AS (
    UPDATE control_plane.session_archive_tasks task
       SET state = 'CANCELLED', safe_error_code = 'SESSION_ARCHIVE_GC_RECEIPT_INVALID',
           completed_at = clock_timestamp(), updated_at = clock_timestamp()
      FROM invalid_gc_tasks invalid
     WHERE task.id = invalid.id AND task.state = 'READY'
), gc_candidates AS MATERIALIZED (
    SELECT archive.*
    FROM control_plane.session_archives archive
    JOIN versioned_gc_receipts receipt ON receipt.id = archive.id
    JOIN control_plane.sessions session ON session.id = archive.session_id
    JOIN control_plane.session_storage storage ON storage.session_id = archive.session_id
    LEFT JOIN control_plane.projects gc_project ON gc_project.id=archive.project_id
    WHERE archive.retention_until <= clock_timestamp()
      AND NOT EXISTS (SELECT 1 FROM control_plane.session_workspace_storage workspace WHERE workspace.session_id=archive.session_id)
      AND (archive.project_id IS NULL OR gc_project.lifecycle <> 'PURGE_PENDING')
      AND ((archive.lifecycle_state = 'SUPERSEDED'
              AND (storage.current_archive_id IS DISTINCT FROM archive.id OR session.state = 'CLOSED'))
           OR (archive.lifecycle_state = 'AVAILABLE' AND session.state = 'CLOSED'))
      AND NOT EXISTS (
          SELECT 1 FROM control_plane.session_archive_tasks task
          WHERE task.object_key = archive.object_key AND task.kind = 'DELETE_OBJECT'
            AND task.state IN ('READY', 'CLAIMED')
      )
      AND NOT EXISTS (
          SELECT 1 FROM control_plane.session_archive_tasks task
          WHERE task.kind = 'DELETE_OBJECT' AND task.state = 'DEAD_LETTER'
            AND task.archive_id = archive.id AND task.content_generation = archive.content_generation
            AND task.object_key = archive.object_key AND task.object_version = archive.object_version
      )
    FOR UPDATE OF archive SKIP LOCKED
), gc_prepared AS (
    SELECT gen_random_uuid() AS task_id, candidate.* FROM gc_candidates candidate
), gc_inserted AS (
    INSERT INTO control_plane.session_archive_tasks (
        id, ref, organization_id, project_id, session_id, archive_id, kind, state,
        content_generation, input_digest, object_key, object_version, maximum_attempts
    )
    SELECT prepared.task_id, 'sat_' || prepared.task_id::text, prepared.organization_id,
           prepared.project_id, prepared.session_id, prepared.id, 'DELETE_OBJECT', 'READY',
           prepared.content_generation,
           encode(digest(prepared.object_key || chr(31) || prepared.object_version, 'sha256'), 'hex'),
           prepared.object_key, prepared.object_version, @maximum_attempts
    FROM gc_prepared prepared
    ON CONFLICT DO NOTHING
    RETURNING id
)
SELECT session_id::text FROM expired_storage
UNION SELECT session_id::text FROM cancelled_storage
UNION SELECT session_id::text FROM snapshots_marked
UNION SELECT session_id::text FROM restores_marked;
