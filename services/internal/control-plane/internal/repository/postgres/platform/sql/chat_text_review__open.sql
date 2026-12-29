-- name: chat_text_review__open :one
INSERT INTO control_plane.owner_gates(ref,organization_id,project_id,root_run_id,node_id,
    title,prompt,context_summary,allowed_decisions,state,text_review)
VALUES (@gate_ref,@organization_id::uuid,@project_id::uuid,@root_run_id::uuid,@node_id::uuid,
    'i18n:CHAT_TEXT_REVIEW_TITLE','i18n:CHAT_TEXT_REVIEW_SCOPE',@purpose,
    ARRAY['APPROVE','REQUEST_CHANGES','REJECT'],'OPEN',@review::jsonb)
RETURNING id::text;
