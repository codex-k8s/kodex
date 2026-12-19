-- name: workflow_snapshot__join_read :one
SELECT pg_catalog.current_setting('join_collapse_limit');
