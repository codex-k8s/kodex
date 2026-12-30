-- name: native_session__source :one
SELECT storage.state, storage.native_checkpoint,
       storage.native_writer_lease_ref IS NOT NULL,
       COALESCE(account.ref,''), revision.safe_snapshot,
       COALESCE(active.user_selected AND active.first_turn>prior.turn_number
          AND active.fixed_profile=@profile AND active.fixed_model=@model
          AND session.target_type='AGENT' AND session.target_ref=@agent_ref
          AND session.provider_account_id=storage.provider_account_id, false),
       COALESCE(origin.ref,'')
FROM control_plane.session_storage storage
JOIN control_plane.sessions session
  ON session.id=storage.session_id AND session.organization_id=storage.organization_id
LEFT JOIN LATERAL control_plane.session_model_binding(session.organization_id,session.id) active ON true
LEFT JOIN control_plane.provider_accounts account
  ON account.id=COALESCE(active.provider_account_id,storage.provider_account_id) AND account.organization_id=storage.organization_id
LEFT JOIN control_plane.runtime_revisions revision
  ON revision.id=storage.runtime_revision_id AND revision.organization_id=storage.organization_id
 AND revision.session_id=storage.session_id AND revision.provider_account_id=COALESCE((
     SELECT binding.provider_account_id FROM control_plane.session_turns turn
     JOIN LATERAL control_plane.session_model_binding(turn.organization_id,turn.session_id,turn.turn_number) binding ON true
     WHERE turn.id=revision.turn_id AND turn.session_id=revision.session_id
       AND turn.organization_id=revision.organization_id AND turn.run_id=revision.run_id
   ),storage.provider_account_id)
LEFT JOIN control_plane.session_turns prior ON prior.id=revision.turn_id AND prior.session_id=session.id
  AND prior.organization_id=session.organization_id AND prior.run_id=revision.run_id
LEFT JOIN control_plane.provider_accounts origin ON origin.id=revision.provider_account_id
  AND origin.organization_id=session.organization_id
WHERE storage.organization_id=@organization_id::uuid AND session.ref=@session_ref
FOR UPDATE OF storage;
