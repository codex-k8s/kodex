(SELECT '00000000-0000-4000-8000-000000000001'::uuid AS organization_id,
        $2::text AS state, $3::text AS operation, $4::bigint AS generation,
        CASE WHEN $5::boolean THEN $1::uuid END AS effect_receipt_id) AS fixture
