-- name: resumable_sessions__get :many
SELECT run.ref, run.version, session.id::text, session.ref, project.id::text, project.ref,
       session.target_type, session.target_ref, account.ref, run.input
FROM control_plane.runs run
JOIN control_plane.sessions session ON session.id = run.session_id
JOIN control_plane.projects project ON project.id = session.project_id
JOIN control_plane.provider_accounts account ON account.id = COALESCE((SELECT provider_account_id FROM control_plane.session_model_binding(session.organization_id,session.id)), session.provider_account_id)
WHERE run.organization_id = @organization_id::uuid AND run.ref = ANY(@run_refs::text[])
  AND session.state = 'ACTIVE'
  AND NOT control_plane.session_workspace_snapshot_failed(session.organization_id, session.project_id, session.id)
  AND (
      run.state = 'SUCCEEDED'
      OR (run.state = 'FAILED' AND session.target_type = 'AGENT'
          AND EXISTS (
              SELECT 1 FROM control_plane.session_storage storage
              WHERE storage.session_id = session.id AND storage.organization_id = session.organization_id
                AND storage.provider_account_id = session.provider_account_id AND storage.state = 'LIVE'
                AND storage.native_writer_lease_ref IS NULL AND storage.native_checkpoint->>'version' = @native_version
          )
          AND NOT EXISTS (
              SELECT 1 FROM control_plane.session_workspace_storage workspace
              WHERE workspace.session_id = session.id AND workspace.organization_id = session.organization_id
                AND workspace.state IN ('BLOCKED', 'PURGED')
          )
      )
  )
      AND NOT EXISTS (
          SELECT 1 FROM control_plane.session_storage storage
          WHERE storage.session_id = session.id AND storage.organization_id = session.organization_id
            AND storage.native_checkpoint IS NOT NULL AND storage.native_checkpoint->>'version' <> @native_version
      )
  AND run.target_type = session.target_type AND run.target_ref = session.target_ref
  AND (@authority_project_id = '' OR project.id = NULLIF(@authority_project_id, '')::uuid)
  AND NOT EXISTS (SELECT 1 FROM control_plane.session_turns turn
                  WHERE turn.session_id = session.id AND turn.state IN ('QUEUED', 'RUNNING'))
  AND EXISTS (SELECT 1 FROM control_plane.catalog_access_targets target
      WHERE target.organization_id = run.organization_id AND target.kind = 'RUN' AND target.id = run.id
        AND control_plane.catalog_resource_visible(run.organization_id, @actor_id::uuid, 'run.view',
            target.kind, target.id, target.project_id, target.owner_id, target.related_ids, transaction_timestamp()));
