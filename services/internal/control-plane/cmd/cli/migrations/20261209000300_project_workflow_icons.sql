-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

-- Ссылки хранят точную версию файла. Удаление файла автоматически сбрасывает изображение.
ALTER TABLE control_plane.projects ADD COLUMN icon_revision_id uuid
    REFERENCES control_plane.artifact_revisions(id) ON DELETE SET NULL;
ALTER TABLE control_plane.workflows ADD COLUMN icon_revision_id uuid
    REFERENCES control_plane.artifact_revisions(id) ON DELETE SET NULL;
CREATE INDEX projects_icon_revision_idx ON control_plane.projects(icon_revision_id) WHERE icon_revision_id IS NOT NULL;
CREATE INDEX workflows_icon_revision_idx ON control_plane.workflows(icon_revision_id) WHERE icon_revision_id IS NOT NULL;

RESET ROLE;

-- +goose Down
SELECT 1;
