-- name: workspace_backup__inspect_acl :many
-- Только системные каталоги и прямые права роли резервного копирования.
WITH objects(label, object_id, acl, permission) AS (
    SELECT n.nspname::text || '.' || c.relname::text, c.oid, c.relacl, 'SELECT'::text
    FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
    WHERE n.nspname IN ('public','control_plane') AND c.relkind IN ('r','p','v','m','f')
      AND ($1::boolean OR n.nspname::text || '.' || c.relname::text = ANY(pg_catalog.string_to_array($2::text, ',')))
    UNION ALL
    SELECT n.nspname::text || '.' || c.relname::text, c.oid, c.relacl, p.permission
    FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
    CROSS JOIN (VALUES ('SELECT'),('USAGE')) p(permission)
    WHERE $1 AND c.relkind='S' AND n.nspname IN ('public','control_plane')
    UNION ALL
    SELECT 'schema.' || nspname::text, oid, nspacl, 'USAGE'
    FROM pg_catalog.pg_namespace WHERE $1 AND nspname IN ('control_plane','public')
    UNION ALL
    SELECT 'database.control_plane', oid, datacl, 'CONNECT'
    FROM pg_catalog.pg_database WHERE $1 AND datname='control_plane'
    UNION ALL
    SELECT 'default.' || p.label, 0::oid, d.defaclacl, p.permission
    FROM (VALUES ('tables','r','SELECT'),('sequences','S','SELECT'),('sequences','S','USAGE')) p(label,kind,permission)
    LEFT JOIN pg_catalog.pg_default_acl d ON d.defaclnamespace='control_plane'::pg_catalog.regnamespace
        AND d.defaclrole='control_plane_owner'::pg_catalog.regrole AND d.defaclobjtype::text=p.kind
    WHERE $1 OR p.label='tables'
)
SELECT o.label, o.permission,
       EXISTS (SELECT 1 FROM pg_catalog.aclexplode(o.acl) g
           WHERE g.grantee=b.oid AND g.privilege_type=o.permission AND NOT g.is_grantable),
       coalesce(o.acl::text, ''), pg_catalog.jsonb_build_array(o.object_id, b.oid, db.oid,
           pg_catalog.inet_server_addr(), pg_catalog.inet_server_port(), pg_catalog.pg_postmaster_start_time())::text
FROM objects o CROSS JOIN pg_catalog.pg_roles b CROSS JOIN pg_catalog.pg_database db
WHERE b.rolname='kodex_backup_reader' AND b.rolcanlogin AND NOT b.rolsuper
  AND db.datname=pg_catalog.current_database() AND db.datname='control_plane'
  AND session_user='control_plane_migrator'
ORDER BY o.label, o.permission
