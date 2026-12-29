-- name: chat_share_title :exec
UPDATE control_plane.runs
SET title_source = $3, title = $4, task = $5
WHERE organization_id = $1::uuid AND ref = $2
