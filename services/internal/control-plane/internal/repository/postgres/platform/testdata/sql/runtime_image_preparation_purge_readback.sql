-- Сверка состояния и всей тестовой строки с пустым результатом после удаления.
SELECT COALESCE(preparation.state, ''),
    COALESCE(md5(to_jsonb(preparation)::text), '')
FROM (SELECT $1::text AS ref) AS expected
LEFT JOIN control_plane.runtime_image_preparations preparation ON preparation.ref = expected.ref
