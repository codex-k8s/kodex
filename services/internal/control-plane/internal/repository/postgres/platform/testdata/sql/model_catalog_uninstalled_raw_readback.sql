-- name: model_catalog_uninstalled_raw_readback :one
SELECT EXISTS (
    SELECT FROM control_plane.provider_model_catalog_observations observation
    JOIN control_plane.provider_model_catalog_tasks task ON task.id=observation.task_id
        AND task.organization_id=observation.organization_id
        AND task.provider_account_id=observation.provider_account_id
    CROSS JOIN LATERAL jsonb_array_elements(observation.models) model(value)
    WHERE observation.organization_id=$1::uuid AND task.ref=$2
        AND model.value->>'id'=$3 AND model.value->>'defaultReasoningEffort'='adaptive'
);
