-- name: access_lock_owner_grant :one
SELECT true
FROM control_plane.subjects subject
JOIN control_plane.access_bindings binding
  ON binding.organization_id = subject.organization_id AND binding.subject_id = subject.id
JOIN control_plane.application_role_versions rv
  ON rv.organization_id = binding.organization_id AND rv.id = binding.role_version_id
JOIN control_plane.application_roles role
  ON role.organization_id = rv.organization_id AND role.id = rv.role_id
WHERE subject.organization_id = @organization_id::uuid AND subject.id = @actor_id::uuid
  AND subject.active AND binding.state = 'ACTIVE' AND binding.scope_kind = 'ORGANIZATION'
  AND role.kind = 'SYSTEM' AND role.stable_key = 'OWNER' AND role.state = 'ACTIVE'
  AND (binding.valid_from IS NULL OR binding.valid_from <= clock_timestamp())
  AND (binding.valid_until IS NULL OR binding.valid_until > clock_timestamp())
ORDER BY binding.valid_until DESC NULLS FIRST, binding.id
LIMIT 1
FOR SHARE OF subject, binding NOWAIT
