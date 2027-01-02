-- name: runtime_claimexecution_select_claimable_agent_executions :many
SELECT n.id::text,
       n.ref,
       n.run_id::text,
       r.ref,
       r.root_run_id::text,
       root.ref,
       COALESCE(r.project_id::text, ''),
       COALESCE(p.ref, ''),
       initiator.ref,
       initiator.display_name,
       organization.ref,
       organization.name,
       COALESCE(p.name, ''),
       r.session_id::text,
       s.ref,
       COALESCE(t.content,r.task),
       r.source,
       CASE WHEN root.target_type = 'WORKFLOW' THEN root.target_ref ELSE '' END,
       COALESCE((
           SELECT schedule.ref
           FROM control_plane.schedule_occurrences occurrence
           JOIN control_plane.schedules schedule ON schedule.id = occurrence.schedule_id
           WHERE occurrence.run_id = schedule_origin.run_id
             AND occurrence.organization_id = r.organization_id
           ORDER BY occurrence.created_at DESC
           LIMIT 1
       ), ''),
       n.workflow_step_key,
       COALESCE(t.turn_number, 0),
       a.ref,
       a.name,
       COALESCE(provider_route.profile, a.runtime_key),
       rp.runtime_revision,
       rp.provider,
       COALESCE(provider_route.model, runtime_config.model),
       pa.id::text,
       pa.ref,
       pcr.id::text,
       pcr.ref,
       pcr.revision_number,
       pcr.secret_name,
       pcr.secret_uid::text,
       pcr.secret_resource_version,
       pcr.content_sha256,
       iv.ref,
       iv.digest,
       iv.content || CASE
           WHEN a.system_key = 'system-assistant' AND COALESCE(ar.owner_instructions, '') <> ''
               THEN E'\n\n<owner-instructions>\n' || ar.owner_instructions || E'\n</owner-instructions>'
           ELSE ''
       END,
       a.capabilities,
       COALESCE((
           SELECT membership.role
           FROM control_plane.memberships membership
           WHERE membership.organization_id = r.organization_id
             AND membership.project_id IS NULL
             AND membership.subject_id = root.initiated_by
             AND membership.active
           LIMIT 1
       ), ''),
       COALESCE((
           SELECT membership.permissions
           FROM control_plane.memberships membership
           WHERE membership.organization_id = r.organization_id
             AND membership.project_id = r.project_id
             AND membership.subject_id = root.initiated_by
             AND membership.active
           LIMIT 1
       ), '{}'::text[]),
       CASE
           WHEN r.work_message_pump AND r.target_type='WORKFLOW' THEN '{}'::text[]
           WHEN workflow_version.spec->>'ExecutionMode'='SERVER_DAG_V1'
            AND n.workflow_step_key LIKE 'workflow.coordinator.exception.%'
               THEN ARRAY['platform.artifact.manage']::text[]
           WHEN workflow_version.id IS NOT NULL
            AND n.workflow_step_key LIKE 'workflow.coordinator.%'
               -- Локальные файлы координатора требуют выданного агенту artifact grant;
               -- этот allowlist ещё пересекается с actor/agent/current gate authority.
               THEN ARRAY['platform.run.delegate','platform.artifact.manage']::text[]
           ELSE COALESCE((
               SELECT ARRAY(
                   SELECT capability.value
                   FROM jsonb_array_elements_text(
                       CASE
                           WHEN jsonb_typeof(step.value -> 'RequiredCapabilityKeys') = 'array'
                               THEN step.value -> 'RequiredCapabilityKeys'
                           ELSE '[]'::jsonb
                       END
                   ) capability(value)
               )
               FROM jsonb_array_elements(
                   CASE
                       WHEN jsonb_typeof(workflow_version.spec -> 'Steps') = 'array'
                           THEN workflow_version.spec -> 'Steps'
                       ELSE '[]'::jsonb
                   END
               ) step(value)
               WHERE step.value ->> 'Key' = n.workflow_step_key
               LIMIT 1
           ), '{}'::text[])
       END,
       CASE
           WHEN NOT n.human_gate_after THEN NULL::text[]
           WHEN workflow_version.id IS NULL THEN '{}'::text[]
           ELSE COALESCE((
               SELECT ARRAY(
                   SELECT capability.value
                   FROM jsonb_array_elements_text(
                       CASE
                           WHEN jsonb_typeof(step.value -> 'RequiredCapabilityKeys') = 'array'
                               THEN step.value -> 'RequiredCapabilityKeys'
                           ELSE '[]'::jsonb
                       END
                   ) capability(value)
               )
               FROM jsonb_array_elements(
                   CASE
                       WHEN jsonb_typeof(workflow_version.spec -> 'Steps') = 'array'
                           THEN workflow_version.spec -> 'Steps'
                       ELSE '[]'::jsonb
                   END
               ) step(value)
               WHERE step.value ->> 'Key' = n.workflow_step_key
               LIMIT 1
           ), '{}'::text[])
       END,
       CASE WHEN 'platform.artifact.manage'=ANY(a.capabilities) THEN
       COALESCE((SELECT array_agg(knowledge_artifact.ref ORDER BY knowledge_binding.created_at)
                 FROM control_plane.agent_knowledge_bindings knowledge_binding
                 JOIN control_plane.artifact_history knowledge_artifact ON knowledge_artifact.id=knowledge_binding.artifact_id AND knowledge_artifact.revision_id=knowledge_binding.revision_id
                 WHERE knowledge_binding.agent_ref=a.ref
                   AND knowledge_artifact.organization_id=r.organization_id
                   AND knowledge_artifact.project_id=r.project_id
                   AND control_plane.private_chat_allowed(r.organization_id,root.initiated_by,'ARTIFACT',knowledge_artifact.id)
                   AND knowledge_artifact.scan_state IN ('CLEAN','NOT_SCANNED')
                   AND knowledge_artifact.lifecycle_state='ACTIVE'),'{}')
       ELSE '{}'::text[] END,
       r.input || CASE WHEN r.source = 'SCHEDULE' THEN COALESCE((
           SELECT jsonb_build_object('automation', jsonb_build_object(
               'occurrenceRef', occurrence.ref, 'attempt', occurrence.attempt,
               'scheduleRef', schedule.ref, 'scheduleRevisionRef', revision.ref,
               'scheduleRevision', revision.revision, 'scheduleRevisionDigest', revision.digest,
               'name',revision.name,'timezone',revision.timezone,'scheduledAt',occurrence.scheduled_for,
               'targetRef', occurrence.target_ref, 'targetVersion', occurrence.target_version,
               'targetDigest', occurrence.target_digest, 'text', occurrence.automation_text,
               'textDigest', occurrence.automation_text_digest, 'promptInputs', occurrence.prompt_inputs,
               'promptInputsDigest', occurrence.prompt_inputs_digest, 'promptInputFormat', occurrence.prompt_input_format,
               'promptInputsRaw', occurrence.prompt_inputs::text))
           FROM control_plane.schedule_occurrences occurrence
           JOIN control_plane.schedules schedule ON schedule.id = occurrence.schedule_id
           JOIN control_plane.schedule_revisions revision ON revision.id = occurrence.schedule_revision_id
           WHERE occurrence.run_id = schedule_origin.run_id AND occurrence.organization_id = r.organization_id
       ), '{}'::jsonb) ELSE '{}'::jsonb END,
       COALESCE(input_attachment_set.ref, ''),
       COALESCE(input_attachment_set.manifest_digest, ''),
       COALESCE(input_attachment_set.purpose, ''),
       CASE WHEN 'platform.artifact.manage'=ANY(a.capabilities) THEN COALESCE((
           SELECT jsonb_agg(jsonb_build_object(
               'ref', runtime_set.ref,
               'manifestDigest', runtime_set.manifest_digest,
               'purpose', runtime_set.purpose,
               'scope', runtime_set.usage_scope,
               'provenance', runtime_set.provenance,
               'turnRef', runtime_set.turn_ref
           ) ORDER BY runtime_set.scope_order, runtime_set.turn_number, runtime_set.ref)
           FROM (
               SELECT input_attachment_set.ref,
                      input_attachment_set.manifest_digest,
                      input_attachment_set.purpose,
                      'INPUT'::text AS usage_scope,
                      'CURRENT_TURN'::text AS provenance,
                      COALESCE(t.ref, '') AS turn_ref,
                      0::integer AS scope_order,
                      COALESCE(t.turn_number, 0)::bigint AS turn_number
               WHERE input_attachment_set.id IS NOT NULL
                 AND input_attachment_set.state = 'FINALIZED'

               UNION ALL

               SELECT previous_set.ref,
                      previous_set.manifest_digest,
                      previous_set.purpose,
                      'SESSION'::text,
                      'SESSION_HISTORY'::text,
                      previous_turn.ref,
                      1::integer,
                      previous_turn.turn_number
               FROM LATERAL (
                   SELECT DISTINCT ON (candidate.attachment_set_id)
                          candidate.id,
                          candidate.ref,
                          candidate.turn_number,
                          candidate.attachment_set_id
                   FROM control_plane.session_turns AS candidate
                   WHERE candidate.session_id = s.id
                     AND candidate.attachment_set_id IS NOT NULL
                     AND (t.id IS NULL OR candidate.id <> t.id)
                   ORDER BY candidate.attachment_set_id, candidate.turn_number
               ) AS previous_turn
               JOIN control_plane.attachment_sets AS previous_set
                 ON previous_set.id = previous_turn.attachment_set_id
                AND previous_set.state = 'FINALIZED'
               WHERE (input_attachment_set.id IS NULL OR previous_set.id <> input_attachment_set.id)
                 AND previous_set.item_count = (
                     SELECT count(*)
                     FROM control_plane.attachment_set_items AS eligible_item
                     JOIN control_plane.artifact_history AS eligible_artifact
                       ON eligible_artifact.id = eligible_item.artifact_id
                     JOIN control_plane.artifact_revision_content AS eligible_content
                       ON eligible_content.revision_id = eligible_artifact.revision_id
                     WHERE eligible_item.attachment_set_id = previous_set.id
                       AND control_plane.private_chat_allowed(r.organization_id,root.initiated_by,'ARTIFACT',eligible_artifact.id)
                       AND eligible_artifact.scan_state IN ('CLEAN','NOT_SCANNED')
                       AND (
                           eligible_artifact.lifecycle_state = 'ACTIVE'
                           OR (
                               eligible_artifact.lifecycle_state = 'DELETED'
                               AND eligible_artifact.deleted_at > r.created_at
                           )
                       )
                       AND eligible_artifact.ref = eligible_item.artifact_ref
                       AND eligible_artifact.revision = eligible_item.artifact_revision
                       AND eligible_artifact.file_name = eligible_item.file_name
                       AND eligible_artifact.media_type = eligible_item.media_type
                       AND eligible_artifact.size_bytes = eligible_item.size_bytes
                       AND eligible_artifact.digest = eligible_item.digest
                       AND eligible_artifact.source = eligible_item.source
                       AND eligible_content.digest = eligible_item.digest
                       AND eligible_content.size_bytes = eligible_item.size_bytes
                 )
           ) AS runtime_set
       ), '[]'::jsonb) ELSE '[]'::jsonb END,
       CASE WHEN 'platform.artifact.manage'=ANY(a.capabilities) THEN COALESCE((
           SELECT jsonb_agg(jsonb_build_object(
               'ref', runtime_artifact.ref,
               'fileName', runtime_artifact.file_name,
               'mediaType', runtime_artifact.media_type,
               'sizeBytes', runtime_artifact.size_bytes,
               'digest', runtime_artifact.digest,
               'revision', runtime_artifact.revision,
               'version', runtime_artifact.version,
               'source', runtime_artifact.source,
               'scope', runtime_artifact.usage_scope,
               'position', runtime_artifact.position,
               'attachmentSetRef', runtime_artifact.attachment_set_ref,
               'attachmentPurpose', runtime_artifact.attachment_purpose,
               'provenance', runtime_artifact.provenance
           ) ORDER BY runtime_artifact.scope_order,
                      runtime_artifact.set_order,
                      runtime_artifact.position,
                      runtime_artifact.file_name,
                      runtime_artifact.ref)
           FROM (
                   SELECT item.artifact_ref AS ref,
                          item.file_name,
                          item.media_type,
                          item.size_bytes,
                          item.digest,
                          item.artifact_revision AS revision,
                          item.artifact_version AS version,
                          item.source,
                          'INPUT'::text AS usage_scope,
                          item.position,
                          0::integer AS scope_order,
                          0::bigint AS set_order,
                          input_attachment_set.ref AS attachment_set_ref,
                          input_attachment_set.purpose AS attachment_purpose,
                          'CURRENT_TURN'::text AS provenance
                   FROM control_plane.attachment_set_items AS item
                   JOIN control_plane.artifact_history AS artifact ON artifact.id = item.artifact_id
                   JOIN control_plane.artifact_revision_content AS content ON content.revision_id = artifact.revision_id
                   WHERE item.attachment_set_id = input_attachment_set.id
                     AND artifact.scan_state IN ('CLEAN','NOT_SCANNED')
                     AND artifact.lifecycle_state IN ('ACTIVE', 'DELETED')
                     AND artifact.ref = item.artifact_ref
                     AND artifact.revision = item.artifact_revision
                     AND artifact.file_name = item.file_name
                     AND artifact.media_type = item.media_type
                     AND artifact.size_bytes = item.size_bytes
                     AND artifact.digest = item.digest
                     AND artifact.source = item.source
                     AND content.digest = item.digest
                     AND content.size_bytes = item.size_bytes
                     AND input_attachment_set.state = 'FINALIZED'

                   UNION ALL

                   SELECT previous_item.artifact_ref,
                          previous_item.file_name,
                          previous_item.media_type,
                          previous_item.size_bytes,
                          previous_item.digest,
                          previous_item.artifact_revision,
                          previous_item.artifact_version,
                          previous_item.source,
                          'SESSION'::text AS usage_scope,
                          previous_item.position,
                          1::integer AS scope_order,
                          previous_turn.turn_number AS set_order,
                          previous_set.ref AS attachment_set_ref,
                          previous_set.purpose AS attachment_purpose,
                          'SESSION_HISTORY'::text AS provenance
                   FROM LATERAL (
                       SELECT DISTINCT ON (candidate.attachment_set_id)
                              candidate.id,
                              candidate.ref,
                              candidate.turn_number,
                              candidate.attachment_set_id
                       FROM control_plane.session_turns AS candidate
                       WHERE candidate.session_id = s.id
                         AND candidate.attachment_set_id IS NOT NULL
                         AND (t.id IS NULL OR candidate.id <> t.id)
                       ORDER BY candidate.attachment_set_id, candidate.turn_number
                   ) AS previous_turn
                   JOIN control_plane.attachment_sets AS previous_set
                     ON previous_set.id = previous_turn.attachment_set_id
                    AND previous_set.state = 'FINALIZED'
                   JOIN control_plane.attachment_set_items AS previous_item
                     ON previous_item.attachment_set_id = previous_set.id
                   JOIN control_plane.artifact_history AS previous_artifact
                     ON previous_artifact.id = previous_item.artifact_id
                   JOIN control_plane.artifact_revision_content AS previous_content
                     ON previous_content.revision_id = previous_artifact.revision_id
                   WHERE (input_attachment_set.id IS NULL OR previous_set.id <> input_attachment_set.id)
                     AND previous_artifact.scan_state IN ('CLEAN','NOT_SCANNED')
                     AND (
                         previous_artifact.lifecycle_state = 'ACTIVE'
                         OR (
                             previous_artifact.lifecycle_state = 'DELETED'
                             AND previous_artifact.deleted_at > r.created_at
                         )
                     )
                     AND previous_artifact.ref = previous_item.artifact_ref
                     AND previous_artifact.revision = previous_item.artifact_revision
                     AND previous_artifact.file_name = previous_item.file_name
                     AND previous_artifact.media_type = previous_item.media_type
                     AND previous_artifact.size_bytes = previous_item.size_bytes
                     AND previous_artifact.digest = previous_item.digest
                     AND previous_artifact.source = previous_item.source
                     AND previous_content.digest = previous_item.digest
                     AND previous_content.size_bytes = previous_item.size_bytes
                     AND previous_set.item_count = (
                         SELECT count(*)
                         FROM control_plane.attachment_set_items AS eligible_item
                         JOIN control_plane.artifact_history AS eligible_artifact
                           ON eligible_artifact.id = eligible_item.artifact_id
                         JOIN control_plane.artifact_revision_content AS eligible_content
                           ON eligible_content.revision_id = eligible_artifact.revision_id
                         WHERE eligible_item.attachment_set_id = previous_set.id
                           AND control_plane.private_chat_allowed(r.organization_id,root.initiated_by,'ARTIFACT',eligible_artifact.id)
                           AND eligible_artifact.scan_state IN ('CLEAN','NOT_SCANNED')
                           AND (
                               eligible_artifact.lifecycle_state = 'ACTIVE'
                               OR (
                                   eligible_artifact.lifecycle_state = 'DELETED'
                                   AND eligible_artifact.deleted_at > r.created_at
                               )
                           )
                           AND eligible_artifact.ref = eligible_item.artifact_ref
                           AND eligible_artifact.revision = eligible_item.artifact_revision
                           AND eligible_artifact.file_name = eligible_item.file_name
                           AND eligible_artifact.media_type = eligible_item.media_type
                           AND eligible_artifact.size_bytes = eligible_item.size_bytes
                           AND eligible_artifact.digest = eligible_item.digest
                           AND eligible_artifact.source = eligible_item.source
                           AND eligible_content.digest = eligible_item.digest
                           AND eligible_content.size_bytes = eligible_item.size_bytes
                     )

                   UNION ALL

                   SELECT knowledge_artifact.ref,
                          knowledge_artifact.file_name,
                          knowledge_artifact.media_type,
                          knowledge_artifact.size_bytes,
                          knowledge_artifact.digest,
                          knowledge_artifact.revision,
                          knowledge_artifact.version,
                          knowledge_artifact.source,
                          'KNOWLEDGE'::text AS usage_scope,
                          row_number() OVER (ORDER BY knowledge_binding.created_at, knowledge_artifact.ref),
                          2::integer AS scope_order,
                          0::bigint AS set_order,
                          ''::text AS attachment_set_ref,
                          'PROJECT_KNOWLEDGE'::text AS attachment_purpose,
                          'PROJECT_BINDING'::text AS provenance
                   FROM control_plane.agent_knowledge_bindings AS knowledge_binding
                   JOIN control_plane.artifact_history AS knowledge_artifact ON knowledge_artifact.id = knowledge_binding.artifact_id AND knowledge_artifact.revision_id=knowledge_binding.revision_id
                   JOIN control_plane.artifact_revision_content AS knowledge_content ON knowledge_content.revision_id = knowledge_artifact.revision_id
                   WHERE knowledge_binding.agent_ref = a.ref
                     AND knowledge_artifact.organization_id = r.organization_id
                     AND knowledge_artifact.project_id = r.project_id
                     AND control_plane.private_chat_allowed(r.organization_id,root.initiated_by,'ARTIFACT',knowledge_artifact.id)
                     AND knowledge_artifact.scan_state IN ('CLEAN','NOT_SCANNED')
                     AND knowledge_artifact.lifecycle_state = 'ACTIVE'
           ) AS runtime_artifact
       ), '[]'::jsonb) ELSE '[]'::jsonb END,
       n.attempt,
       COALESCE((
           SELECT max(lease.generation)
           FROM control_plane.runtime_leases lease
           WHERE lease.node_id = n.id
       ), 0) + 1,
       COALESCE(t.ref, ''),
       CASE WHEN r.target_type = 'SYSTEM_ASSISTANT' AND assistant_profile.id IS NOT NULL THEN 'project-assistant'
            ELSE COALESCE(a.system_key, '') END,
       CASE WHEN r.target_type = 'SYSTEM_ASSISTANT' THEN COALESCE(assistant_profile.ref, '') ELSE '' END,
       COALESCE((
           SELECT jsonb_agg(jsonb_build_object(
               'ref', integration_grant.ref,
		       'grantVersion', integration_grant.version::text,
               'approvalPolicy', integration_grant.approval_policy,
               'connectionRef', connection.ref,
               'connectionVersion', connection.version::text,
               'definitionKey', connection.definition_key,
               'definitionVersion', connection.definition_version,
               'definitionDigest', connection.definition_digest,
               'connectionName', connection.name,
               'capabilityKey', integration_grant.capability_key,
               'capabilityName', capability.value ->> 'name',
               'capabilityDescription', capability.value ->> 'description',
               'operation', capability.value ->> 'operation',
               'inputSchema', capability.value ->> 'inputSchema',
               'inputSchemaSha256', capability.value ->> 'inputSchemaSha256',
               'risk', capability.value ->> 'risk'
           ) ORDER BY connection.name, integration_grant.capability_key)
           FROM control_plane.integration_grants integration_grant
           JOIN control_plane.integration_connections connection ON connection.id = integration_grant.connection_id
           JOIN control_plane.integration_definitions definition ON definition.stable_key = connection.definition_key
           JOIN LATERAL jsonb_array_elements(definition.capabilities) capability(value)
             ON capability.value ->> 'key' = integration_grant.capability_key
           WHERE integration_grant.organization_id = r.organization_id
             AND integration_grant.target_kind = 'AGENT'
             AND integration_grant.target_ref = a.ref
             AND integration_grant.enabled
             AND integration_grant.definition_version=connection.definition_version
             AND integration_grant.definition_digest=connection.definition_digest
             AND definition.enabled
             AND (definition.adapter_owner,definition.execution_route) IN
                 (('integration-gateway','MANAGED_MCP'),('interaction-gateway','INTERACTION'))
             AND definition.adapter_readiness = 'READY'
             AND capability.value->>'operation' NOT IN ('mattermost.inbound','mattermost.gate_decisions')
             AND connection.enabled
             AND connection.lifecycle_state='ACTIVE'
             AND ((connection.credential_policy='PROJECT_SHARED' AND connection.state='CONNECTED')
               OR (connection.credential_policy='INITIATOR_REQUIRED'
                 AND control_plane.integration_connection_configuration_ready(connection.id)))
           ), '[]'::jsonb),
           CASE
               WHEN r.work_message_pump AND r.target_type='WORKFLOW' THEN '[]'::jsonb
               WHEN workflow_version.spec->>'ExecutionMode'='SERVER_DAG_V1'
                AND n.workflow_step_key LIKE 'workflow.coordinator.exception.%' THEN '[]'::jsonb
               WHEN a.system_key IS DISTINCT FROM 'system-assistant'
                AND 'platform.run.delegate' <> ALL(a.capabilities)
                AND NOT (root.workflow_version_id IS NOT NULL
                         AND n.workflow_step_key LIKE 'workflow.coordinator.%') THEN '[]'::jsonb
               ELSE COALESCE((
                   SELECT jsonb_agg(jsonb_build_object(
                       'ref', target.ref,
                       'name', target.name,
                       'purpose', target.purpose,
                       'roleDescription', target.role_description,
                       'workflowStepKey', target.workflow_step_key,
                       'workflowStepName', target.workflow_step_name,
                       'instructions', target.instructions,
                       'expectedResult', target.expected_result
                   ) ORDER BY target.position, target.name)
                   FROM (
                       SELECT candidate.ref,
                              candidate.name,
                              candidate.purpose,
                              candidate.role_description,
                              ''::text AS workflow_step_key,
                              ''::text AS workflow_step_name,
                              ''::text AS instructions,
                              ''::text AS expected_result,
                              0::bigint AS position
                       FROM control_plane.agents candidate
                       WHERE root.workflow_version_id IS NULL
                         AND candidate.organization_id = r.organization_id
                         AND candidate.project_id = r.project_id
                         AND candidate.id <> a.id
                         AND candidate.enabled
                         AND candidate.state = 'READY'

                       UNION ALL

                       SELECT candidate.ref,
                              candidate.name,
                              candidate.purpose,
                              candidate.role_description,
                              step.value ->> 'Key',
                              step.value ->> 'Name',
                              step.value ->> 'Instructions',
                              COALESCE(step.value ->> 'ExpectedResult', ''),
                              step.position
                       FROM jsonb_array_elements(COALESCE(workflow_version.spec -> 'Steps', '[]'::jsonb))
                            WITH ORDINALITY AS step(value, position)
                       JOIN control_plane.agents candidate
                         ON candidate.organization_id = r.organization_id
                        AND candidate.project_id = r.project_id
                        AND candidate.ref = step.value ->> 'AgentRef'
                        AND candidate.enabled
                        AND candidate.state = 'READY'
                       WHERE root.workflow_version_id IS NOT NULL
                         AND a.ref = workflow_version.spec ->> 'CoordinatorAgentRef'
                         AND n.workflow_step_key LIKE 'workflow.coordinator.%'
                         AND (candidate.id = a.id OR 'platform.run.delegate' = ANY(a.capabilities))
                         AND NOT EXISTS (
                             SELECT 1
                             FROM control_plane.run_nodes delegated
                             WHERE delegated.root_run_id = root.id
                               AND delegated.workflow_step_key = step.value ->> 'Key'
                               AND delegated.materialization_state = 'MATERIALIZED'
                         )
                         AND EXISTS (
                             SELECT 1
                             FROM control_plane.run_nodes planned
                             WHERE planned.root_run_id = root.id
                               AND planned.workflow_step_key = step.value ->> 'Key'
                               AND planned.materialization_state = 'PLANNED'
                               AND planned.state = 'PLANNED'
                               AND NOT EXISTS (
                                   SELECT 1
                                   FROM control_plane.run_edges edge
                                   LEFT JOIN control_plane.run_nodes dependency ON dependency.id = edge.source_node_id
                                   WHERE edge.target_node_id = planned.id
                                     AND edge.type = 'WAITING_FOR'
                                     AND (dependency.root_run_id IS DISTINCT FROM root.id
                                          OR dependency.state IS DISTINCT FROM 'SUCCEEDED')
                               )
                         )
                   ) target
               ), '[]'::jsonb)
           END,
       COALESCE((
           SELECT edge.ref
           FROM control_plane.run_edges edge
           WHERE edge.source_node_id = n.id
             AND edge.type = 'CALLBACK_TO'
           ORDER BY edge.created_at
           LIMIT 1
       ), ''),
       -- Native OpenCode owns prior model messages; only a fresh continuation notice is appended by the owner.
       '[]'::jsonb,
       COALESCE(n.turn_id::text, ''),
       a.id::text,
       rd.id::text,
       rd.ref,
       COALESCE(role_image.recipe_id::text, ''),
       COALESCE(role_image.recipe_ref, ''),
       COALESCE(role_image.artifact_id::text, ''),
       COALESCE(role_image.artifact_ref, ''),
       COALESCE(role_image.recipe_generation, 0),
       COALESCE(role_image.promoted_reference, ''),
       COALESCE(role_image.manifest_digest, ''),
       COALESCE(role_image.stale_default_image, false),
       COALESCE(role_image.role_runtime_contract_revision, 0),
       COALESCE(role_image.role_runtime_contract_sha256, ''),
       runtime_config.id::text,
       runtime_config.ref,
       runtime_config.version_number,
       runtime_config.digest,
       provider_policy.id::text,
       provider_policy.ref,
       provider_policy.version_number,
       provider_policy.digest,
       CASE WHEN provider_policy.mode = 'PERSONAL' THEN 'FIXED' ELSE provider_policy.mode END,
       config_overlay.id::text,
       config_overlay.ref,
       config_overlay.version_number,
       config_overlay.digest,
       config_overlay.content,
       environment_binding.id::text,
       environment_binding.ref,
       environment_binding.version,
       environment_binding.digest,
       runtime_environment.id::text,
       environment_set.ref,
       runtime_environment.version_number,
       runtime_environment.digest,
       runtime_environment.non_secret_values,
       runtime_environment.secret_descriptors,
       runtime_environment.selected_tools,
       runtime_environment.managed_workspace, runtime_environment.resource_policy,
       runtime_environment.volume_policy,
       runtime_environment.network_policy,
       runtime_environment.kubernetes_access_profile,
       runtime_environment.resources_digest,
       runtime_environment.volumes_digest,
       runtime_environment.network_digest,
       runtime_environment.rbac_digest,
       scheduling.fits,
       scheduling.possible,
       scheduling.summary,
       coalesce(scheduling.probe_fits AND EXISTS (
           SELECT 1 FROM control_plane.runtime_image_preparations pending
           WHERE pending.organization_id=n.organization_id AND pending.node_id=n.id
             AND pending.execution_attempt=n.attempt AND pending.state='OPEN'
       ), false) AS probe_fits,
       coalesce(n.progress_summary = 'i18n:RUNTIME_WAITING_SCHEDULER', false),
       r.work_message_pump,
       queue.priority, queue.fit_time, queue.ordinary, n.created_at,
       COALESCE($9::timestamptz, statement_timestamp()),
       current_preparation.node_id IS NOT NULL
