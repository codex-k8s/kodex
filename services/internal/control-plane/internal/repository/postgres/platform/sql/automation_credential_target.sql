-- name: automation_credential_target :one
SELECT EXISTS (
 SELECT 1 FROM control_plane.idempotency_receipts WHERE organization_id=$1::uuid AND actor_id=$3::uuid
   AND operation=$4 AND idempotency_key=$5 AND expires_at>statement_timestamp()
), CASE WHEN $6<>'' THEN
  (SELECT version FROM control_plane.automation_rules WHERE organization_id=$1::uuid AND project_id=$2::uuid AND ref=$6 AND state<>'ARCHIVED' AND (draft->'source'->>'kind'='WEBHOOK' OR endpoint_ref IS NOT NULL))
 ELSE (SELECT version FROM control_plane.automation_receivers WHERE organization_id=$1::uuid AND project_id=$2::uuid AND ref=$7) END
