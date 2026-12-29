-- name: owner_gate_scope :one
SELECT gate.scope_kind,organization.ref,COALESCE(project.ref,'')
FROM control_plane.owner_gates gate
JOIN control_plane.organizations organization ON organization.id=gate.organization_id
LEFT JOIN control_plane.projects project ON project.id=gate.project_id
WHERE gate.organization_id=$1::uuid AND gate.ref=$2
  -- NULL применяется при проекции уже разрешённого объекта. При команде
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
