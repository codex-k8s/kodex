-- name: telegram_personal_destination__bind :exec
INSERT INTO control_plane.telegram_personal_destinations(organization_id,project_id,subject_id,connection_id)
VALUES (@organization_id::uuid,@project_id::uuid,@subject_id::uuid,@connection_id::uuid);
