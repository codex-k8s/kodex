-- name: chat_share_scope :many
SELECT s.id::text, p.id::text, author.id::text, s.ref, p.ref, p.name, r.title, author.display_name, a.name,
       COALESCE(sh.version,1), COALESCE(sh.audience,'PRIVATE'), COALESCE(sh.recipients,'{}'),
       COALESCE(sh.last_idempotency_key,''), COALESCE(sh.last_request_sha256,'')
FROM control_plane.sessions s
JOIN control_plane.projects p ON p.organization_id=s.organization_id AND p.id=s.project_id
JOIN control_plane.subjects author ON author.organization_id=s.organization_id AND author.id=s.created_by
JOIN control_plane.subjects reader ON reader.organization_id=s.organization_id AND reader.id=@actor_id::uuid
JOIN control_plane.session_turns initial ON initial.organization_id=s.organization_id AND initial.session_id=s.id AND initial.turn_number=1
JOIN control_plane.runs r ON r.organization_id=s.organization_id AND r.project_id=s.project_id
    AND r.session_id=s.id AND r.id=initial.run_id AND r.root_run_id=r.id AND r.parent_run_id IS NULL
    AND r.initiated_by=s.created_by AND r.source='CONTROL_CENTER' AND r.target_type='AGENT' AND r.target_ref=s.target_ref
JOIN control_plane.agents a ON a.organization_id=s.organization_id AND a.project_id=s.project_id AND a.ref=s.target_ref
LEFT JOIN control_plane.chat_shares sh ON sh.organization_id=s.organization_id AND sh.author_id=s.created_by AND sh.session_id=s.id
WHERE s.organization_id=@organization_id::uuid AND s.target_type='AGENT'
  AND NOT EXISTS (
      SELECT 1 FROM control_plane.chat_room_dispatches d
      WHERE d.organization_id=s.organization_id AND d.run_id=r.id
  )
  AND (@session_ref::text='' OR s.ref=@session_ref)
  AND (@project_ref::text='' OR p.ref=@project_ref)
  AND (@cursor::text='' OR s.ref>@cursor)
  AND ((@owner::boolean AND reader.id=author.id)
       OR (NOT @owner AND reader.id<>author.id AND
           (@overview::boolean OR sh.audience='PROJECT' OR (sh.audience='MEMBERS' AND reader.ref=ANY(sh.recipients)))))
  AND control_plane.chat_project_access(s.organization_id,author.id,p.id)
  AND control_plane.chat_project_access(s.organization_id,reader.id,p.id)
  AND (@search::text='' OR strpos(lower(concat_ws(' ',r.title,p.name,author.display_name,a.name)),lower(@search))>0)
ORDER BY s.ref
LIMIT 31
