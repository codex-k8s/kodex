-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

ALTER TABLE control_plane.role_image_recipes
 ALTER COLUMN role_definition_id DROP NOT NULL,
 ADD CONSTRAINT role_image_recipes_organization_role_check
  CHECK (scope_kind='PROJECT' OR role_definition_id IS NOT NULL);
CREATE UNIQUE INDEX role_image_recipes_reusable_name
 ON control_plane.role_image_recipes (project_id, name) WHERE role_definition_id IS NULL;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION control_plane.enforce_role_image_recipe_owner() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog,control_plane AS $$
BEGIN
    IF TG_OP='UPDATE' AND ROW(NEW.organization_id,NEW.project_id,NEW.role_definition_id,NEW.scope_kind)
        IS DISTINCT FROM ROW(OLD.organization_id,OLD.project_id,OLD.role_definition_id,OLD.scope_kind) THEN
        RAISE EXCEPTION 'role image owner is immutable' USING ERRCODE='23514';
    END IF;
    IF NEW.scope_kind='PROJECT' AND NEW.role_definition_id IS NULL THEN
        IF NOT EXISTS (SELECT 1 FROM control_plane.projects project
            WHERE project.id=NEW.project_id AND project.organization_id=NEW.organization_id) THEN
            RAISE EXCEPTION 'role image project lineage mismatch' USING ERRCODE='23514';
        END IF;
        RETURN NEW;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM control_plane.role_definitions role
        WHERE role.id=NEW.role_definition_id AND role.organization_id=NEW.organization_id
          AND role.project_id IS NOT DISTINCT FROM NEW.project_id)
       OR (NEW.scope_kind='ORGANIZATION' AND NOT EXISTS (
        SELECT 1 FROM control_plane.agents agent WHERE agent.organization_id=NEW.organization_id
          AND agent.project_id IS NULL AND agent.system_key='system-assistant'
          AND agent.role_definition_id=NEW.role_definition_id)) THEN
        RAISE EXCEPTION 'role image owner lineage mismatch' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

ALTER TABLE control_plane.image_builds
 ADD COLUMN generated_dockerfile text NOT NULL DEFAULT ''
 CHECK (octet_length(generated_dockerfile) <= 270336);
RESET ROLE;
