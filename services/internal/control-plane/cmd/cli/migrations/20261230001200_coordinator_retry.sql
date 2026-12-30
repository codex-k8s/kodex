-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

-- Отдельное право. Существующие пользовательские роли, администраторы и участники проекта не расширяются.
INSERT INTO control_plane.permission_registry(permission_key,name_key,description_key,risk,allowed_scopes,resource_kinds,owner_condition_supported)
VALUES ('run.retry','i18n:PERMISSION_RUN_RETRY_NAME','i18n:PERMISSION_RUN_RETRY_DESCRIPTION','ADMIN',
        ARRAY['ORGANIZATION','PROJECT','RESOURCE_KIND','RESOURCE_INSTANCE'],ARRAY['RUN'],false);

-- +goose StatementBegin
DO $$
DECLARE previous record; next_id uuid;
BEGIN
 FOR previous IN
   SELECT role.id,role.organization_id,role.current_version_id,v.revision,
          v.name,v.description,v.permission_keys,v.allowed_scopes,v.created_by
   FROM control_plane.application_roles role
   JOIN control_plane.application_role_versions v ON v.id=role.current_version_id AND v.organization_id=role.organization_id AND v.role_id=role.id
   WHERE role.stable_key='OWNER' AND role.kind='SYSTEM' AND NOT ('run.retry'=ANY(v.permission_keys))
   FOR UPDATE OF role
 LOOP
   INSERT INTO control_plane.application_role_versions(ref,organization_id,role_id,revision,name,description,permission_keys,allowed_scopes,change_comment,created_by)
   VALUES ('arv_retry_'||replace(gen_random_uuid()::text,'-',''),previous.organization_id,previous.id,previous.revision+1,
           previous.name,previous.description,ARRAY(SELECT DISTINCT k FROM unnest(previous.permission_keys||ARRAY['run.retry']) k ORDER BY k),
           previous.allowed_scopes,'i18n:SYSTEM_ROLE_BOOTSTRAP',previous.created_by)
   RETURNING id INTO next_id;
   UPDATE control_plane.application_roles SET current_version_id=next_id,version=version+1,updated_at=clock_timestamp()
      WHERE id=previous.id;
   UPDATE control_plane.access_bindings SET role_version_id=next_id,version=version+1,updated_at=clock_timestamp()
      WHERE organization_id=previous.organization_id AND role_version_id=previous.current_version_id AND state='ACTIVE';
 END LOOP;
END $$;
-- +goose StatementEnd

-- Запись принадлежит прежней попытке. Новая аренда выдаётся штатно, без изменения старых записей.
CREATE TABLE control_plane.coordinator_failures (
    node_id uuid PRIMARY KEY REFERENCES control_plane.run_nodes(id) ON DELETE CASCADE,
    lease_id uuid NOT NULL UNIQUE REFERENCES control_plane.runtime_leases(id) ON DELETE CASCADE,
    failure_phase text NOT NULL,
    effect_state text NOT NULL,
    retry_disposition text NOT NULL,
    retry_not_before timestamptz,
    CHECK ((failure_phase='UNKNOWN' AND effect_state='UNKNOWN' AND retry_disposition IN ('REVIEW_REQUIRED','BLOCKED') AND retry_not_before IS NULL)
        OR (failure_phase='BEFORE_TURN_SUBMISSION' AND effect_state='NONE'
            AND (retry_disposition='AUTO_SAFE' AND retry_not_before IS NOT NULL OR retry_disposition='BLOCKED' AND retry_not_before IS NULL)))
);
REVOKE ALL ON control_plane.coordinator_failures FROM PUBLIC,control_plane_runtime;
GRANT SELECT,INSERT ON control_plane.coordinator_failures TO control_plane_runtime;
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Coordinator retry migration is forward-only';
END $$;
-- +goose StatementEnd
