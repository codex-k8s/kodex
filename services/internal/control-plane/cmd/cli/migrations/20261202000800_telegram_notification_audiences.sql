-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

-- NULL subject preserves the initial shared subscription. NULL limits preserve each delivery's existing TTL and rate controls.
ALTER TABLE control_plane.telegram_subscriptions
 DROP CONSTRAINT telegram_subscriptions_project_id_key,
 ADD COLUMN personal_subject_id uuid REFERENCES control_plane.subjects(id),
 ADD CONSTRAINT telegram_subscriptions_project_subject_key UNIQUE NULLS NOT DISTINCT (project_id,personal_subject_id),
 ADD CONSTRAINT telegram_subscriptions_personal_owner_check CHECK (personal_subject_id IS NULL OR personal_subject_id=approved_by),
 ALTER COLUMN expires_at DROP NOT NULL,
 ALTER COLUMN max_effects DROP NOT NULL;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION control_plane.telegram_subscription_current(subscription_id uuid)
RETURNS boolean LANGUAGE sql VOLATILE SET search_path=pg_catalog AS $current$
 SELECT EXISTS (
  SELECT 1 FROM control_plane.telegram_subscriptions subscription
  JOIN control_plane.projects project ON project.id=subscription.project_id AND project.organization_id=subscription.organization_id
  JOIN control_plane.subjects actor ON actor.id=subscription.approved_by
   AND actor.organization_id=subscription.organization_id AND actor.active
   AND (subscription.personal_subject_id IS NULL OR (actor.id=subscription.personal_subject_id AND actor.kind='USER'))
  JOIN control_plane.integration_connections connection ON connection.id=subscription.connection_id
   AND connection.organization_id=subscription.organization_id AND connection.definition_key='telegram'
   AND connection.lifecycle_state='ACTIVE' AND connection.enabled AND connection.state='CONNECTED'
   AND connection.credential_policy='PROJECT_SHARED' AND control_plane.integration_connection_configuration_ready(connection.id)
   AND connection.version=subscription.connection_version AND connection.definition_version=subscription.definition_version
   AND connection.definition_digest=subscription.definition_digest AND connection.credential_revision_id=subscription.credential_revision_id
   AND connection.public_configuration=subscription.configuration
  JOIN control_plane.integration_credential_revisions credential ON credential.id=subscription.credential_revision_id
   AND credential.organization_id=subscription.organization_id AND credential.connection_id=connection.id
  JOIN control_plane.integration_grants binding ON binding.id=subscription.grant_id
   AND binding.telegram_project_id=project.id AND binding.organization_id=subscription.organization_id AND binding.connection_id=connection.id
   AND binding.target_kind='TELEGRAM_SUBSCRIPTION' AND binding.target_ref=subscription.ref AND binding.enabled
   AND binding.capability_key='telegram.notifications' AND binding.approval_policy='HUMAN_SCOPED'
   AND binding.resource_scope_digest=subscription.scope_digest
   AND binding.resource_scope->>'personal_subject_id' IS NOT DISTINCT FROM subscription.personal_subject_id::text
   AND binding.definition_version=subscription.definition_version AND binding.definition_digest=subscription.definition_digest
  WHERE subscription.id=subscription_id AND subscription.enabled AND project.lifecycle='ACTIVE'
   AND control_plane.catalog_resource_visible(project.organization_id,actor.id,CASE WHEN subscription.personal_subject_id IS NULL THEN 'project.manage' ELSE 'project.view' END,'PROJECT',
    project.id,project.id,project.created_by,'{}'::jsonb,transaction_timestamp())
   AND control_plane.catalog_resource_visible(connection.organization_id,actor.id,'integration.manage','INTEGRATION',
    connection.id,NULL,connection.created_by,'{}'::jsonb,transaction_timestamp())
 );
