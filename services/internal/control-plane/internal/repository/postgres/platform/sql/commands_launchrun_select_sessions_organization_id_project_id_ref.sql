-- name: commands_launchrun_select_sessions_organization_id_project_id_ref :one
SELECT session.id::text
FROM control_plane.sessions AS session
WHERE session.organization_id = $1::uuid
  AND session.project_id = $2::uuid
  AND session.ref = $3
  AND session.target_type = $4
  AND session.target_ref = $5
  AND session.state = 'ACTIVE'
  AND NOT EXISTS (
    SELECT 1 FROM control_plane.runs room_run
    JOIN control_plane.chat_room_dispatches dispatch
      ON dispatch.organization_id = room_run.organization_id AND dispatch.run_id = room_run.root_run_id
    WHERE room_run.organization_id = session.organization_id AND room_run.session_id = session.id
  )
  AND control_plane.private_chat_allowed(session.organization_id, $8::uuid, 'SESSION', session.id)
  AND NOT EXISTS (
    SELECT 1 FROM control_plane.session_storage storage
    WHERE storage.session_id = session.id AND storage.organization_id = session.organization_id
      AND storage.native_checkpoint IS NOT NULL AND storage.native_checkpoint->>'version' <> $7
  )
  AND EXISTS (
    SELECT 1 FROM control_plane.provider_accounts account
    WHERE account.id = session.provider_account_id AND account.organization_id = session.organization_id
      AND (account.personal_owner_subject_id IS NULL OR account.personal_owner_subject_id = NULLIF($6, '')::uuid)
  )
FOR UPDATE
