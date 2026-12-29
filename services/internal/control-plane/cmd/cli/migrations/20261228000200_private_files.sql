-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '45s';

-- Запись с NULL обозначает явную загрузку в корень общих файлов проекта.
-- Отсутствие записи не является согласием на публикацию.
ALTER TABLE control_plane.project_file_locations ALTER COLUMN folder_id DROP NOT NULL;

-- Ранее созданные по подтверждённому плану общие файлы узнаём по
-- квитанции создания. Замена версии личного файла не меняет его аудиторию.
INSERT INTO control_plane.project_file_locations(artifact_id,folder_id)
SELECT head.id,NULL
FROM control_plane.prepared_content receipt
JOIN control_plane.artifact_revisions rev ON rev.id = receipt.adopted_revision_id
JOIN control_plane.artifact_heads head ON head.id = rev.artifact_id
  AND head.organization_id = receipt.organization_id AND head.project_id = receipt.project_id
  AND head.ref = receipt.prepared_artifact_ref AND head.run_id IS NULL
WHERE receipt.state = 'ADOPTED' AND receipt.plan_revision_id IS NOT NULL
  AND receipt.target_artifact_id IS NULL AND receipt.source_profile IN ('PROJECT','SYSTEM')
ON CONFLICT (artifact_id) DO NOTHING;

-- Даже при наличии полномочий проекта самостоятельные загрузки закрыты,
-- пока сервер не зафиксировал их назначение общему ресурсу.
-- +goose StatementBegin
CREATE FUNCTION control_plane.private_file_allowed(tenant uuid, actor uuid, file_id uuid)
RETURNS boolean LANGUAGE plpgsql STABLE SECURITY INVOKER
SET search_path = pg_catalog, control_plane
AS $$
DECLARE
    head control_plane.artifact_heads%ROWTYPE;
    origin_type text;
    origin_actor uuid;