FROM control_plane.run_nodes n
JOIN control_plane.runs r ON r.id = n.run_id
JOIN control_plane.runs root ON root.id = r.root_run_id
LEFT JOIN LATERAL (
    -- Повтор Run наследует происхождение только по серверному ребру, не из input.
    WITH RECURSIVE ancestors AS (
        SELECT root.id, root.retry_of_run_id
        WHERE root.source = 'SCHEDULE'
        UNION
        SELECT previous.id, previous.retry_of_run_id
        FROM ancestors current_run
        JOIN control_plane.runs previous ON previous.id = current_run.retry_of_run_id
        WHERE previous.organization_id = root.organization_id
    )
    SELECT occurrence.run_id
    FROM ancestors
    JOIN control_plane.schedule_occurrences occurrence ON occurrence.run_id = ancestors.id
    WHERE occurrence.organization_id = root.organization_id
    LIMIT 1
) schedule_origin ON true
JOIN control_plane.subjects initiator ON initiator.id = root.initiated_by
JOIN control_plane.organizations organization ON organization.id = r.organization_id
LEFT JOIN control_plane.projects p ON p.id = r.project_id
JOIN control_plane.sessions s ON s.id = r.session_id
LEFT JOIN control_plane.session_storage session_storage ON session_storage.session_id = s.id
LEFT JOIN control_plane.session_workspace_storage workspace_storage ON workspace_storage.session_id=s.id
    AND workspace_storage.organization_id=r.organization_id AND workspace_storage.project_id=r.project_id
    AND workspace_storage.agent_id=n.agent_id
