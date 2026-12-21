-- name: workflow_snapshot__join_set :one
SELECT pg_catalog.set_config('join_collapse_limit',@mode,true);
