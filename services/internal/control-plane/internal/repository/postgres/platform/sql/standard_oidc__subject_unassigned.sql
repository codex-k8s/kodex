-- name: standard_oidc__subject_unassigned :one
SELECT EXISTS (
  SELECT 1 FROM control_plane.subjects subject
  WHERE subject.organization_id=$1::uuid AND subject.id=$2::uuid AND subject.active AND subject.kind='USER'
  AND NOT EXISTS (
    SELECT 1 FROM control_plane.oidc_identity_sessions session
    WHERE session.organization_id=subject.organization_id AND session.subject_id=subject.id
  )
  AND NOT EXISTS (
    SELECT 1 FROM control_plane.access_bindings binding
    WHERE binding.organization_id=subject.organization_id
      AND (binding.subject_id=subject.id OR binding.oidc_group_id IN (
        SELECT membership.group_id FROM control_plane.oidc_group_memberships membership
        WHERE membership.organization_id=subject.organization_id AND membership.subject_id=subject.id
      ))
  )
);
