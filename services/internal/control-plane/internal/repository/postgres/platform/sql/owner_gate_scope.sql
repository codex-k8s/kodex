-- name: owner_gate_scope :one
SELECT gate.scope_kind,organization.ref,COALESCE(project.ref,''),
       -- В одной сессии предыдущий ответ может принадлежать другому физическому запуску.
       -- Права на запуск запроса и на источник редакции проверяются независимо.
       gate.text_review IS NULL OR EXISTS (
           SELECT 1 FROM control_plane.runs request
           JOIN control_plane.session_turns source ON source.organization_id=gate.organization_id
             AND source.session_id=request.session_id AND source.ref=gate.text_review->>'sourceTurnRef'
             AND source.state='COMPLETED'
           JOIN control_plane.runs original ON original.id=source.run_id AND original.root_run_id=original.id
             AND original.organization_id=gate.organization_id AND original.project_id=gate.project_id
             AND original.session_id=request.session_id AND original.initiated_by=request.initiated_by
             AND original.target_type='AGENT' AND original.target_ref=request.target_ref AND original.source='CONTROL_CENTER'
           JOIN control_plane.catalog_access_targets target ON target.organization_id=gate.organization_id
             AND target.kind='RUN' AND target.id=original.id AND target.project_id=gate.project_id
           WHERE request.id=gate.root_run_id AND request.organization_id=gate.organization_id
             AND request.project_id=gate.project_id AND request.initiated_by=$3::uuid
             AND control_plane.catalog_resource_visible(gate.organization_id,$3::uuid,'run.view','RUN',
                 target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp())
       ) AS source_visible
FROM control_plane.owner_gates gate
JOIN control_plane.organizations organization ON organization.id=gate.organization_id
LEFT JOIN control_plane.projects project ON project.id=gate.project_id
WHERE gate.organization_id=$1::uuid AND gate.ref=$2
  -- NULL применяется для внутренней проекции без полномочий пользователя. При команде
  -- скрытый запуск отсекается до проверки версии и повторного чтения квитанции.
  AND ($3::uuid IS NULL OR (gate.scope_kind='ORGANIZATION' AND gate.text_review IS NULL) OR EXISTS (
      SELECT 1 FROM control_plane.catalog_access_targets target
      WHERE target.organization_id=gate.organization_id AND target.project_id=gate.project_id
        AND target.kind='RUN' AND target.id=gate.root_run_id
        AND (gate.text_review IS NULL OR target.owner_id=$3::uuid)
        AND control_plane.catalog_resource_visible(target.organization_id,$3::uuid,'run.view','RUN',
            target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp())))
  AND ((gate.scope_kind='PROJECT' AND project.id IS NOT NULL) OR
       (gate.scope_kind='ORGANIZATION' AND gate.project_id IS NULL
        AND control_plane.owned_organization_assistant_run(gate.organization_id,gate.root_run_id)));