BEGIN
    IF actor IS NULL OR file_id IS NULL THEN RETURN false; END IF;
    SELECT a.* INTO head FROM control_plane.artifact_heads a
    WHERE a.organization_id = tenant AND a.id = file_id;
    IF NOT FOUND THEN RETURN false; END IF;

    -- Результат и файл рабочей области наследуют происхождение запуска,
    -- включая дочерние шаги процесса. Статус запуска и роль не влияют.
    IF head.run_id IS NOT NULL THEN
        SELECT root.target_type, root.initiated_by INTO origin_type, origin_actor
        FROM control_plane.runs member
        JOIN control_plane.runs root ON root.id = member.root_run_id
          AND root.organization_id = tenant AND root.root_run_id = root.id
        WHERE member.organization_id = tenant AND member.id = head.run_id;
        IF NOT FOUND THEN RETURN false; END IF;
        IF origin_type = 'SYSTEM_ASSISTANT' THEN RETURN origin_actor = actor; END IF;
        RETURN control_plane.private_chat_allowed(tenant, actor, 'RUN', head.run_id);
    END IF;
    IF head.created_by = actor THEN RETURN true; END IF;
    IF head.project_id IS NULL THEN RETURN false; END IF;

    -- Явная общая папка, привязка к знаниям, значок или опубликованный
    -- навык сохраняют назначение при повторном использовании в диалоге.
    IF EXISTS (SELECT FROM control_plane.project_file_locations loc WHERE loc.artifact_id = file_id)
        OR EXISTS (SELECT FROM control_plane.artifact_bindings b WHERE b.artifact_id = file_id
                   AND b.target_kind IN ('KNOWLEDGE','ENVIRONMENT_KNOWLEDGE','AGENT','WORKFLOW'))
        OR EXISTS (SELECT FROM control_plane.agents a WHERE a.organization_id = tenant
                   AND a.project_id = head.project_id AND a.avatar_artifact_id = file_id)
        OR EXISTS (SELECT FROM control_plane.artifact_revisions rev WHERE rev.artifact_id = file_id
                   AND (EXISTS (SELECT FROM control_plane.projects p WHERE p.id = head.project_id
                                AND p.organization_id = tenant AND p.icon_revision_id = rev.id)
                     OR EXISTS (SELECT FROM control_plane.workflows w WHERE w.project_id = head.project_id
                                AND w.organization_id = tenant AND w.icon_revision_id = rev.id)))
        OR EXISTS (SELECT FROM control_plane.skill_bundle_revisions skill
                   JOIN control_plane.skill_bundles bundle ON bundle.id = skill.bundle_id
                   WHERE skill.organization_id = tenant AND bundle.project_id = head.project_id
                     AND skill.state = 'PUBLISHED'
                     AND skill.files @> jsonb_build_array(jsonb_build_object('ArtifactRef',head.ref))) THEN
        RETURN true;
    END IF;

    -- Один лишь черновик, даже FINALIZED, не делает вложение общим.
    -- Нужна сохранённая передача автором в процесс. Старое использование
    -- чужого черновика не может задним числом открыть файл всему проекту.
    RETURN EXISTS (
        SELECT FROM control_plane.attachment_set_items item
        JOIN control_plane.attachment_sets aset ON aset.id = item.attachment_set_id
          AND aset.organization_id = tenant AND aset.project_id = head.project_id
          AND aset.created_by = head.created_by AND aset.state = 'FINALIZED'
        JOIN LATERAL (
            SELECT r.root_run_id FROM control_plane.runs r
            WHERE r.input_attachment_set_id = aset.id AND r.organization_id = tenant AND r.initiated_by = aset.created_by
            UNION ALL
            SELECT m.root_run_id FROM control_plane.work_messages m
            WHERE m.attachment_set_id = aset.id AND m.organization_id = tenant AND m.actor_id = aset.created_by
            UNION ALL
            SELECT COALESCE(r.root_run_id,g.root_run_id)
            FROM control_plane.attachment_bindings b
            LEFT JOIN control_plane.session_turns t ON t.id = b.session_turn_id AND t.organization_id = tenant
            LEFT JOIN control_plane.runs r ON r.id = COALESCE(b.run_id,t.run_id) AND r.organization_id = tenant
            LEFT JOIN control_plane.owner_gates g ON g.id = b.owner_gate_id AND g.organization_id = tenant
            WHERE b.attachment_set_id = aset.id AND b.organization_id = tenant AND b.created_by = aset.created_by
        ) consumer ON true
        JOIN control_plane.runs root ON root.id = consumer.root_run_id AND root.root_run_id = root.id
          AND root.organization_id = tenant AND root.project_id = head.project_id
        WHERE item.artifact_id = file_id AND root.target_type = 'WORKFLOW'
    );
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION control_plane.private_file_allowed(uuid,uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION control_plane.private_file_allowed(uuid,uuid,uuid) TO control_plane_runtime;

-- Меняем только проверку файлов. Определение личного чата и права
-- на RUN и SESSION остаются неизменными, включая проверку первого хода.
-- +goose StatementBegin
DO $privacy$
DECLARE
    target constant regprocedure := 'control_plane.private_chat_allowed(uuid,uuid,text,uuid)'::regprocedure;
    original text;
    definition text;
    attributes jsonb;
    repaired text;
BEGIN
    SELECT p.prosrc, pg_get_functiondef(p.oid), to_jsonb(p)-'prosrc'
      INTO STRICT original, definition, attributes FROM pg_proc p WHERE p.oid = target;
    IF md5(original) <> 'f7d1d3b194f1b8de209fb1c34540be5d' THEN
        RAISE EXCEPTION 'Unexpected private chat predecessor';
    END IF;
    repaired := replace(original, E'    uploader uuid;\n', '');
    repaired := left(repaired, position('        SELECT a.run_id, a.created_by' IN repaired)-1)
        || E'        RETURN control_plane.private_file_allowed(tenant, actor, resource_id);\n'
        || substr(repaired, position('    ELSIF resource_kind = ''SESSION''' IN repaired));
    EXECUTE replace(definition,original,repaired);
    IF NOT EXISTS (SELECT 1 FROM pg_proc p WHERE p.oid=target AND to_jsonb(p)-'prosrc'=attributes AND p.prosrc=repaired) THEN
        RAISE EXCEPTION 'Private file visibility replacement mismatch';
    END IF;
END $privacy$;
-- +goose StatementEnd
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Private files migration is forward-only';
END $$;
-- +goose StatementEnd
