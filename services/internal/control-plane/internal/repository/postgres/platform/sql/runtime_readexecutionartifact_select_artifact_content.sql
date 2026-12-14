-- name: runtime_readexecutionartifact_select_artifact_content :one
SELECT artifact.ref,
       COALESCE(project.ref, ''),
       COALESCE(artifact_run.ref, ''),
       COALESCE(artifact_session.ref, ''),
       artifact.file_name,
       artifact.media_type,
       artifact.digest,
       artifact.scan_state,
       artifact.preview_state,
       artifact.source,
       artifact.size_bytes,
       artifact.revision,
       (exact_snapshot.item ->> 'version')::bigint,
       artifact.created_at,
       content.object_key,
       content.object_version,
       content.object_etag,
       content.digest,
       content.size_bytes
FROM control_plane.runtime_leases AS lease
JOIN control_plane.runs AS run
  ON run.id = lease.run_id
JOIN control_plane.runs AS root_run
  ON root_run.id = run.root_run_id
JOIN control_plane.run_nodes AS node
  ON node.id = lease.node_id
JOIN control_plane.runtime_revisions AS revision
  ON revision.id = lease.runtime_revision_id
LEFT JOIN control_plane.session_turns AS turn
  ON turn.id = node.turn_id
JOIN control_plane.agents AS agent
  ON agent.id = node.agent_id
JOIN control_plane.artifact_history AS artifact
  ON artifact.organization_id = lease.organization_id
 AND artifact.project_id IS NOT DISTINCT FROM run.project_id
LEFT JOIN control_plane.projects AS project
  ON project.id = artifact.project_id
JOIN control_plane.artifact_revision_content AS content
  ON content.revision_id = artifact.revision_id
