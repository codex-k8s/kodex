-- Ошибочная ссылка из одной заявки на отозванное назначение проекта.
-- Эта проверка всегда заканчивается откатом в изолированной базе.
WITH invalid_binding AS (
    INSERT INTO control_plane.access_bindings
        (ref,organization_id,subject_kind,subject_id,role_version_id,scope_kind,project_id,state,created_by)
    SELECT 'abnd_purge_boundary',p.organization_id,b.subject_kind,b.subject_id,b.role_version_id,
           'PROJECT',p.id,'REVOKED',p.created_by
    FROM control_plane.projects p
    JOIN control_plane.installation_backup backup ON backup.organization_id=p.organization_id
    JOIN control_plane.access_bindings b ON b.id=backup.binding_id
    WHERE p.ref=$1 AND p.lifecycle='PURGE_PENDING'
    RETURNING id,organization_id
), backup AS (
    UPDATE control_plane.installation_backup r SET binding_id=b.id FROM invalid_binding b
    WHERE r.organization_id=b.organization_id AND $2='backup' RETURNING 1
), availability AS (
    UPDATE control_plane.installation_availability r SET binding_id=b.id FROM invalid_binding b
    WHERE r.organization_id=b.organization_id AND $2='availability' RETURNING 1
)
SELECT (SELECT count(*) FROM backup)+(SELECT count(*) FROM availability);
