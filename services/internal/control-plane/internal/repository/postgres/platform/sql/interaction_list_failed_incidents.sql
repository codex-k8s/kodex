-- name: interaction_list_failed_incidents :many
SELECT
    delivery.ref,
    project.ref,
    run.ref,
    delivery.state,
    delivery.attempt,delivery.execution_max_attempts,
    delivery.created_at
FROM control_plane.interaction_deliveries delivery
JOIN control_plane.projects project ON project.id = delivery.project_id
JOIN control_plane.runs run ON run.id = delivery.root_run_id
WHERE delivery.organization_id = @organization_id::uuid
  AND delivery.capability_key <> 'mattermost.subscription_notifications'
  AND (
      delivery.state IN ('FAILED','UNKNOWN_OUTCOME')
      OR (delivery.state = 'SUCCEEDED' AND delivery.attempt > 1)
  )
ORDER BY delivery.updated_at DESC
LIMIT 100
