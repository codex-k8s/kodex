-- name: support__latest :one
SELECT v.ref, v.subject_id::text, s.ref, s.display_name, v.state, v.expires_at,
       v.expires_at <= clock_timestamp(), v.request_digest, v.reason, v.ended_at, v.credential_revision,
       -- Восстановление членства или новая выдача права после начала просмотра
       -- не должны продлевать прежний допуск между двумя проверками сессии.
       v.state='ACTIVE' AND EXISTS (
           SELECT 1
           FROM control_plane.access_bindings b
           JOIN control_plane.application_role_versions rv ON rv.id=b.role_version_id
           LEFT JOIN control_plane.oidc_group_memberships gm
             ON gm.organization_id=b.organization_id AND gm.group_id=b.oidc_group_id AND gm.subject_id=v.actor_id
           WHERE b.organization_id=v.organization_id AND b.scope_kind='ORGANIZATION' AND b.state='ACTIVE'
             AND ((b.presentation_kind='PLATFORM_MEMBERSHIP' AND b.subject_id IN (v.actor_id,v.subject_id))
               OR ((b.subject_id=v.actor_id OR gm.subject_id IS NOT NULL) AND 'support.view'=ANY(rv.permission_keys)))
             AND (b.updated_at>v.started_at OR gm.synchronized_at>v.started_at
               OR (b.valid_from>v.started_at AND b.valid_from<=statement_timestamp()))
       )
FROM control_plane.support_views v
JOIN control_plane.subjects s ON s.id=v.subject_id AND s.organization_id=v.organization_id
WHERE v.organization_id=$1::uuid AND v.actor_id=$2::uuid AND v.session_digest=$3
ORDER BY (v.state='ACTIVE') DESC, v.started_at DESC
LIMIT 1 FOR UPDATE OF v;
