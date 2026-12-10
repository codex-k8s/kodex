-- name: provider_registration_for_account :one
SELECT definition.capabilities->'modelProvider', COALESCE(definition.capabilities->>'configurationDigest', '')
FROM control_plane.provider_definitions definition
WHERE definition.stable_key=@definition_key AND definition.adapter_key=definition.stable_key AND definition.enabled
  AND definition.capabilities->>'managedBy'='git'
FOR SHARE OF definition NOWAIT;
