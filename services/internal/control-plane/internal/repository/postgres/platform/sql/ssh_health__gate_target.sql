-- name: ssh_health__gate_target :one
SELECT COALESCE(health.target_host,''),COALESCE(health.target_login,''),
 CASE WHEN gate.state='OPEN' THEN control_plane.ssh_invocation_identity_current(pin) ELSE false END
FROM control_plane.owner_gates gate
JOIN control_plane.integration_invocations invocation ON invocation.id=gate.integration_invocation_id
 AND invocation.organization_id=gate.organization_id AND invocation.resource_kind='SSH_TARGET'
JOIN control_plane.ssh_invocation_identity_bindings pin ON pin.invocation_id=invocation.id
 AND pin.organization_id=invocation.organization_id AND pin.connection_id=invocation.connection_id
 AND pin.root_run_id=gate.root_run_id AND pin.definition_digest=invocation.definition_digest
JOIN control_plane.integration_broker_identity_revisions identity ON identity.id=pin.identity_revision_id
 AND identity.organization_id=pin.organization_id AND identity.connection_id=pin.connection_id
 AND identity.purpose='SSH_TARGET' AND identity.target_ref=@target_ref
JOIN control_plane.ssh_identity_health_probes health ON health.id=pin.health_probe_id
 AND health.organization_id=pin.organization_id AND health.connection_id=pin.connection_id
 AND health.identity_revision_id=identity.id AND health.definition_digest=pin.definition_digest
 AND health.configuration_digest=pin.configuration_digest AND health.transport_mode=pin.transport_mode
 AND health.observed_subject_digest=pin.subject_digest AND health.outcome='AUTHENTICATED'
 AND health.terminal_state='SUCCEEDED' AND health.applied
WHERE gate.organization_id=@organization_id::uuid AND gate.ref=@gate_ref
 AND (@authority_project_id='' OR gate.project_id=NULLIF(@authority_project_id,'')::uuid);