LEFT JOIN control_plane.session_turns t ON t.id = n.turn_id
LEFT JOIN LATERAL control_plane.session_model_binding(s.organization_id,s.id,COALESCE(t.turn_number,1)) route_pin ON true
JOIN control_plane.provider_accounts pa
  ON pa.id = COALESCE(route_pin.provider_account_id, s.provider_account_id)
 AND pa.organization_id = r.organization_id
 AND pa.state = 'AUTHORIZED'
 AND pa.enabled
 AND (pa.personal_owner_subject_id IS NULL
   OR (pa.personal_owner_subject_id = s.created_by
     AND pa.personal_owner_subject_id = root.initiated_by
     AND initiator.active AND initiator.kind = 'USER'
     AND root.source IN ('CONTROL_CENTER', 'SYSTEM_ASSISTANT')))
JOIN control_plane.provider_credential_revisions pcr
  ON pcr.id = pa.current_credential_revision_id
 AND pcr.organization_id = r.organization_id
JOIN control_plane.agents a ON a.id = n.agent_id
LEFT JOIN control_plane.project_assistant_profiles assistant_profile
  ON assistant_profile.agent_id = a.id
 AND assistant_profile.organization_id = a.organization_id
 AND assistant_profile.project_id = a.project_id
LEFT JOIN control_plane.assistant_conversations conversation
  ON conversation.session_id = r.session_id
 AND conversation.organization_id = r.organization_id
 AND conversation.assistant_agent_id = a.id
