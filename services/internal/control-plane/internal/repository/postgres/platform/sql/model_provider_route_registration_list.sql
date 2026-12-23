-- name: model_provider_route_registration_list :many
-- Сначала резервируем места для текущего выпуска и незавершённых заявок.
-- Выбранную страницу возвращаем в обычном порядке обновления.
WITH selected AS (
    SELECT ref
    FROM control_plane.model_provider_route_registrations
    WHERE organization_id = @organization_id::uuid
    ORDER BY (state IN ('APPLYING', 'RECONCILIATION_REQUIRED')) DESC,
        (state IN ('SUBMITTED', 'APPROVED')) DESC, updated_at DESC, ref DESC
    LIMIT @row_limit
)
SELECT ref, provider_id, registration_sha256, state, version, problem_code, submitted_at, updated_at,
    step, base_url, protocol, model_ids, addresses, coalesce(plan_sha256,''), expires_at, coalesce(reason_code,'')
FROM control_plane.provider_route_review_status
JOIN selected USING (ref)
WHERE organization_id = @organization_id::uuid
ORDER BY updated_at DESC, ref DESC;
