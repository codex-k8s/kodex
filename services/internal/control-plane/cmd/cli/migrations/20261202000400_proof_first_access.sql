-- +goose Up
SET ROLE control_plane_owner;
ALTER TABLE control_plane.subjects ADD COLUMN proof_first_access_pending boolean NOT NULL DEFAULT false;
RESET ROLE;

-- +goose Down
SET ROLE control_plane_owner;
ALTER TABLE control_plane.subjects DROP COLUMN proof_first_access_pending;
RESET ROLE;
