-- name: native_session__pre_main_lineage :many
-- Историю закрепляет первоначальная ревизия. Для каждого последующего
-- поколения нужен подтверждённый архив той же сессии с тем же деревом.
SELECT archived.workspace_generation, archived.workspace_quiescence,
       revision.ref, revision.revision_digest, lease.ref, lease.generation, lease.input_digest,
       revision.safe_snapshot #>> '{workspaceStorage,volume_ready,preparation,pvc_uid}'
FROM control_plane.session_workspace_storage w
JOIN control_plane.sessions s ON s.id=w.session_id AND s.organization_id=w.organization_id AND s.project_id=w.project_id
JOIN control_plane.session_storage native ON native.session_id=w.session_id AND native.organization_id=w.organization_id
JOIN control_plane.session_archives archived ON archived.workspace_id=w.id AND archived.format_version=2
 AND archived.organization_id=w.organization_id AND archived.project_id=w.project_id AND archived.session_id=w.session_id
 AND native.provider_account_id=s.provider_account_id
 AND archived.workspace_generation>@native_generation AND archived.workspace_generation<w.generation
JOIN control_plane.runtime_revisions revision ON revision.id=archived.runtime_revision_id
 AND revision.organization_id=w.organization_id AND revision.project_id=w.project_id
 AND revision.agent_id=w.agent_id AND revision.session_id=w.session_id AND revision.provider_account_id=archived.provider_account_id
 AND revision.provider_account_id=COALESCE((
     SELECT binding.provider_account_id FROM control_plane.session_turns turn
     JOIN LATERAL control_plane.session_model_binding(turn.organization_id,turn.session_id,turn.turn_number) binding ON true
     WHERE turn.id=revision.turn_id AND turn.session_id=revision.session_id
       AND turn.organization_id=revision.organization_id AND turn.run_id=revision.run_id
   ),native.provider_account_id)
JOIN control_plane.runtime_leases lease ON lease.runtime_revision_id=revision.id AND lease.organization_id=w.organization_id
 AND lease.run_id=revision.run_id AND lease.node_id=revision.node_id AND lease.generation=revision.generation
 AND lease.input_digest=revision.input_digest AND lease.state IN ('COMPLETED','CANCELLED','EXPIRED')
JOIN control_plane.session_archives previous ON previous.workspace_id=w.id AND previous.format_version=2
 AND previous.organization_id=w.organization_id AND previous.project_id=w.project_id AND previous.session_id=w.session_id
 AND EXISTS (SELECT 1 FROM control_plane.runtime_revisions prior
      WHERE prior.id=previous.runtime_revision_id AND prior.session_id=native.session_id
        AND prior.organization_id=native.organization_id AND prior.provider_account_id=previous.provider_account_id) AND previous.workspace_generation=archived.workspace_generation-1
 AND previous.source_sha256=archived.source_sha256 AND previous.source_size_bytes=archived.source_size_bytes
 AND previous.workspace_entries=archived.workspace_entries
WHERE w.organization_id=@organization_id::uuid AND w.ref=@workspace_ref AND s.ref=@session_ref
 AND w.generation=@generation AND native.native_checkpoint=@native_checkpoint::jsonb
 AND (previous.workspace_generation<>@native_generation OR previous.runtime_revision_id=native.runtime_revision_id)
 AND (archived.workspace_generation<>w.generation-1 OR
      (archived.id=w.source_archive_id AND archived.workspace_checkpoint_ref=@checkpoint_ref
       AND archived.source_sha256=@tree_sha256 AND archived.source_size_bytes=@tree_bytes AND archived.workspace_entries=@tree_entries))
 AND revision.safe_snapshot->'nativeSession'=jsonb_set(native.native_checkpoint,'{workspace_generation}',to_jsonb(previous.workspace_generation),false)
 AND revision.safe_snapshot #>> '{workspaceStorage,volume_ready,preparation,pvc_uid}' IS NOT NULL
 AND revision.safe_snapshot #>> '{workspaceStorage,profile}'='SESSION_WORKSPACE_V2'
 AND revision.safe_snapshot #>> '{workspaceStorage,workspace_ref}'=w.ref
 AND revision.safe_snapshot #> '{workspaceStorage,generation}'=to_jsonb(archived.workspace_generation)
 AND revision.safe_snapshot #>> '{workspaceStorage,source,checkpoint_ref}'=previous.workspace_checkpoint_ref
 AND revision.safe_snapshot #> '{workspaceStorage,source,generation}'=to_jsonb(previous.workspace_generation)
 AND revision.safe_snapshot #>> '{workspaceStorage,source,workspace_ref}'=w.ref
 AND revision.safe_snapshot #>> '{workspaceStorage,source,tree_sha256}'=previous.source_sha256
ORDER BY archived.workspace_generation;
