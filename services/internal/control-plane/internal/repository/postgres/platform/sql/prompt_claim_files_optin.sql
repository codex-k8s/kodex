-- name: prompt_claim_files_optin :one
SELECT EXISTS (
    SELECT 1 FROM control_plane.agent_knowledge_bindings binding
    JOIN control_plane.artifact_history artifact ON artifact.id=binding.artifact_id AND artifact.revision_id=binding.revision_id
    WHERE binding.agent_ref=@agent_ref
      AND control_plane.private_chat_allowed(@organization_id::uuid,@actor_id::uuid,'ARTIFACT',artifact.id)
      AND artifact.organization_id=@organization_id::uuid
      AND artifact.project_id IS NOT DISTINCT FROM NULLIF(@project_id,'')::uuid
      AND artifact.lifecycle_state='ACTIVE'
) OR EXISTS (
    SELECT 1 FROM control_plane.session_turns turn
    JOIN control_plane.attachment_sets attachment ON attachment.id=turn.attachment_set_id
      AND attachment.organization_id=turn.organization_id AND attachment.state='FINALIZED'
    WHERE turn.organization_id=@organization_id::uuid AND turn.session_id=@session_id::uuid
);