$current$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION control_plane.telegram_subscription_eligible(subscription_id uuid,run_id uuid,gate_id uuid,event_type text)
RETURNS boolean LANGUAGE sql VOLATILE SET search_path=pg_catalog AS $eligible$
 SELECT EXISTS (
  SELECT 1 FROM control_plane.telegram_subscriptions subscription
  JOIN control_plane.runs run ON run.id=run_id AND run.organization_id=subscription.organization_id
   AND run.project_id=subscription.project_id AND run.id=run.root_run_id
  LEFT JOIN control_plane.owner_gates gate ON gate.id=gate_id AND gate.organization_id=subscription.organization_id
   AND gate.project_id=subscription.project_id AND gate.root_run_id=run.id
  WHERE subscription.id=subscription_id AND control_plane.telegram_subscription_current(subscription.id)
   AND (subscription.expires_at IS NULL OR subscription.expires_at>clock_timestamp())
   AND (subscription.max_effects IS NULL OR subscription.used_effects<subscription.max_effects)
   AND event_type=ANY(subscription.event_types)
   AND CASE WHEN subscription.personal_subject_id IS NOT NULL THEN run.initiated_by=subscription.personal_subject_id
       ELSE run.notification_channels IS NULL OR run.notification_channels @>
        jsonb_build_array(jsonb_build_object('ref',subscription.ref,'scopeDigest',subscription.scope_digest)) END
   AND ((event_type='FINISHED' AND gate_id IS NULL AND run.state='SUCCEEDED')
    OR (event_type='FAILED' AND gate_id IS NULL AND run.state='FAILED')
    OR (event_type='HUMAN_GATE' AND gate.state='OPEN' AND run.state NOT IN ('SUCCEEDED','FAILED','CANCELLED','CANCELLING')))
   AND EXISTS (SELECT 1 FROM control_plane.catalog_access_targets target
    WHERE target.organization_id=run.organization_id AND target.kind='RUN' AND target.id=run.id
     AND control_plane.catalog_resource_visible(run.organization_id,subscription.approved_by,'run.view',target.kind,
      target.id,target.project_id,target.owner_id,target.related_ids,transaction_timestamp()))
 );
$eligible$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION control_plane.guard_telegram_subscription() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog AS $guard$
DECLARE subscription control_plane.telegram_subscriptions%ROWTYPE;
BEGIN
 IF TG_OP='DELETE' THEN
  IF TG_TABLE_NAME='telegram_subscriptions' AND control_plane.project_purge_authorized() AND EXISTS (
   SELECT 1 FROM control_plane.project_purge_targets target JOIN control_plane.project_purge_context context USING(transaction_id)
   WHERE target.relation_id=TG_RELID AND target.row_key=jsonb_build_array(OLD.id)
    AND context.project_id=OLD.project_id AND context.transaction_id=pg_current_xact_id_if_assigned()
    AND context.backend_pid=pg_backend_pid()) THEN RETURN OLD; END IF;
  RAISE EXCEPTION 'telegram subscription requires exact project purge authority';
 END IF;
 IF TG_TABLE_NAME='telegram_subscriptions' THEN
  IF TG_OP='UPDATE' AND (NEW.id,NEW.ref,NEW.organization_id,NEW.project_id,NEW.personal_subject_id,NEW.created_at)
   IS DISTINCT FROM (OLD.id,OLD.ref,OLD.organization_id,OLD.project_id,OLD.personal_subject_id,OLD.created_at) THEN
   RAISE EXCEPTION 'telegram subscription ownership is immutable';
  END IF;
  SELECT * INTO subscription FROM control_plane.telegram_subscriptions WHERE id=NEW.id;
 ELSE
  IF TG_OP='UPDATE' AND OLD.target_kind='TELEGRAM_SUBSCRIPTION'
   AND (NEW.organization_id,NEW.connection_id,NEW.telegram_project_id,NEW.capability_key,NEW.target_kind,NEW.target_ref)
    IS DISTINCT FROM (OLD.organization_id,OLD.connection_id,OLD.telegram_project_id,OLD.capability_key,OLD.target_kind,OLD.target_ref) THEN
   RAISE EXCEPTION 'telegram grant ownership is immutable';
  END IF;
  IF NEW.target_kind<>'TELEGRAM_SUBSCRIPTION' THEN RETURN NULL; END IF;
  SELECT * INTO subscription FROM control_plane.telegram_subscriptions
   WHERE organization_id=NEW.organization_id AND ref=NEW.target_ref;
  IF NOT FOUND THEN RAISE EXCEPTION 'telegram grant requires its exact subscription owner'; END IF;
 END IF;
 IF NOT FOUND THEN RETURN NULL; END IF;
 IF NOT EXISTS(SELECT 1 FROM control_plane.projects project JOIN control_plane.integration_connections connection
   ON connection.id=subscription.connection_id AND connection.organization_id=project.organization_id
  JOIN control_plane.integration_credential_revisions credential ON credential.id=subscription.credential_revision_id
   AND credential.organization_id=subscription.organization_id AND credential.connection_id=connection.id
  WHERE project.id=subscription.project_id AND project.organization_id=subscription.organization_id
   AND connection.definition_key='telegram' AND (NOT subscription.enabled OR connection.credential_policy='PROJECT_SHARED')
   AND (subscription.personal_subject_id IS NULL OR EXISTS (SELECT 1 FROM control_plane.subjects subject
    WHERE subject.id=subscription.personal_subject_id AND subject.organization_id=subscription.organization_id AND subject.kind='USER'))) THEN
  RAISE EXCEPTION 'telegram subscription tenant and service credential pins are invalid';
 END IF;
 IF subscription.enabled AND NOT EXISTS(SELECT 1 FROM control_plane.integration_grants binding
  WHERE binding.id=subscription.grant_id AND binding.organization_id=subscription.organization_id
   AND binding.connection_id=subscription.connection_id AND binding.telegram_project_id=subscription.project_id AND binding.target_kind='TELEGRAM_SUBSCRIPTION'
   AND binding.target_ref=subscription.ref AND binding.capability_key='telegram.notifications' AND binding.enabled
   AND binding.resource_scope_digest=subscription.scope_digest AND binding.definition_version=subscription.definition_version
   AND binding.resource_scope->>'personal_subject_id' IS NOT DISTINCT FROM subscription.personal_subject_id::text
   AND binding.definition_digest=subscription.definition_digest) THEN
  RAISE EXCEPTION 'telegram subscription requires its exact bounded grant';
 END IF;
 RETURN NULL;