JOIN control_plane.agent_runtime_config_versions runtime_config ON runtime_config.id = a.current_runtime_config_id
JOIN control_plane.provider_account_policy_versions provider_policy ON provider_policy.id = runtime_config.provider_account_policy_id
 AND (provider_policy.mode = 'PERSONAL') = (pa.personal_owner_subject_id IS NOT NULL)
LEFT JOIN LATERAL (
    SELECT route_pin.fixed_profile AS profile, pa.definition_key AS provider, route_pin.fixed_model AS model
    WHERE route_pin.fixed_model IS NOT NULL
    UNION ALL
    SELECT candidate->>'runtimeProfileRef', candidate->>'providerDefinitionKey', candidate->>'model'
    FROM jsonb_array_elements(provider_policy.account_candidates) candidate
    WHERE route_pin.fixed_model IS NULL AND candidate->>'accountRef'=pa.ref AND candidate ? 'runtimeProfileRef'
      AND candidate->>'selectionMode' IS DISTINCT FROM 'MANUAL'
      AND provider_policy.account_candidates->0->>'accountRef'<>pa.ref
    LIMIT 1
) provider_route ON true
JOIN control_plane.agent_config_overlay_versions config_overlay ON config_overlay.id = a.current_config_overlay_id AND config_overlay.state = 'PUBLISHED'
JOIN control_plane.agent_runtime_environment_bindings environment_binding ON environment_binding.agent_id = a.id
JOIN control_plane.runtime_environment_sets environment_set ON environment_set.id = environment_binding.environment_set_id AND environment_set.state = 'ACTIVE'
JOIN control_plane.runtime_environment_versions runtime_environment ON runtime_environment.id =
    CASE WHEN a.project_id IS NULL AND a.system_key = 'system-assistant'
              AND environment_binding.environment_version_id IS NULL
         THEN environment_set.current_version_id ELSE environment_binding.environment_version_id END
