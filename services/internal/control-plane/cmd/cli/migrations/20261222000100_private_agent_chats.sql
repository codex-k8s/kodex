-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

CREATE INDEX runs_input_attachment_privacy ON control_plane.runs (input_attachment_set_id)
    WHERE input_attachment_set_id IS NOT NULL;
CREATE INDEX work_messages_attachment_privacy ON control_plane.work_messages (attachment_set_id)
    WHERE attachment_set_id IS NOT NULL;

-- Личный диалог определяется по корню первого хода. Дочерний агент процесса
-- сохраняет доступ процесса. Смена исполнителя и повтор не меняют автора.
-- +goose StatementBegin
CREATE FUNCTION control_plane.private_chat_allowed(
    tenant uuid, actor uuid, resource_kind text, resource_id uuid
) RETURNS boolean LANGUAGE plpgsql STABLE SECURITY INVOKER
SET search_path = pg_catalog, control_plane
AS $$
DECLARE
    selected_run uuid;
    uploader uuid;
    selected_session uuid;
    origin_type text;
    origin_source text;
    origin_actor uuid;
BEGIN
    IF resource_kind NOT IN ('SESSION', 'RUN', 'ARTIFACT') THEN
        RETURN true;
    END IF;
    IF actor IS NULL OR resource_id IS NULL THEN
        RETURN false;
    END IF;
    IF resource_kind = 'ARTIFACT' THEN
        SELECT a.run_id, a.created_by INTO selected_run, uploader FROM control_plane.artifacts a
        WHERE a.organization_id = tenant AND a.id = resource_id;
        IF NOT FOUND THEN RETURN false; END IF;
        IF selected_run IS NULL THEN
            -- Самостоятельные файлы и явные привязки проекта сохраняют обычные права.
            -- Участник не может закрыть чужой файл, приложив его к своему диалогу.
            IF uploader = actor OR EXISTS (SELECT FROM control_plane.artifact_bindings b
                                          WHERE b.artifact_id = resource_id) THEN
                RETURN true;
            END IF;
            RETURN NOT COALESCE((
                SELECT bool_and(root.target_type = 'AGENT' AND root.source = 'CONTROL_CENTER'
                                AND root.initiated_by = uploader)
                FROM control_plane.attachment_set_items item
                JOIN LATERAL (
                    SELECT r.root_run_id FROM control_plane.runs r
                    WHERE r.input_attachment_set_id = item.attachment_set_id AND r.organization_id = tenant
                    UNION ALL
                    SELECT m.root_run_id FROM control_plane.work_messages m
                    WHERE m.attachment_set_id = item.attachment_set_id AND m.organization_id = tenant
                ) consumer ON true
                JOIN control_plane.runs root ON root.id = consumer.root_run_id AND root.organization_id = tenant
                WHERE item.artifact_id = resource_id
            ), false);
        END IF;
    ELSIF resource_kind = 'SESSION' THEN
        selected_session := resource_id;
    ELSE
        selected_run := resource_id;
    END IF;

    IF selected_run IS NOT NULL THEN
        SELECT root.session_id, root.target_type, root.source, root.initiated_by
        INTO selected_session, origin_type, origin_source, origin_actor
        FROM control_plane.runs member
        JOIN control_plane.runs root ON root.organization_id = member.organization_id
          AND root.id = member.root_run_id AND root.root_run_id = root.id
        WHERE member.organization_id = tenant AND member.id = selected_run;
        IF NOT FOUND THEN RETURN false; END IF;
        IF origin_type <> 'AGENT' THEN RETURN true; END IF;
        IF selected_session IS NULL THEN
            RETURN origin_source <> 'CONTROL_CENTER' OR origin_actor = actor;
        END IF;
    END IF;

    SELECT root.target_type, root.source, root.initiated_by
    INTO origin_type, origin_source, origin_actor
    FROM control_plane.session_turns initial
    JOIN control_plane.runs member ON member.id = initial.run_id
      AND member.organization_id = tenant AND member.session_id = selected_session
    JOIN control_plane.runs root ON root.id = member.root_run_id
      AND root.organization_id = tenant AND root.root_run_id = root.id
    WHERE initial.organization_id = tenant AND initial.session_id = selected_session
      AND initial.turn_number = 1;
    IF NOT FOUND THEN
        -- Пока первый ход не записан, разрешён только создатель сессии.
        RETURN EXISTS (SELECT FROM control_plane.sessions s WHERE s.organization_id = tenant
            AND s.id = selected_session AND s.created_by = actor);
    END IF;
    RETURN origin_type <> 'AGENT' OR origin_source <> 'CONTROL_CENTER' OR origin_actor = actor;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION control_plane.private_chat_allowed(uuid,uuid,text,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION control_plane.private_chat_allowed(uuid,uuid,text,uuid) TO control_plane_runtime;

-- Контроль предшествует разрешающим привязкам, включая системные роли.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION control_plane.catalog_resource_visible(
    tenant uuid, actor uuid, permission text, target_kind text, target_id uuid,
    target_project uuid, target_owner uuid, related_ids jsonb, evaluated_at timestamptz,
    include_project_membership boolean DEFAULT true
) RETURNS boolean LANGUAGE sql STABLE SECURITY INVOKER
SET search_path = pg_catalog, control_plane
AS $$
    SELECT control_plane.private_chat_allowed(tenant, actor, target_kind, target_id) AND EXISTS (
        SELECT 1
        FROM control_plane.access_bindings binding
        JOIN control_plane.application_role_versions version ON version.id = binding.role_version_id
        JOIN control_plane.permission_registry definition ON definition.permission_key = permission
        JOIN control_plane.subjects subject ON subject.id = actor AND subject.organization_id = tenant AND subject.active
        WHERE binding.organization_id = tenant AND binding.state = 'ACTIVE'
          AND (target_project IS NULL OR EXISTS (
              SELECT 1 FROM control_plane.projects project
              WHERE project.id = target_project AND project.organization_id = tenant
                AND project.lifecycle NOT IN ('TRASHED', 'PURGE_PENDING')
          ))
          AND permission = ANY(version.permission_keys)
          AND target_kind = ANY(definition.resource_kinds)
          AND (include_project_membership OR binding.presentation_kind <> 'PROJECT_MEMBERSHIP')
          AND (binding.subject_id = actor OR binding.oidc_group_id IN (
              SELECT membership.group_id FROM control_plane.oidc_group_memberships membership
              WHERE membership.organization_id = tenant AND membership.subject_id = actor
          ))
          AND (binding.valid_from IS NULL OR binding.valid_from <= evaluated_at)
          AND (binding.valid_until IS NULL OR binding.valid_until > evaluated_at)
          AND (NOT binding.require_owner OR target_owner = actor)
          AND CASE binding.scope_kind
              WHEN 'ORGANIZATION' THEN true
              WHEN 'PROJECT' THEN binding.project_id = target_project
              WHEN 'RESOURCE_KIND' THEN binding.resource_kind = target_kind
                  AND (binding.project_id IS NULL OR binding.project_id = target_project)
              WHEN 'RESOURCE_INSTANCE' THEN binding.project_id IS NOT DISTINCT FROM target_project
                  AND ((binding.resource_kind = target_kind AND binding.resource_id = target_id)
                      OR related_ids ->> binding.resource_kind = binding.resource_id::text)
              ELSE false
          END
    );
$$;
-- +goose StatementEnd

RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Private agent chat migration is forward-only';
END $$;
-- +goose StatementEnd