END $guard$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION control_plane.guard_telegram_delivery() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog AS $delivery$
BEGIN
 IF TG_OP='UPDATE' AND (OLD.capability_key='telegram.notifications') IS DISTINCT FROM (NEW.capability_key='telegram.notifications') THEN
  RAISE EXCEPTION 'telegram delivery kind is immutable';
 END IF;
 IF NEW.capability_key<>'telegram.notifications' THEN RETURN NEW; END IF;
 IF TG_OP='UPDATE' THEN
  IF (NEW.id,NEW.ref,NEW.organization_id,NEW.project_id,NEW.connection_id,NEW.grant_id,NEW.root_run_id,
      NEW.capability_key,NEW.message_key,NEW.template_data,NEW.connection_version,NEW.definition_version,NEW.definition_digest,
      NEW.execution_max_attempts,NEW.telegram_subscription_id,NEW.telegram_subscription_version,NEW.telegram_scope_digest,
      NEW.telegram_credential_revision_id,NEW.telegram_input,NEW.telegram_input_digest,NEW.telegram_source_key,
      NEW.telegram_gate_id,NEW.telegram_expires_at,NEW.gate_id,NEW.approval_gate_id,NEW.acceptance_receipt_id,NEW.created_at)
   IS DISTINCT FROM
     (OLD.id,OLD.ref,OLD.organization_id,OLD.project_id,OLD.connection_id,OLD.grant_id,OLD.root_run_id,
      OLD.capability_key,OLD.message_key,OLD.template_data,OLD.connection_version,OLD.definition_version,OLD.definition_digest,
      OLD.execution_max_attempts,OLD.telegram_subscription_id,OLD.telegram_subscription_version,OLD.telegram_scope_digest,
      OLD.telegram_credential_revision_id,OLD.telegram_input,OLD.telegram_input_digest,OLD.telegram_source_key,
      OLD.telegram_gate_id,OLD.telegram_expires_at,OLD.gate_id,OLD.approval_gate_id,OLD.acceptance_receipt_id,OLD.created_at) THEN
   RAISE EXCEPTION 'telegram delivery source and input pins are immutable';
  END IF;
  IF OLD.state IN ('SUCCEEDED','CANCELLED','UNKNOWN_OUTCOME') AND NEW.state IS DISTINCT FROM OLD.state
   OR OLD.state='FAILED' AND OLD.completed_at IS NOT NULL AND NEW.state IS DISTINCT FROM OLD.state THEN
   RAISE EXCEPTION 'terminal telegram delivery cannot be retried';
  END IF;
  IF OLD.telegram_receipt IS NOT NULL AND NEW.telegram_receipt IS DISTINCT FROM OLD.telegram_receipt THEN
   RAISE EXCEPTION 'telegram delivery receipt is immutable';
  END IF;
  IF OLD.telegram_effect_started_at IS NOT NULL AND NEW.telegram_effect_started_at IS DISTINCT FROM OLD.telegram_effect_started_at
   AND NOT (NEW.telegram_effect_started_at IS NULL AND OLD.state='CLAIMED' AND NEW.state='FAILED'
    AND NEW.safe_error_code IN ('TELEGRAM_RATE_LIMITED','TELEGRAM_PREFLIGHT_UNAVAILABLE')
    AND OLD.attempt<OLD.execution_max_attempts AND NEW.completed_at IS NULL AND NEW.telegram_receipt IS NULL) THEN
   RAISE EXCEPTION 'telegram possible-effect marker cannot be reset';
  END IF;
  RETURN NEW;
 END IF;
 IF NOT EXISTS (
  SELECT 1 FROM control_plane.telegram_subscriptions subscription
  JOIN control_plane.projects project ON project.id=subscription.project_id AND project.organization_id=subscription.organization_id
  JOIN control_plane.runs run ON run.id=NEW.root_run_id AND run.root_run_id=run.id
   AND run.organization_id=subscription.organization_id AND run.project_id=project.id
  JOIN control_plane.integration_credential_revisions credential ON credential.id=subscription.credential_revision_id
  LEFT JOIN control_plane.owner_gates gate ON gate.id=NEW.telegram_gate_id AND gate.organization_id=subscription.organization_id
   AND gate.project_id=project.id AND gate.root_run_id=run.id
  WHERE subscription.id=NEW.telegram_subscription_id AND subscription.organization_id=NEW.organization_id
   AND subscription.project_id=NEW.project_id AND subscription.connection_id=NEW.connection_id AND subscription.grant_id=NEW.grant_id
   AND subscription.version=NEW.telegram_subscription_version AND subscription.scope_digest=NEW.telegram_scope_digest
   AND subscription.connection_version=NEW.connection_version AND subscription.definition_version=NEW.definition_version
   AND subscription.definition_digest=NEW.definition_digest AND subscription.credential_revision_id=NEW.telegram_credential_revision_id
   AND NEW.gate_id IS NULL AND NEW.approval_gate_id IS NULL AND NEW.acceptance_receipt_id IS NULL AND NEW.template_data='{}'::jsonb
   AND NEW.telegram_input->>'subscription_ref'=subscription.ref
   AND (NEW.telegram_input->>'subscription_version')::bigint=subscription.version
   AND NEW.telegram_input->>'scope_digest'=subscription.scope_digest AND NEW.telegram_input->>'project_ref'=project.ref
   AND NEW.telegram_input->>'run_ref'=run.ref AND (NEW.telegram_input->>'source_run_version')::bigint=run.version
   AND NEW.telegram_input->>'credential_revision_ref'=credential.ref
   AND (NEW.telegram_input->>'connection_version')::bigint=subscription.connection_version
   AND NEW.telegram_input->>'definition_digest'=subscription.definition_digest
   AND NEW.telegram_input->'configuration'=subscription.configuration
   AND (NEW.telegram_input->>'expires_at')::timestamptz=NEW.telegram_expires_at
   AND (subscription.expires_at IS NULL OR NEW.telegram_expires_at<=subscription.expires_at)
   AND control_plane.telegram_subscription_eligible(subscription.id,run.id,NEW.telegram_gate_id,NEW.telegram_input->>'event_type')
   AND NEW.telegram_input->>'event_type'=ANY(subscription.event_types)
   AND NEW.message_key=NEW.telegram_input->>'template_key'
   AND ((NEW.telegram_input->>'event_type'='FINISHED' AND NEW.message_key='TELEGRAM_FINISHED_V1' AND run.state='SUCCEEDED'
     AND NEW.telegram_gate_id IS NULL AND NEW.telegram_input->>'gate_ref'='' AND NEW.telegram_input->>'gate_version'='0'
     AND NEW.telegram_source_key='run:'||run.ref||':FINISHED')
    OR (NEW.telegram_input->>'event_type'='FAILED' AND NEW.message_key='TELEGRAM_FAILED_V1' AND run.state='FAILED'
     AND NEW.telegram_gate_id IS NULL AND NEW.telegram_input->>'gate_ref'='' AND NEW.telegram_input->>'gate_version'='0'
     AND NEW.telegram_source_key='run:'||run.ref||':FAILED')
    OR (NEW.telegram_input->>'event_type'='HUMAN_GATE' AND NEW.message_key='TELEGRAM_HUMAN_GATE_V1' AND gate.state='OPEN'
     AND NEW.telegram_input->>'gate_ref'=gate.ref AND (NEW.telegram_input->>'gate_version')::bigint=gate.version
     AND NEW.telegram_source_key='gate:'||gate.ref||':'||gate.version::text))
 ) THEN RAISE EXCEPTION 'telegram delivery requires exact subscription and source ownership'; END IF;
 RETURN NEW;
END $delivery$;
-- +goose StatementEnd
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
 RAISE EXCEPTION 'Telegram notification audiences require a forward-only migration';
END $$;
-- +goose StatementEnd
