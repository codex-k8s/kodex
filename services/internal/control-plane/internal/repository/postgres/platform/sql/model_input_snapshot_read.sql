-- name: model_input_snapshot_read :many
SELECT m.request_ref, m.phase, m.request_kind,
       CASE WHEN m.capture_status = 'CAPTURED' AND (
           SELECT count(*) FROM control_plane.model_input_snapshot_parts same
           WHERE same.organization_id = m.organization_id AND same.runtime_revision_id = m.runtime_revision_id
             AND same.request_ref = m.request_ref
       ) <> m.part_count THEN 'INCOMPLETE' ELSE m.capture_status END,
       m.occurred_at, revision.ref, session.ref, COALESCE(turn.ref, ''),
       COALESCE(NULLIF(revision.safe_snapshot #>> '{modelProvider,provider_id}', ''), 'UNKNOWN'),
       revision.model, m.part_count, m.total_bytes, m.content_sha256, m.expires_at,
       CASE WHEN @request_ref <> '' AND NOT @formed::boolean THEN selected.content ELSE NULL END,
       CASE WHEN @request_ref <> '' AND @formed::boolean THEN (
           SELECT jsonb_object_agg(entry.key, entry.value)
           FROM jsonb_each(revision.safe_snapshot) entry
           WHERE entry.key IN ('instructions', 'promptSnapshot', 'promptSlots', 'promptTemplateRef',
               'promptTemplateDigest', 'promptServiceTemplateRevision', 'promptServiceTemplateDigest',
               'promptMaterializationDigest', 'promptTargetKind', 'promptAuthority',
               'effectiveReasoningEffort', 'reasoningMode', 'capabilities', 'attachmentContext',
               'attachmentSets', 'knowledgeArtifactRefs', 'environmentTools', 'workspacePolicy', 'contextSnapshot')
       ) || CASE WHEN jsonb_typeof(revision.safe_snapshot->'integrationGrants') = 'array' THEN (
           SELECT jsonb_build_object('integrationGrants', COALESCE(jsonb_agg(jsonb_strip_nulls(jsonb_build_object(
               'definitionKey', item.value->'definitionKey', 'definitionVersion', item.value->'definitionVersion',
               'capabilityKey', item.value->'capabilityKey', 'capabilityName', item.value->'capabilityName',
               'operation', item.value->'operation', 'approvalPolicy', item.value->'approvalPolicy',
               'inputSchemaSHA256', item.value->'inputSchemaSha256')) ORDER BY item.position), '[]'::jsonb))
           FROM jsonb_array_elements(revision.safe_snapshot->'integrationGrants') WITH ORDINALITY AS item(value, position)
       ) ELSE '{}'::jsonb END || COALESCE((
           SELECT jsonb_build_object('continuationNotice', jsonb_build_object(
               'templateRef', notice.template_ref, 'templateDigest', notice.template_digest,
               'serviceTemplateRevision', notice.service_template_revision, 'diffDigest', notice.diff_digest,
               'materializationDigest', notice.materialization_digest, 'content', notice.content))
           FROM control_plane.session_continuation_notices notice
           WHERE notice.organization_id = revision.organization_id AND notice.current_runtime_revision_id = revision.id
             AND notice.session_id = revision.session_id AND notice.turn_id = revision.turn_id
             AND notice.node_id = revision.node_id AND notice.attempt = revision.attempt
       ), '{}'::jsonb) ELSE NULL END
FROM control_plane.model_input_snapshot_parts m
JOIN control_plane.runs run ON run.id = m.run_id AND run.organization_id = m.organization_id
JOIN control_plane.runtime_revisions revision ON revision.id = m.runtime_revision_id
    AND revision.organization_id = m.organization_id AND revision.run_id = m.run_id
JOIN control_plane.sessions session ON session.id = revision.session_id AND session.organization_id = m.organization_id
LEFT JOIN control_plane.session_turns turn ON turn.id = revision.turn_id AND turn.organization_id = m.organization_id
LEFT JOIN control_plane.model_input_snapshot_parts selected ON @request_ref <> '' AND NOT @formed::boolean
    AND selected.organization_id = m.organization_id AND selected.runtime_revision_id = m.runtime_revision_id
    AND selected.request_ref = m.request_ref AND selected.part_index = @part_index::integer
WHERE m.organization_id = @organization_id::uuid AND run.ref = @run_ref AND m.part_index = 0
  AND m.expires_at > clock_timestamp() AND (@request_ref = '' OR m.request_ref = @request_ref)
ORDER BY m.occurred_at DESC, m.request_ref DESC
LIMIT @limit_rows::integer OFFSET @page_offset::integer;
