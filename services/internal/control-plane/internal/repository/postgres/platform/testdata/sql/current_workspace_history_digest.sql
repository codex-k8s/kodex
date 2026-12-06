-- Отпечаток упорядоченной истории одноразовой базы, включая состояния принятия.
SELECT encode(public.digest(convert_to(
    jsonb_agg(jsonb_build_array(version_id, is_applied) ORDER BY id)::text, 'UTF8'), 'sha256'), 'hex')
FROM public.goose_db_version
