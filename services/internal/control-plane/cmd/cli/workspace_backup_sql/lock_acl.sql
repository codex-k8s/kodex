-- name: workspace_backup__lock_acl :exec
SELECT pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended('kodex.workspace.backup-acl-maintenance.v1',0));
