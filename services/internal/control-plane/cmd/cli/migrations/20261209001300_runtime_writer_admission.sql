-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

-- Только новые аренды после подготовки образа начинают с PENDING.
-- NULL сохраняет прежнее значение полномочий всех существующих аренд.
ALTER TABLE control_plane.runtime_leases
    ADD COLUMN writer_admission text,
    ADD CONSTRAINT runtime_leases_writer_admission CHECK (writer_admission IN ('PENDING','ADMITTED'));

RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $writer_admission$
BEGIN
    RAISE EXCEPTION 'runtime writer admission requires a forward-only migration';
END
$writer_admission$;
-- +goose StatementEnd
