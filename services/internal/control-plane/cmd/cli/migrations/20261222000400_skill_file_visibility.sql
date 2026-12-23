-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

-- Сначала выбираем точное совпадение для очередного файла. Иначе при
-- раскрытии представления планировщик может проверять доступ ко всем
-- файлам организации до сравнения ссылок. Сохраняем проверку каждого
-- совпадения и отказ при отсутствии видимой записи хотя бы для одного файла.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION control_plane.skill_revision_visible(tenant uuid,actor uuid,revision_id uuid,evaluated_at timestamptz)
RETURNS boolean LANGUAGE sql STABLE SECURITY INVOKER AS $$
    SELECT revision_id IS NULL OR EXISTS (
        SELECT 1 FROM control_plane.skill_bundle_revisions revision
        WHERE revision.organization_id=tenant AND revision.id=revision_id
          AND NOT EXISTS (
            SELECT 1 FROM jsonb_array_elements(revision.files) file
            WHERE NOT EXISTS (
                WITH matching AS MATERIALIZED (
                    SELECT target.kind,target.id,target.project_id,target.owner_id,target.related_ids
                    FROM control_plane.catalog_access_targets target
                    WHERE target.organization_id=tenant AND target.kind='ARTIFACT' AND target.ref=file->>'ArtifactRef'
                )
                SELECT 1 FROM matching target
                WHERE control_plane.catalog_resource_visible(tenant,actor,'artifact.view',target.kind,target.id,
                    target.project_id,target.owner_id,target.related_ids,evaluated_at,false)
            )
          )
    );
$$;
-- +goose StatementEnd
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Skill file visibility migration is forward-only';
END $$;
-- +goose StatementEnd