JOIN LATERAL (
    -- Источники проверяются в прежнем порядке; следующий нужен только при отсутствии точной записи.
    SELECT COALESCE(
      (
        SELECT exact.item
        FROM jsonb_array_elements(COALESCE(revision.safe_snapshot -> 'artifacts', '[]'::jsonb))
             WITH ORDINALITY AS exact(item, ordinal)
        JOIN control_plane.subjects input_actor ON input_actor.id=root_run.initiated_by
          AND input_actor.organization_id=lease.organization_id AND input_actor.active
        JOIN control_plane.catalog_access_targets input_target ON input_target.organization_id=lease.organization_id
          AND input_target.kind='ARTIFACT' AND input_target.id=artifact.id
        WHERE exact.item ->> 'ref' = artifact.ref
          AND exact.item ->> 'digest' = artifact.digest
          AND exact.item ->> 'digest' = content.digest
          AND exact.item -> 'revision' = to_jsonb(artifact.revision)
          AND exact.item ->> 'fileName' = artifact.file_name
          AND exact.item ->> 'mediaType' = artifact.media_type
          AND exact.item -> 'sizeBytes' = to_jsonb(artifact.size_bytes)
          AND exact.item ->> 'source' = artifact.source
          AND content.size_bytes = artifact.size_bytes
          AND control_plane.catalog_resource_visible(lease.organization_id,input_actor.id,'artifact.view','ARTIFACT',input_target.id,input_target.project_id,input_target.owner_id,input_target.related_ids,statement_timestamp(),false)
          AND control_plane.catalog_resource_visible(lease.organization_id,input_actor.id,'artifact.download','ARTIFACT',input_target.id,input_target.project_id,input_target.owner_id,input_target.related_ids,statement_timestamp(),false)
        ORDER BY exact.ordinal LIMIT 1
      ),
      (
        SELECT jsonb_build_object('version',skill_entry.artifact_version)
        FROM jsonb_array_elements(COALESCE(revision.safe_snapshot #> '{contextSnapshot,skills}','[]'::jsonb)) AS skill(item)
        JOIN control_plane.agent_context_bindings binding
          ON binding.organization_id=lease.organization_id AND binding.agent_id=agent.id
         AND binding.ref=skill.item->>'binding_ref' AND to_jsonb(binding.version)=skill.item->'binding_version' AND binding.enabled
        JOIN control_plane.skill_bundles bundle
          ON bundle.id=binding.skill_bundle_id AND bundle.ref=skill.item->>'bundle_ref' AND bundle.state='ACTIVE'
        JOIN control_plane.skill_bundle_revisions skill_revision
          ON skill_revision.id=binding.skill_revision_id AND skill_revision.bundle_id=bundle.id
         AND skill_revision.ref=skill.item->>'revision_ref' AND skill_revision.digest=skill.item->>'digest'
         AND skill_revision.state='PUBLISHED' AND skill_revision.scan_state='CLEAN'
        -- Привязываем проверку видимости к одному текущему каталогу. OFFSET 0
        -- сохраняет границу подзапроса, чтобы планировщик не обходил чужие каталоги.
        JOIN LATERAL (
          SELECT scoped.artifact_version
          FROM control_plane.runtime_file_catalogs skill_catalog
          JOIN LATERAL (
            SELECT visible.artifact_version
            FROM control_plane.runtime_file_visible_entries visible
            WHERE visible.catalog_id=skill_catalog.id AND visible.purpose='SKILL'
              AND visible.artifact_id=artifact.id AND visible.artifact_revision=artifact.revision
              AND visible.artifact_digest=artifact.digest AND visible.source_revision_ref=skill_revision.ref
            OFFSET 0
          ) AS scoped ON true
          WHERE skill_catalog.runtime_revision_ref=revision.ref AND skill_catalog.organization_id=lease.organization_id
            AND skill_catalog.generation=lease.generation AND skill_catalog.frozen
          OFFSET 0
        ) AS skill_entry ON true
        JOIN control_plane.subjects actor ON actor.id=root_run.initiated_by AND actor.organization_id=lease.organization_id AND actor.active
        JOIN control_plane.catalog_access_targets project_target ON project_target.organization_id=lease.organization_id AND project_target.kind='PROJECT' AND project_target.id=run.project_id
        JOIN control_plane.catalog_access_targets agent_target ON agent_target.organization_id=lease.organization_id AND agent_target.kind='AGENT' AND agent_target.id=agent.id
        WHERE artifact.lifecycle_state='ACTIVE' AND content.digest=artifact.digest AND content.size_bytes=artifact.size_bytes
          AND binding.project_id=run.project_id AND bundle.project_id=run.project_id
          AND control_plane.catalog_resource_visible(lease.organization_id,actor.id,'project.view','PROJECT',project_target.id,project_target.project_id,project_target.owner_id,project_target.related_ids,statement_timestamp(),false)
          AND control_plane.catalog_resource_visible(lease.organization_id,actor.id,'agent.view','AGENT',agent_target.id,agent_target.project_id,agent_target.owner_id,agent_target.related_ids,statement_timestamp(),false)
          AND control_plane.skill_revision_visible(lease.organization_id,actor.id,skill_revision.id,statement_timestamp())
          AND EXISTS (
              SELECT 1 FROM jsonb_array_elements(skill.item->'files') AS file(item)
              WHERE file.item->>'artifact_ref'=artifact.ref AND file.item->>'digest'=artifact.digest
                AND file.item->'artifact_revision'=to_jsonb(artifact.revision)
                AND file.item->'size_bytes'=to_jsonb(artifact.size_bytes))
        LIMIT 1
      ),
      (
        SELECT jsonb_build_object('version',entry.artifact_version)
        FROM control_plane.runtime_file_catalogs catalog
        JOIN control_plane.runtime_file_visible_entries entry ON entry.catalog_id=catalog.id
        WHERE catalog.runtime_revision_ref=revision.ref AND entry.artifact_id=artifact.id
          AND entry.artifact_ref=artifact.ref AND entry.artifact_revision=artifact.revision
          AND entry.artifact_digest=artifact.digest AND entry.size_bytes=artifact.size_bytes
          AND entry.media_type=artifact.media_type AND entry.source=artifact.source
          AND (entry.purpose='SKILL' OR entry.file_name=artifact.file_name)
          AND catalog.organization_id=lease.organization_id AND catalog.generation=lease.generation
        LIMIT 1
      )
    ) AS item
    OFFSET 0
) AS exact_snapshot ON exact_snapshot.item IS NOT NULL
LEFT JOIN control_plane.runs AS artifact_run
  ON artifact_run.id = artifact.run_id
LEFT JOIN control_plane.sessions AS artifact_session
  ON artifact_session.id = artifact_run.session_id
WHERE lease.organization_id = @organization_id::uuid
  AND lease.ref = @lease_ref
  AND lease.fence_digest = @fence_digest
  AND lease.generation = @generation
  AND lease.state = 'CLAIMED'
  AND lease.expires_at > clock_timestamp() AND control_plane.runtime_execution_before_deadline(lease.organization_id,lease.run_id)
  AND artifact.ref = @artifact_ref
  AND control_plane.runtime_vfs_file_visible(agent.id,artifact.id,artifact.revision_id)
  AND artifact.scan_state IN ('CLEAN','NOT_SCANNED')
  AND artifact.lifecycle_state IN ('ACTIVE', 'DELETED');
