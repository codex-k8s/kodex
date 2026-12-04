-- name: telegram_personal_destination__create :one
INSERT INTO control_plane.integration_connections(
  ref,organization_id,definition_key,name,state,enabled,masked_credentials_state,public_configuration,created_by,
  definition_version,definition_digest,credential_policy,personal_telegram)
 SELECT @connection_ref,@organization_id::uuid,definition.stable_key,'Telegram ' || @connection_ref,'NOT_CONNECTED',true,
  'NOT_CONFIGURED',@configuration::jsonb,@subject_id::uuid,definition.definition_version,definition.digest,'PROJECT_SHARED',true
 FROM control_plane.integration_definitions definition
 WHERE definition.stable_key='telegram' AND definition.enabled AND definition.definition_version=@definition_version
  AND definition.digest=@definition_digest AND definition.adapter_owner='interaction-gateway'
  AND definition.execution_route='INTERACTION' AND definition.adapter_readiness='READY'
RETURNING id::text,version;
