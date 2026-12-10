-- name: provider_model_offers__lock_account :one
SELECT id::text, definition_key
FROM control_plane.provider_accounts
WHERE organization_id = @organization_id::uuid
  AND ref = @account_ref
  AND state NOT IN ('DELETING', 'DELETED')
FOR UPDATE;
