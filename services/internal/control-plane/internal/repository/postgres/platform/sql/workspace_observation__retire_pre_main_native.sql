-- name: workspace_observation__retire_pre_main_native :one
WITH stopped AS MATERIALIZED (
    SELECT workspace.session_id, lease.ref AS lease_ref, revision.id AS revision_id,
           session.provider_account_id AS storage_account_id
    FROM control_plane.session_workspace_storage workspace
    JOIN control_plane.sessions session ON session.id=workspace.session_id
        AND session.organization_id=workspace.organization_id AND session.project_id=workspace.project_id
    JOIN control_plane.runtime_leases lease ON lease.id=workspace.writer_lease_id
        AND lease.organization_id=workspace.organization_id
    JOIN control_plane.runtime_revisions revision ON revision.id=lease.runtime_revision_id
        AND revision.organization_id=workspace.organization_id AND revision.session_id=workspace.session_id
        AND revision.project_id=workspace.project_id AND revision.agent_id=workspace.agent_id
        AND revision.run_id=lease.run_id AND revision.node_id=lease.node_id
        AND revision.generation=lease.generation AND revision.input_digest=lease.input_digest
        -- Хранилище принадлежит исходному аккаунту. Писатель отвечает за маршрут своего хода.
        AND revision.provider_account_id=COALESCE((
            SELECT binding.provider_account_id FROM control_plane.session_turns turn
            JOIN LATERAL control_plane.session_model_binding(turn.organization_id,turn.session_id,turn.turn_number) binding ON true
            WHERE turn.id=revision.turn_id AND turn.session_id=revision.session_id
              AND turn.organization_id=revision.organization_id AND turn.run_id=revision.run_id
        ),session.provider_account_id)
    WHERE workspace.organization_id=@organization_id::uuid AND workspace.id=@workspace_id::uuid
      AND workspace.generation=@workspace_generation AND workspace.version=@version
      AND workspace.writer_lease_id=@lease_id::uuid AND workspace.writer_acknowledgement=@ack
      AND workspace.quiescence_record=@record AND workspace.state='CHECKPOINT_PENDING'
      AND workspace.writer_released AND workspace.quiescence_record::jsonb->'stopped_before_main'='true'::jsonb
      AND lease.state IN ('COMPLETED','CANCELLED','EXPIRED')
      AND revision.safe_snapshot->>'runtimeProvider'='opencode'
), no_holder AS (
    SELECT stopped.session_id FROM stopped
    WHERE NOT EXISTS (
        SELECT 1 FROM control_plane.session_storage native
        WHERE native.organization_id=@organization_id::uuid AND native.session_id=stopped.session_id
          AND (native.native_writer_lease_ref IS NOT NULL OR native.native_writer_revision_id IS NOT NULL)
    )
), initial AS (
    DELETE FROM control_plane.session_storage native USING stopped
    WHERE native.organization_id=@organization_id::uuid AND native.session_id=stopped.session_id
      AND native.provider_account_id=stopped.storage_account_id
      AND native.native_writer_lease_ref=stopped.lease_ref AND native.native_writer_revision_id=stopped.revision_id
      AND native.runtime_revision_id=stopped.revision_id AND native.state='INITIALIZING'
      AND native.native_session_id IS NULL AND native.native_checkpoint IS NULL
      AND native.content_generation=0 AND native.current_archive_id IS NULL
    RETURNING native.session_id
), resumed AS (
    UPDATE control_plane.session_storage native
    SET native_writer_lease_ref=NULL,native_writer_revision_id=NULL,version=native.version+1,updated_at=clock_timestamp()
    FROM stopped
    WHERE native.organization_id=@organization_id::uuid AND native.session_id=stopped.session_id
      AND native.provider_account_id=stopped.storage_account_id
      AND native.native_writer_lease_ref=stopped.lease_ref AND native.native_writer_revision_id=stopped.revision_id
      AND native.state='LIVE' AND native.native_session_id IS NOT NULL
      AND native.native_checkpoint IS NOT NULL AND native.content_generation>0
    RETURNING native.session_id
)
SELECT EXISTS(SELECT 1 FROM no_holder UNION ALL SELECT 1 FROM initial UNION ALL SELECT 1 FROM resumed);