JOIN control_plane.role_definitions rd ON rd.id = a.role_definition_id
JOIN control_plane.runtime_profiles rp ON rp.stable_key = COALESCE(provider_route.profile, runtime_config.runtime_profile_key)
  AND rp.provider = COALESCE(provider_route.provider, runtime_config.provider)
JOIN control_plane.provider_definitions runtime_provider_definition ON runtime_provider_definition.stable_key = rp.provider
  AND runtime_provider_definition.stable_key = pa.definition_key
LEFT JOIN control_plane.workflow_versions workflow_version
  ON workflow_version.id = root.workflow_version_id
JOIN LATERAL (
    SELECT source.ref, source.digest, source.content
    FROM (
        SELECT revision.ref, revision.digest, revision.content, revision.revision, 1 AS priority
        FROM control_plane.managed_configuration_bindings binding
        JOIN control_plane.managed_configuration_sets configuration
          ON configuration.id = binding.configuration_set_id
         AND configuration.kind = 'PROMPT_TEMPLATE'
         AND configuration.organization_id = a.organization_id
         AND configuration.project_id = a.project_id
        JOIN control_plane.managed_configuration_revisions revision
          ON revision.id = binding.configuration_revision_id
         AND revision.configuration_set_id = configuration.id
         AND revision.state IN ('PUBLISHED', 'SUPERSEDED')
        WHERE binding.organization_id = a.organization_id
          AND binding.project_id = a.project_id
          AND binding.configuration_kind = 'PROMPT_TEMPLATE'
          AND binding.consumer_kind = 'AGENT'
          AND binding.consumer_ref = a.ref

        UNION ALL

        SELECT instruction.ref, instruction.digest, instruction.content,
               instruction.version_number::bigint, 2
        FROM control_plane.instruction_versions instruction
        JOIN control_plane.agent_instruction_bindings active_instruction
          ON active_instruction.instruction_id=instruction.id AND active_instruction.agent_id=a.id
         AND active_instruction.organization_id=a.organization_id
        WHERE instruction.agent_id = a.id
          AND instruction.state = 'PUBLISHED'
    ) source
    ORDER BY source.priority, source.revision DESC
    LIMIT 1
) iv ON true
LEFT JOIN control_plane.assistant_runtime ar ON ar.agent_id = a.id
LEFT JOIN control_plane.attachment_sets input_attachment_set
  ON input_attachment_set.id = COALESCE(t.attachment_set_id, root.input_attachment_set_id)
