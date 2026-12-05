-- Общий запрос для допуска обновлений по точным версиям каталога.
-- bootstrap_upgrade.py подставляет штатный запрос каталога из того же checkout.
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout = '15s';
SET LOCAL lock_timeout = '500ms';
SET LOCAL search_path = pg_catalog;

WITH qualified_catalog(value) AS MATERIALIZED (
  /* KODEX_MANAGED_KUBERNETES_CATALOG */
), migration_history AS (
  SELECT max(version_id) FILTER (WHERE is_applied) AS head,
    jsonb_agg(jsonb_build_array(version_id, is_applied) ORDER BY id) AS applied
  FROM public.goose_db_version
), public_sequences AS (
  SELECT c.oid, c.relname, c.relowner, c.relpersistence, c.reloptions, c.relacl,
    s.seqtypid, s.seqstart, s.seqincrement, s.seqmin, s.seqmax, s.seqcache, s.seqcycle
  FROM pg_class c JOIN pg_sequence s ON s.seqrelid = c.oid
  WHERE c.relnamespace = 'public'::regnamespace AND c.relkind = 'S'
), goose_sequence AS (
  SELECT r.oid, r.relowner, r.relacl
  FROM public_sequences r
  WHERE r.relname = 'goose_db_version_id_seq'
    AND r.relowner = 'control_plane_owner'::regrole AND r.relpersistence = 'p' AND r.reloptions IS NULL
    AND r.seqtypid = 'integer'::regtype AND r.seqstart = 1 AND r.seqincrement = 1
    AND r.seqmin = 1 AND r.seqmax = 2147483647 AND r.seqcache = 1 AND NOT r.seqcycle
    AND EXISTS (
      SELECT 1 FROM pg_depend d JOIN pg_attribute a
        ON a.attrelid = d.refobjid AND a.attnum = d.refobjsubid
      WHERE d.classid = 'pg_class'::regclass AND d.objid = r.oid AND d.objsubid = 0
        AND d.refclassid = 'pg_class'::regclass AND d.refobjid = 'public.goose_db_version'::regclass
        AND d.deptype = 'i' AND a.attname = 'id' AND a.atttypid = 'integer'::regtype
        AND a.attidentity = 'd' AND NOT a.attisdropped
    )
), goose_acl AS (
  SELECT roles.grantor, roles.grantee, roles.privilege_type, roles.is_grantable
  FROM goose_sequence seq CROSS JOIN LATERAL
    aclexplode(coalesce(seq.relacl, acldefault('S', seq.relowner))) roles
)
SELECT jsonb_build_object(
  'database', current_database(),
  'readOnly', current_setting('transaction_read_only'),
  'serverVersionNum', current_setting('server_version_num')::integer,
  'gooseVersion', head,
  'historySHA256', encode(public.digest(convert_to(applied::text, 'UTF8'), 'sha256'), 'hex'),
  'catalogSHA256', value->>'catalogDigest',
  'publicSequenceSafe', (
    (SELECT count(*) FROM public_sequences) = 1
    AND (SELECT count(*) FROM goose_sequence) = 1
    AND NOT EXISTS (
      SELECT 1 FROM goose_acl
      WHERE grantor <> 'control_plane_owner'::regrole OR is_grantable
        OR grantee NOT IN ('control_plane_owner'::regrole, 'control_plane_migrator'::regrole, 'kodex_backup_reader'::regrole)
        OR (grantee = 'kodex_backup_reader'::regrole AND privilege_type NOT IN ('SELECT', 'USAGE'))
    )
    AND (SELECT count(*) FROM goose_acl WHERE grantee = 'control_plane_owner'::regrole
      AND privilege_type IN ('SELECT', 'USAGE', 'UPDATE')) = 3
    AND (SELECT count(*) FROM goose_acl WHERE grantee = 'control_plane_migrator'::regrole
      AND privilege_type IN ('SELECT', 'USAGE', 'UPDATE')) = 3
    AND (SELECT count(*) FROM goose_acl WHERE grantee = 'kodex_backup_reader'::regrole) IN (0, 2)
  )
)::text
FROM qualified_catalog CROSS JOIN migration_history;
ROLLBACK;
