-- name: automation_endpoint :one
SELECT r.organization_id::text,r.project_id::text,p.ref,r.ref,v.revision,v.definition,r.signing_key,a.ref
FROM control_plane.automation_rules r JOIN control_plane.organizations o ON o.id=r.organization_id
JOIN control_plane.projects p ON p.organization_id=r.organization_id AND p.id=r.project_id
JOIN control_plane.automation_revisions v ON v.rule_id=r.id AND v.revision=r.current_revision
JOIN control_plane.subjects a ON a.organization_id=r.organization_id AND a.id=v.created_by AND a.active
WHERE o.ref=$1 AND r.endpoint_ref=$2 AND p.lifecycle='ACTIVE' AND r.state='ACTIVE' AND v.source_kind='WEBHOOK'