LEFT JOIN LATERAL (
    SELECT recipe.id AS recipe_id,
           recipe.ref AS recipe_ref,
           artifact.id AS artifact_id,
           artifact.ref AS artifact_ref,
           artifact.recipe_generation,
           artifact.promoted_reference,
           artifact.manifest_digest,
           artifact.role_runtime_contract_revision,
           artifact.role_runtime_contract_sha256,
           artifact.signature_identity='platform-owned-bootstrap'
              AND (artifact.manifest_digest IS DISTINCT FROM $7 OR artifact.role_runtime_contract_revision IS DISTINCT FROM $3
                   OR artifact.role_runtime_contract_sha256 IS DISTINCT FROM $4) AS stale_default_image
    FROM control_plane.image_artifacts artifact
    JOIN control_plane.role_image_recipes recipe ON recipe.id = artifact.recipe_id
    WHERE artifact.id = runtime_environment.role_image_artifact_id
      AND artifact.organization_id = r.organization_id
      AND recipe.organization_id = a.organization_id
      AND recipe.project_id IS NOT DISTINCT FROM a.project_id
      AND artifact.project_id IS NOT DISTINCT FROM a.project_id
      AND environment_set.project_id IS NOT DISTINCT FROM a.project_id
      AND recipe.state = 'ACTIVE'
      AND artifact.admission_state = 'ACCEPTED'
      AND artifact.promotion_state = 'PROMOTED'
      AND artifact.promoted_reference <> ''
      -- Устаревший образ попадёт только в подготовку под блокировкой узла.
      -- Исполнение возможно после новой выборки с действующим контрактом.
    LIMIT 1
) role_image ON true
CROSS JOIN LATERAL (
    SELECT ($6::jsonb IS NULL OR coalesce(bool_or(cpu AND memory AND disk AND slots), false)) AS fits,
           ($6::jsonb IS NULL OR count(*) = 0 OR coalesce(bool_or(possible), false)) AS possible,
           bool_or(probe_fits AND possible) AS probe_fits,
           CASE WHEN count(*) = 0 THEN 'i18n:RUNTIME_WAITING_NODES'
                WHEN NOT coalesce(bool_or(possible), false) THEN 'i18n:RUNTIME_REQUEST_EXCEEDS_CAPACITY'
                WHEN NOT bool_or(slots AND possible) THEN 'i18n:RUNTIME_WAITING_SLOTS'
                WHEN NOT bool_or(cpu AND possible) THEN 'i18n:RUNTIME_WAITING_CPU'
                WHEN NOT bool_or(memory AND possible) THEN 'i18n:RUNTIME_WAITING_MEMORY'
                WHEN NOT bool_or(disk AND possible) THEN 'i18n:RUNTIME_WAITING_DISK'
                ELSE 'i18n:RUNTIME_WAITING_CAPACITY' END AS summary
    FROM (
        SELECT (budget->>'cpu')::bigint >= demand.cpu AS cpu,
               -- Запросы временного Pod не превышают накладные расходы исполнения.
               -- Разрешена только продолжающаяся проверка без допуска к выполнению.
               (budget->>'cpu')::bigint >= demand.cpu - ($6::jsonb#>>'{overhead,cpu}')::bigint
               AND (budget->>'memory')::bigint >= demand.memory - ($6::jsonb#>>'{overhead,memory}')::bigint
               AND (budget->>'ephemeral')::bigint >= demand.disk AS probe_fits,
               (budget->>'memory')::bigint >= demand.memory AS memory,
               (budget->>'ephemeral')::bigint >= demand.disk AS disk,
               (budget->>'pods')::bigint >= demand.slots AS slots,
               (budget->>'totalCpu')::bigint >= demand.cpu
               AND (budget->>'totalMemory')::bigint >= demand.memory
               AND (budget->>'totalEphemeral')::bigint >= demand.disk
               AND (budget->>'totalPods')::bigint >= demand.slots AS possible
        FROM jsonb_array_elements($6::jsonb->'nodes') budget
        CROSS JOIN LATERAL (
            SELECT (runtime_environment.resource_policy->>'cpu_request_milli')::bigint + ($6::jsonb#>>'{overhead,cpu}')::bigint AS cpu,
                   (runtime_environment.resource_policy->>'memory_request_mib')::bigint * 1048576 + ($6::jsonb#>>'{overhead,memory}')::bigint AS memory,
                   (runtime_environment.resource_policy->>'ephemeral_storage_request_mib')::bigint * 1048576 + ($6::jsonb#>>'{overhead,ephemeral}')::bigint AS disk,
                   ($6::jsonb#>>'{overhead,pods}')::bigint AS slots
        ) demand
    ) per_node
) scheduling
-- Один ключ для обычной очереди и продолжения поиска при отказе сканера.
-- false раньше true: открытая подготовка, доступные ресурсы, новое ожидание.
CROSS JOIN LATERAL (
    SELECT ARRAY[
               NOT EXISTS (
                   SELECT 1 FROM control_plane.runtime_image_preparations pending
                   WHERE pending.organization_id=n.organization_id AND pending.node_id=n.id AND pending.state='OPEN'
               ),
               NOT scheduling.fits,
               scheduling.fits OR n.progress_summary IS NOT DISTINCT FROM scheduling.summary
           ] AS priority,
           -- В ресурсном режиме новые диалоги помощника не оттесняют
           -- ожидающий запуск, который уже помещается.
           CASE WHEN $6::jsonb IS NOT NULL AND scheduling.fits THEN n.created_at
                ELSE 'epoch'::timestamptz END AS fit_time,
           a.system_key IS DISTINCT FROM 'system-assistant' AS ordinary
) queue
-- У контроллера одно место для незавершённой подготовки. Даже при
-- SKIP LOCKED на этом узле не подменяем текущий отчёт другой работой.
-- Устаревшая ссылка не меняет порядок обхода. Барьер проверяется под блокировкой.
LEFT JOIN (
    SELECT pending.node_id
    FROM control_plane.runtime_image_preparations pending
    JOIN control_plane.run_nodes target
      ON target.organization_id = pending.organization_id AND target.id = pending.node_id
     AND target.attempt = pending.execution_attempt AND target.state = 'QUEUED'
    WHERE pending.organization_id = $1::uuid AND pending.ref = $14::text
      AND pending.workload_instance = $15::text AND pending.state = 'OPEN'
      AND pending.claim_expires_at > statement_timestamp() AND pending.deadline_at > statement_timestamp()
      AND pending.execution_generation = (
          SELECT COALESCE(max(prior.generation), 0) + 1
          FROM control_plane.runtime_leases prior
          WHERE prior.organization_id = target.organization_id AND prior.node_id = target.id
      )
) current_preparation ON true
WHERE n.organization_id = $1::uuid
  AND CASE WHEN current_preparation.node_id IS NOT NULL THEN n.id = current_preparation.node_id
           ELSE $8::text = '' OR (
               n.created_at <= COALESCE($9::timestamptz, statement_timestamp())
               AND (queue.priority, queue.fit_time, queue.ordinary, n.created_at, n.id)
                 > ($10::boolean[], $11::timestamptz, $12::boolean, $13::timestamptz, NULLIF($8::text,'')::uuid)
           )
      END
  AND (
      COALESCE((SELECT NOT enabled FROM control_plane.installation_maintenance WHERE singleton),false)
      OR EXISTS (
          SELECT 1
          FROM control_plane.run_nodes prior_node
          JOIN control_plane.runtime_leases prior_lease ON prior_lease.node_id=prior_node.id
            AND prior_lease.run_id=prior_node.run_id AND prior_lease.organization_id=prior_node.organization_id
          WHERE prior_node.root_run_id=root.id AND prior_node.organization_id=root.organization_id
      )
  )
  AND (workspace_storage.id IS NULL OR ($5='SESSION_WORKSPACE_V2' AND workspace_storage.state IN ('EMPTY','CHECKPOINT_READY','RESTORED')))
  AND n.type = 'AGENT_EXECUTION'
  AND n.state = 'QUEUED'
  AND NOT EXISTS (
      SELECT 1 FROM control_plane.run_edges retry
      JOIN control_plane.coordinator_failures failure ON failure.node_id=retry.source_node_id
      WHERE retry.root_run_id=n.root_run_id AND retry.target_node_id=n.id AND retry.type='RETRY_OF'
        AND failure.retry_not_before>statement_timestamp()
  )
  AND (n.progress_summary IS DISTINCT FROM 'i18n:RUNTIME_WAITING_SCHEDULER' OR NOT EXISTS (
      SELECT 1 FROM control_plane.runtime_image_preparations suspended
      WHERE suspended.organization_id=n.organization_id AND suspended.node_id=n.id
        AND suspended.execution_attempt=n.attempt AND suspended.state='SUSPENDED'
        -- Планировщик ещё не назначал Pod. Сохраняем исходную паузу
        -- и весь остаток до размещения, пока исполнение не помещается.
        AND (NOT scheduling.fits OR suspended.updated_at > statement_timestamp() - interval '30 seconds')
  ))
  AND NOT EXISTS (SELECT 1 FROM control_plane.work_message_pauses pause WHERE pause.session_id=s.id)
  AND r.state IN ('RUNNING', 'QUEUED')
  AND ((workflow_version.spec->>'ExecutionMode' IS DISTINCT FROM 'SERVER_DAG_V1' AND n.owner_rework_gate_id IS NULL) OR NOT EXISTS (
      SELECT 1 FROM control_plane.owner_gates own_gate
      JOIN control_plane.run_nodes gate_node ON gate_node.id=own_gate.node_id AND gate_node.organization_id=own_gate.organization_id
      WHERE own_gate.organization_id=n.organization_id AND own_gate.root_run_id=root.id
          AND own_gate.state='OPEN' AND gate_node.root_run_id=root.id AND gate_node.run_id=r.id
  ))
  AND (n.owner_rework_gate_id IS NOT NULL OR NOT control_plane.legacy_rework_delivery_pending(n.organization_id,root.id))
  AND (root.state IN ('RUNNING', 'QUEUED')
    OR (root.state='WAITING_HUMAN' AND control_plane.legacy_rework_execution_assigned(n.organization_id,n.id)) OR (
      root.state='WAITING_HUMAN' AND workflow_version.spec->>'ExecutionMode'='SERVER_DAG_V1'
      AND workflow_version.organization_id=root.organization_id AND r.workflow_version_id=root.workflow_version_id
      AND n.organization_id=root.organization_id AND n.root_run_id=root.id
      AND a.project_id=root.project_id AND n.materialization_state='MATERIALIZED'
      AND EXISTS (SELECT 1 FROM control_plane.workflows pinned_workflow
          WHERE pinned_workflow.id=workflow_version.workflow_id AND pinned_workflow.organization_id=root.organization_id
              AND pinned_workflow.project_id=root.project_id)
      AND ((n.workflow_business_attempt BETWEEN 1 AND 4 AND EXISTS (
          SELECT 1 FROM jsonb_array_elements(workflow_version.spec->'Steps') assigned_step(value)
          WHERE assigned_step.value->>'Key'=n.workflow_step_key AND assigned_step.value->>'AgentRef'=a.ref
      )) OR (
          n.workflow_business_attempt=0 AND root.workflow_exception->>'state'='MANAGER_QUEUED'
          AND n.id::text=root.workflow_exception->>'managerNodeId' AND n.ref=root.workflow_exception->>'managerNodeRef'
          AND n.workflow_step_key='workflow.coordinator.exception.'||(root.workflow_exception->>'episode')
          AND a.ref=workflow_version.spec->>'CoordinatorAgentRef'
      ))
  ))
  AND (
      r.target_type <> 'SYSTEM_ASSISTANT'
      OR (
          conversation.id IS NOT NULL
          AND conversation.state = 'ACTIVE'
          AND conversation.created_by = root.initiated_by
          AND conversation.project_id IS NOT DISTINCT FROM r.project_id
          AND r.target_ref = a.ref AND s.target_ref = a.ref
          AND (
              (conversation.assistant_scope = 'SYSTEM'
               AND conversation.assistant_profile_id IS NULL
               AND a.project_id IS NULL AND a.system_key = 'system-assistant')
              OR (conversation.assistant_scope = 'PROJECT'
                  AND conversation.assistant_profile_id = assistant_profile.id
                  AND assistant_profile.project_id = r.project_id
                  AND a.project_id = r.project_id AND a.system_key IS NULL)
          )
      )
  )
  AND COALESCE(session_storage.state, 'LIVE') = 'LIVE'
  -- До LIMIT исключаем незавершённые эффекты сессии. Серверный процесс
  -- удерживает только собственное физическое исполнение, другие профили — весь граф.
  -- native_session__unresolved_effects повторяет проверку под блокировкой.
  AND (session_storage.native_checkpoint IS NULL OR NOT EXISTS (
      SELECT 1 FROM control_plane.runs session_run
      JOIN control_plane.runs effect_root ON effect_root.id=session_run.root_run_id
          AND effect_root.organization_id=session_run.organization_id
      LEFT JOIN control_plane.workflow_versions effect_version ON effect_version.id=effect_root.workflow_version_id
          AND effect_version.organization_id=effect_root.organization_id
      LEFT JOIN control_plane.workflows effect_workflow ON effect_workflow.id=effect_version.workflow_id
          AND effect_workflow.organization_id=effect_root.organization_id
          AND effect_workflow.project_id=effect_root.project_id AND effect_root.target_type='WORKFLOW'
      JOIN control_plane.runs effect_run ON effect_run.root_run_id=effect_root.id
          AND effect_run.organization_id=effect_root.organization_id
          AND (effect_run.id=session_run.id OR effect_workflow.id IS NULL
              OR effect_version.spec->>'ExecutionMode' IS DISTINCT FROM 'SERVER_DAG_V1'
              OR session_run.workflow_version_id IS DISTINCT FROM effect_version.id OR session_run.project_id IS DISTINCT FROM effect_root.project_id
              OR effect_run.workflow_version_id IS DISTINCT FROM effect_version.id OR effect_run.project_id IS DISTINCT FROM effect_root.project_id)
      WHERE session_run.organization_id=n.organization_id AND session_run.session_id=s.id
          AND (EXISTS (
              SELECT 1 FROM control_plane.integration_invocations pending
              WHERE pending.run_id=effect_run.id AND pending.organization_id=n.organization_id
                AND pending.risk<>'READ' AND pending.state IN ('WAITING_APPROVAL','READY','RUNNING','UNKNOWN_OUTCOME')
          ) OR EXISTS (
              SELECT 1 FROM control_plane.repository_bundle_publications pending
              WHERE pending.origin_run_id=effect_run.id AND pending.organization_id=n.organization_id
                AND pending.state IN ('WAITING_APPROVAL','QUEUED','CLAIMED','EFFECT_STARTED','UNKNOWN_OUTCOME')
          ))
  ))
  AND runtime_environment.role_image_artifact_id IS NOT NULL
  AND role_image.artifact_id IS NOT NULL
  AND (
      input_attachment_set.id IS NULL
      OR input_attachment_set.item_count = (
          SELECT count(*)
          FROM control_plane.attachment_set_items AS input_item
          JOIN control_plane.artifact_history AS input_artifact ON input_artifact.id = input_item.artifact_id
          JOIN control_plane.artifact_revision_content AS input_content ON input_content.revision_id = input_artifact.revision_id
          WHERE input_item.attachment_set_id = input_attachment_set.id
            AND control_plane.private_chat_allowed(r.organization_id,root.initiated_by,'ARTIFACT',input_artifact.id)
            AND input_artifact.scan_state IN ('CLEAN','NOT_SCANNED')
            AND input_artifact.lifecycle_state IN ('ACTIVE', 'DELETED')
            AND input_artifact.ref = input_item.artifact_ref
            AND input_artifact.revision = input_item.artifact_revision
            AND input_artifact.file_name = input_item.file_name
            AND input_artifact.media_type = input_item.media_type
            AND input_artifact.size_bytes = input_item.size_bytes
            AND input_artifact.digest = input_item.digest
            AND input_artifact.source = input_item.source
            AND input_content.digest = input_item.digest
            AND input_content.size_bytes = input_item.size_bytes
      )
  )
  -- Не позволяем старейшей очереди заполненного аккаунта вытеснить готовую
  -- работу другого аккаунта до истечения lease. После выбора код всё равно
  -- блокирует точный provider account и повторно считает active executions,
  -- поэтому конкурентные worker не могут превысить лимит.
  AND control_plane.provider_account_active_executions(r.organization_id, pa.id) < pa.max_concurrent_executions
  AND NOT EXISTS (
      SELECT 1
      FROM control_plane.run_edges edge
      JOIN control_plane.run_nodes dependency ON dependency.id = edge.source_node_id
      WHERE edge.target_node_id = n.id
        AND edge.type = 'WAITING_FOR'
        AND dependency.state <> 'SUCCEEDED'
        -- Ребро SERVER DAG сохраняет логический узел после физического отказа.
        -- Зависимость удовлетворяет только точный принятый повтор из owner input;
        -- неизвестное доказательство и прежние физические зависимости закрыты.
        AND NOT COALESCE((
            workflow_version.spec->>'ExecutionMode' = 'SERVER_DAG_V1'
            AND edge.organization_id = n.organization_id
            AND edge.root_run_id = root.id
            AND dependency.organization_id = n.organization_id
            AND dependency.root_run_id = root.id
            AND dependency.workflow_step_origin_node_id IS NULL
            AND EXISTS (
                SELECT 1
                FROM jsonb_array_elements(n.workflow_inputs) input(value)
                JOIN control_plane.run_nodes producer
                  ON producer.id::text = input.value #>> '{receipt,provenance,nodeId}'
                 AND producer.organization_id = n.organization_id
                 AND producer.root_run_id = root.id
                 AND producer.agent_id = dependency.agent_id
                 AND producer.workflow_step_key = dependency.workflow_step_key
                 AND COALESCE(producer.workflow_step_origin_node_id,producer.id) = dependency.id
                 AND producer.state = 'SUCCEEDED'
                 AND to_jsonb(producer.workflow_business_attempt) = input.value #> '{receipt,attempt}'
                JOIN control_plane.runs producer_run ON producer_run.id = producer.run_id
                 AND producer_run.organization_id = n.organization_id
                 AND producer_run.root_run_id = root.id AND producer_run.project_id = root.project_id
                 AND producer_run.ref = input.value #>> '{receipt,runRef}'
                WHERE input.value->>'sourceNodeId' = dependency.id::text
                  AND input.value->>'stepKey' = dependency.workflow_step_key
                  AND input.value->'receipt' = (dependency.workflow_attempts->-1)
                  AND input.value #> '{receipt,accepted}' = 'true'::jsonb
                  AND input.value #>> '{receipt,provenance,originNodeId}' = dependency.id::text
            )
        ),false)
  )
  AND (
      SELECT count(*)
      FROM control_plane.run_nodes active
      WHERE active.root_run_id = r.root_run_id
        AND active.type = 'AGENT_EXECUTION'
        AND active.state = 'RUNNING'
        AND active.workflow_step_key NOT LIKE 'workflow.coordinator.%'
  ) < root.concurrency_limit
  AND NOT EXISTS (
      SELECT 1
      FROM control_plane.run_nodes earlier
      JOIN control_plane.runs earlier_run ON earlier_run.id = earlier.run_id
      WHERE earlier_run.session_id = r.session_id
        AND earlier_run.root_run_id <> r.root_run_id
        AND (
          earlier_run.dispatch_priority > r.dispatch_priority
          OR (earlier_run.dispatch_priority = r.dispatch_priority AND earlier.created_at < n.created_at)
        )
        AND earlier.type = 'AGENT_EXECUTION'
        AND earlier.state IN ('QUEUED', 'RUNNING', 'WAITING')
  )
ORDER BY queue.priority, queue.fit_time, queue.ordinary, n.created_at, n.id
FOR UPDATE OF n SKIP LOCKED
LIMIT $2;
