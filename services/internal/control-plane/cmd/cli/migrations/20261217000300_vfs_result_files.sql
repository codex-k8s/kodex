-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

-- Путь неизменяемого результата принадлежит тому же логическому документу.
-- Права чтения и версия содержимого проверяются через сам артефакт.
CREATE TABLE control_plane.vfs_result_files (
    artifact_id uuid PRIMARY KEY REFERENCES control_plane.artifact_heads(id) ON DELETE CASCADE,
    folder_path text NOT NULL CHECK (
        octet_length(folder_path) BETWEEN 1 AND 512
        AND folder_path !~ '(^|/)([.]{0,2})(/|$)'
        AND folder_path !~ '[[:cntrl:]]'
        AND strpos(folder_path,chr(92)) = 0
        AND cardinality(string_to_array(folder_path,'/')) <= 16
    )
);
REVOKE ALL ON control_plane.vfs_result_files FROM control_plane_runtime;
GRANT SELECT, INSERT ON control_plane.vfs_result_files TO control_plane_runtime;
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Result folders are forward-only';
END $$;
-- +goose StatementEnd
